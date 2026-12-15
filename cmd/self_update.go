package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/selfupdate"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
	"github.com/spf13/cobra"
)

func readSelfRelease(path string) (selfupdate.Release, error) {
	var r selfupdate.Release
	f, err := os.Open(path)
	if err != nil {
		return r, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return r, err
	}
	if len(b) > 4096 {
		return r, errors.New("self-update manifest too large")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return r, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return r, errors.New("invalid self-update manifest")
	}
	return r, nil
}

func newSelfUpdateCmd() *cobra.Command {
	var configPath string
	var offline, healthy, fromPrevious, supervisorAck bool
	root := &cobra.Command{Use: "self-update", Short: "Manage an offline signed Toolbox binary replacement"}
	root.PersistentFlags().StringVar(&configPath, "config", "", "Trusted runtime configuration")
	root.PersistentFlags().BoolVar(&offline, "ack-offline", false, "Confirm service is stopped and all other writers are fenced")
	withLock := func(recovery, supervisorManaged bool, fn func(runtimeconfig.Config, string) error) (resultErr error) {
		if supervisorManaged {
			if !supervisorAck {
				return errors.New("--ack-supervisor required: invoke from outside the managed service")
			}
		} else if !offline {
			return errors.New("--ack-offline required")
		}
		cfg, err := runtimeconfig.Load(configPath)
		if err != nil {
			return err
		}
		if !cfg.ExecutionEnabled() || cfg.StateDir == "" || cfg.BundlePublicKey == "" {
			return errors.New("signed Linux execution configuration required")
		}
		if err := runtimeconfig.Compatible(cfg.Target, runtimeconfig.DetectHost()); err != nil {
			return err
		}
		j, err := orchestrator.OpenJournal(cfg.StateDir)
		if err != nil {
			return err
		}
		lock, err := j.Acquire()
		if err != nil {
			return err
		}
		defer func() { resultErr = errors.Join(resultErr, lock.Release()) }()
		if _, state, err := j.Load(); err == nil {
			if state.Status != orchestrator.ExecutionSucceeded {
				return errors.New("unresolved update must be reconciled first")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if !recovery {
			if err := application.CheckUnresolvedOrganization(cfg); err != nil {
				return err
			}
		}
		target, err := os.Executable()
		if err != nil {
			return err
		}
		target, err = selfUpdateTarget(filepath.Clean(target), recovery, fromPrevious)
		if err != nil {
			return err
		}
		return fn(cfg, target)
	}
	root.AddCommand(&cobra.Command{Use: "install <manifest.json> <binary> <signature>", Args: cobra.ExactArgs(3), RunE: func(cmd *cobra.Command, args []string) error {
		return withLock(false, false, func(cfg runtimeconfig.Config, target string) error {
			r, err := readSelfRelease(args[0])
			if err != nil {
				return err
			}
			sig, err := patch.ReadSignature(args[2])
			if err != nil {
				return err
			}
			receipt, err := selfupdate.Install(cmd.Context(), target, args[1], Version, cfg.BundlePublicKey, r, sig)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(receipt)
		})
	}})
	activate := &cobra.Command{Use: "activate <manifest.json> <binary> <signature>", Args: cobra.ExactArgs(3), RunE: func(cmd *cobra.Command, args []string) error {
		return withLock(false, true, func(cfg runtimeconfig.Config, target string) error {
			r, err := readSelfRelease(args[0])
			if err != nil {
				return err
			}
			sig, err := patch.ReadSignature(args[2])
			if err != nil {
				return err
			}
			hooks, err := selfUpdateSupervisor(cfg)
			if err != nil {
				return err
			}
			receipt, err := selfupdate.Activate(cmd.Context(), target, args[1], Version, cfg.BundlePublicKey, r, sig, hooks)
			if receipt.From != "" {
				return errors.Join(err, json.NewEncoder(cmd.OutOrStdout()).Encode(receipt))
			}
			return err
		})
	}}
	activate.Flags().BoolVar(&supervisorAck, "ack-supervisor", false, "Confirm invocation is outside the managed service and supervisor configuration is trusted")
	root.AddCommand(activate)
	rollback := &cobra.Command{Use: "rollback", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return withLock(true, false, func(_ runtimeconfig.Config, target string) error { return selfupdate.Rollback(cmd.Context(), target) })
	}}
	rollback.Flags().BoolVar(&fromPrevious, "from-previous", false, "Run recovery using the retained previous executable")
	root.AddCommand(rollback)
	finalize := &cobra.Command{Use: "finalize", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if !healthy {
			return errors.New("--ack-healthy required after independent service health check")
		}
		return withLock(true, false, func(_ runtimeconfig.Config, target string) error { return selfupdate.Finalize(cmd.Context(), target) })
	}}
	finalize.Flags().BoolVar(&healthy, "ack-healthy", false, "Confirm installed service passed independent health verification")
	root.AddCommand(finalize)
	root.AddCommand(&cobra.Command{Use: "sign <manifest.json> <seed> <signature>", Args: cobra.ExactArgs(3), RunE: func(cmd *cobra.Command, args []string) error {
		r, err := readSelfRelease(args[0])
		if err != nil {
			return err
		}
		seed, err := patch.ReadSigningSeed(args[1])
		if err != nil {
			return err
		}
		sig, err := selfupdate.Sign(r, seed)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(args[2], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(sig)
		if err == nil {
			err = f.Sync()
		}
		return errors.Join(err, f.Close())
	}})
	return root
}

// selfUpdateTarget never accepts an arbitrary installation path. Recovery
// can run using the retained previous executable if the new one cannot start.
func selfUpdateTarget(executable string, recovery, previous bool) (string, error) {
	if previous {
		if !recovery || !strings.HasSuffix(executable, ".previous") {
			return "", errors.New("previous executable required for this recovery mode")
		}
		return strings.TrimSuffix(executable, ".previous"), nil
	}
	if strings.HasSuffix(executable, ".previous") {
		return "", errors.New("use --from-previous for offline recovery")
	}
	return executable, nil
}

// selfUpdateSupervisor prevalidates every trusted hook before stopping the
// service. The health hook must receive the exact expected version.
func selfUpdateSupervisor(cfg runtimeconfig.Config) (selfupdate.Supervisor, error) {
	plans := map[string]workflow.Plan{}
	for _, suffix := range []string{"stop", "confirm-stopped", "start", "health"} {
		local := cfg
		local.Workflows = map[string][]string{"toolbox": {"toolbox.self-update-" + suffix}}
		plan, err := workflow.BuildPlan(local, "toolbox")
		if err != nil {
			return selfupdate.Supervisor{}, err
		}
		plans[suffix] = plan
	}
	found := false
	for _, arg := range plans["health"].Steps[0].Args {
		if arg == "{expected_version}" {
			found = true
		}
	}
	if !found {
		return selfupdate.Supervisor{}, errors.New("self-update health hook requires {expected_version} argument")
	}
	run := func(name string) func(context.Context) error {
		return func(ctx context.Context) error { return workflow.Run(ctx, plans[name], nil) }
	}
	return selfupdate.Supervisor{
		Stop:           run("stop"),
		ConfirmStopped: run("confirm-stopped"),
		Start:          run("start"),
		Health: func(ctx context.Context, expected string) error {
			plan := plans["health"]
			step := plan.Steps[0]
			step.Args = append([]string(nil), step.Args...)
			for i, arg := range step.Args {
				if arg == "{expected_version}" {
					step.Args[i] = expected
				}
			}
			plan.Steps = []workflow.Step{step}
			return workflow.Run(ctx, plan, nil)
		},
	}, nil
}
