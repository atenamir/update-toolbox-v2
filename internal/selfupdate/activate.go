package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
)

// Supervisor controls the managed service independently of the invoking
// process. A successful Stop is not evidence that the old service stopped.
type Supervisor struct {
	Stop           func(context.Context) error
	ConfirmStopped func(context.Context) error
	Start          func(context.Context) error
	Health         func(context.Context, string) error
}

func (s Supervisor) stopAndFence(ctx context.Context) error {
	if err := s.Stop(ctx); err != nil {
		return fmt.Errorf("stop Toolbox: %w", err)
	}
	if err := s.ConfirmStopped(ctx); err != nil {
		return fmt.Errorf("Toolbox stop not independently verified: %w", err)
	}
	return nil
}

func (s Supervisor) startAndVerify(ctx context.Context, expected string) error {
	if err := s.Start(ctx); err != nil {
		return fmt.Errorf("start Toolbox: %w", err)
	}
	if err := s.Health(ctx, expected); err != nil {
		return fmt.Errorf("Toolbox health check: %w", err)
	}
	return nil
}

// Activate must run from an independent administrator or supervisor process
// while holding the same operation lock as CLI/API updates. The supervisor
// must not stop or kill that invoking process. Never call it in the live API.
// A failed start/health probe is compensated only after a new stop/fence.
func Activate(ctx context.Context, target, candidate, installed, key string, r Release, sig []byte, s Supervisor) (Receipt, error) {
	receipt, err := activatePending(ctx, target, candidate, "", installed, key, r, sig, s)
	if err != nil {
		return receipt, err
	}
	return receipt, Finalize(ctx, target)
}

// ActivatePendingWithVersion is the transaction-aware update adapter used by
// the multi-component engine. It leaves the authenticated predecessor receipt
// intact until the engine reaches its durable commit point.
func ActivatePendingWithVersion(ctx context.Context, target, candidate, versionFile, installed, key string, r Release, sig []byte, s Supervisor) (Receipt, error) {
	return activatePending(ctx, target, candidate, versionFile, installed, key, r, sig, s)
}

func activatePending(ctx context.Context, target, candidate, versionFile, installed, key string, r Release, sig []byte, s Supervisor) (Receipt, error) {
	if ctx == nil || runtime.GOOS != "linux" || s.Stop == nil || s.ConfirmStopped == nil || s.Start == nil || s.Health == nil {
		return Receipt{}, errors.New("Linux and complete independent supervisor hooks required")
	}
	if err := Verify(r, installed, runtime.GOOS, runtime.GOARCH, key, sig); err != nil {
		return Receipt{}, err
	}
	if err := CheckPending(target); err != nil {
		return Receipt{}, err
	}
	if err := s.stopAndFence(ctx); err != nil {
		// Stop may have succeeded even when confirmation failed. First
		// check the untouched old service; otherwise retry the fence before
		// starting it. Never start a second service with an uncertain fence.
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		if healthErr := s.Health(recovery, r.From); healthErr == nil {
			return Receipt{}, err
		}
		if fenceErr := s.stopAndFence(recovery); fenceErr != nil {
			return Receipt{}, errors.Join(err, fenceErr)
		}
		return Receipt{}, errors.Join(err, s.startAndVerify(recovery, r.From))
	}
	var receipt Receipt
	var err error
	if versionFile == "" {
		receipt, err = Install(ctx, target, candidate, installed, key, r, sig)
	} else {
		receipt, err = InstallWithVersion(ctx, target, candidate, versionFile, installed, key, r, sig)
	}
	if err == nil {
		if err = s.startAndVerify(ctx, r.To); err == nil {
			return receipt, nil
		}
	}
	// The original operation is still a failure even after a healthy rollback.
	// Request cancellation cannot disable recovery, but recovery is bounded.
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	if stopErr := s.stopAndFence(recovery); stopErr != nil {
		return receipt, errors.Join(err, stopErr)
	}
	pending := CheckPending(target) != nil
	if pending {
		if rollbackErr := Rollback(recovery, target); rollbackErr != nil {
			return receipt, errors.Join(err, rollbackErr)
		}
	}
	if startErr := s.startAndVerify(recovery, r.From); startErr != nil {
		return receipt, errors.Join(err, startErr)
	}
	if pending {
		if finalizeErr := Finalize(recovery, target); finalizeErr != nil {
			return receipt, errors.Join(err, finalizeErr)
		}
	}
	return receipt, fmt.Errorf("self-update failed; previous version healthy: %w", err)
}

// RollbackActivated stops and fences the managed service before restoring the
// exact predecessor, then proves that predecessor healthy before finalizing
// the receipt. A failure leaves recoverable pending state intact.
func RollbackActivated(ctx context.Context, target, expected string, s Supervisor) error {
	if ctx == nil || runtime.GOOS != "linux" || s.Stop == nil || s.ConfirmStopped == nil || s.Start == nil || s.Health == nil {
		return errors.New("Linux and complete independent supervisor hooks required")
	}
	if err := s.stopAndFence(ctx); err != nil {
		return err
	}
	pending, err := HasPending(target)
	if err != nil {
		return err
	}
	if pending {
		if err := Rollback(ctx, target); err != nil {
			return err
		}
	} else if err := VerifyInstalled(ctx, target, expected); err != nil {
		return fmt.Errorf("self-update predecessor is neither pending nor installed: %w", err)
	}
	if err := s.startAndVerify(ctx, expected); err != nil {
		return err
	}
	if pending {
		return Finalize(ctx, target)
	}
	return nil
}
