//go:build linux

package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestActivateRestoresOldBinaryWhenNewServiceUnhealthy(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "toolbox")
	candidate := filepath.Join(dir, "candidate")
	old := []byte("#!/bin/sh\necho 'Version: 1.0.0'\n")
	next := []byte("#!/bin/sh\necho 'Version: 1.1.0'\n")
	if err := os.WriteFile(target, old, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(candidate, next, 0700); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := Release{From: "1.0.0", To: "1.1.0", OS: "linux", Arch: runtime.GOARCH, SHA256: fmt.Sprintf("%x", sha256.Sum256(next))}
	sig, err := Sign(r, priv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	hooks := Supervisor{
		Stop: func(context.Context) error { calls = append(calls, "stop"); return nil },
		ConfirmStopped: func(context.Context) error {
			calls = append(calls, "fence")
			return nil
		},
		Start: func(context.Context) error { calls = append(calls, "start"); return nil },
		Health: func(_ context.Context, want string) error {
			calls = append(calls, want)
			if want == r.To {
				return errors.New("new service unhealthy")
			}
			return nil
		},
	}
	_, err = Activate(context.Background(), target, candidate, r.From, hex.EncodeToString(pub), r, sig, hooks)
	if err == nil {
		t.Fatal("failed upgrade reported as successful")
	}
	wantCalls := []string{"stop", "fence", "start", "1.1.0", "stop", "fence", "start", "1.0.0"}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("unexpected supervisor sequence: %v", calls)
	}
	b, err := os.ReadFile(target)
	if err != nil || string(b) != string(old) {
		t.Fatalf("old executable not restored: %v", err)
	}
	if err := CheckPending(target); err != nil {
		t.Fatal("healthy rollback was not finalized", err)
	}
}

func TestActivateRejectsUnsignedReleaseBeforeStopping(t *testing.T) {
	called := false
	hook := func(context.Context) error { called = true; return nil }
	hooks := Supervisor{Stop: hook, ConfirmStopped: hook, Start: hook, Health: func(context.Context, string) error { called = true; return nil }}
	_, err := Activate(context.Background(), "/not-used", "/not-used", "1.0.0", "", Release{}, nil, hooks)
	if err == nil || called {
		t.Fatal("unverified release reached supervisor")
	}
}

func TestActivateRecoversFailedInitialFence(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := Release{From: "1.0.0", To: "1.1.0", OS: "linux", Arch: runtime.GOARCH, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("new")))}
	sig, err := Sign(r, priv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	fences, starts := 0, 0
	hooks := Supervisor{Stop: func(context.Context) error { return nil }, ConfirmStopped: func(context.Context) error {
		fences++
		if fences == 1 {
			return errors.New("first fence failed")
		}
		return nil
	}, Start: func(context.Context) error { starts++; return nil }, Health: func(context.Context, string) error {
		if starts == 0 {
			return errors.New("stopped")
		}
		return nil
	}}
	_, err = Activate(context.Background(), filepath.Join(t.TempDir(), "toolbox"), "unused", r.From, hex.EncodeToString(pub), r, sig, hooks)
	if err == nil || fences != 2 || starts != 1 {
		t.Fatalf("expected failed update and recovered service: %v %d %d", err, fences, starts)
	}
}

func TestActivatePendingRetainsPredecessorUntilCommit(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "toolbox")
	candidate := filepath.Join(dir, "candidate")
	versionFile := filepath.Join(dir, "version.txt")
	old := []byte("#!/bin/sh\necho 'Version: 1.0.0'\n")
	next := []byte("#!/bin/sh\necho 'Version: 1.1.0'\n")
	if err := os.WriteFile(target, old, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(candidate, next, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(versionFile, []byte("1.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	release := Release{From: "1.0.0", To: "1.1.0", OS: "linux", Arch: runtime.GOARCH, SHA256: fmt.Sprintf("%x", sha256.Sum256(next))}
	signature, err := Sign(release, priv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	hooks := Supervisor{
		Stop:           func(context.Context) error { return nil },
		ConfirmStopped: func(context.Context) error { return nil },
		Start:          func(context.Context) error { return nil },
		Health:         func(context.Context, string) error { return nil },
	}
	if _, err := ActivatePendingWithVersion(context.Background(), target, candidate, versionFile, release.From, hex.EncodeToString(pub), release, signature, hooks); err != nil {
		t.Fatal(err)
	}
	if pending, err := HasPending(target); err != nil || !pending {
		t.Fatal("predecessor was finalized before transaction commit", err)
	}
	if err := Finalize(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if pending, err := HasPending(target); err != nil || pending {
		t.Fatal("committed self-update still pending", err)
	}
}
