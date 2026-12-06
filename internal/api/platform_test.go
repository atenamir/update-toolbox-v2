package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestPlatformRouteRejectsTraversalAndReportsAsyncFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux customer execution fixture")
	}
	state, err := os.MkdirTemp(".", ".platform-state-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	state, err = filepath.Abs(state)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg := runtimeconfig.Default()
	cfg.Target = runtimeconfig.Target{OS: "linux", Arch: runtime.GOARCH}
	cfg.BackupDir = "/tmp"
	cfg.StateDir = state
	cfg.LogFile = filepath.Join(state, "updatetoolbox.log")
	cfg.BundleRoot = root
	cfg.VersionFiles = map[string]string{"baadbaan": filepath.Join(root, "version.txt")}
	cfg.StagingExecution = true
	cfg.RequireBundleSignature = true
	cfg.BundlePublicKey = strings.Repeat("a", 64)
	read, write := "read-token-with-sufficient-length", "write-token-with-sufficient-length"
	h, err := NewHandlerWithMutationToken(application.Service{}, read, write, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, r)
		return res
	}
	if res := request("POST", "/patch?version=../bad", write); res.Code != 400 {
		t.Fatalf("traversal accepted: %d", res.Code)
	}
	if res := request("GET", "/patch?version=release.tar.gz", write); res.Code != 405 {
		t.Fatalf("GET mutation accepted: %d", res.Code)
	}
	if res := request("POST", "/patch?version=release.tar.gz", read); res.Code != 401 {
		t.Fatalf("read token accepted: %d", res.Code)
	}
	if err := os.WriteFile(filepath.Join(root, "release.tar.gz"), []byte("invalid signed archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "release.tar.gz.sig"), make([]byte, 64), 0600); err != nil {
		t.Fatal(err)
	}
	if res := request("POST", "/patch?version=release.tar.gz", write); res.Code != 200 {
		t.Fatalf("async admission failed: %d %s", res.Code, res.Body.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.(*managedHandler).WaitBackground(ctx); err != nil {
		t.Fatal(err)
	}
	res := request("GET", "/state?version=release.tar.gz", read)
	var status struct {
		Failed    bool   `json:"is_failed"`
		Completed bool   `json:"is_complated"`
		Percent   string `json:"percent"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &status); err != nil || !status.Failed || status.Completed || status.Percent == "100" {
		t.Fatalf("invalid failure state %d %s", res.Code, res.Body.String())
	}
	if _, err := os.Stat(filepath.Join(state, "state.json")); !os.IsNotExist(err) {
		t.Fatal("invalid bundle reached execution journal")
	}
}

func TestPlatformAsyncUpdateProgressAndRepeatedPatch(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux customer execution fixture")
	}
	state, err := os.MkdirTemp(".", ".platform-success-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	state, err = filepath.Abs(state)
	if err != nil {
		t.Fatal(err)
	}
	root, repo := t.TempDir(), t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
	}
	git("init")
	git("config", "user.email", "fixture@example.invalid")
	git("config", "user.name", "Fixture")
	for i, content := range []string{"old", "new"} {
		if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", "app.txt")
		git("commit", "-m", content)
		git("tag", []string{"v1.0.0", "v1.1.0"}[i])
	}
	cfg := runtimeconfig.Default()
	cfg.Target = runtimeconfig.Target{OS: "linux", Arch: runtime.GOARCH}
	cfg.StateDir, cfg.BundleRoot, cfg.StagingExecution = state, root, true
	cfg.LogFile = filepath.Join(state, "updatetoolbox.log")
	cfg.RequireBundleSignature = true
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg.BundlePublicKey = hex.EncodeToString(pub)
	releases := []patch.Manifest{
		{Version: "1.0.0", PackageVersion: patch.PackageVersion{Baadbaan: "v1.0.0", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1"}},
		{Version: "1.1.0", PackageVersion: patch.PackageVersion{Baadbaan: "v1.1.0", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1"}},
	}
	bundle := filepath.Join(root, "release.tar.gz")
	if err := patch.BuildMultiComponentPackageForTarget(releases, map[string]string{"baadbaan": repo}, bundle, &cfg.Target); err != nil {
		t.Fatal(err)
	}
	sealed := filepath.Join(root, "release.utbx")
	if err := patch.SealBundleContext(context.Background(), bundle, sealed, priv.Seed()); err != nil {
		t.Fatal(err)
	}
	versionFile := filepath.Join(root, "version.txt")
	if err := os.WriteFile(versionFile, []byte("v1.0.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.VersionFiles = map[string]string{"baadbaan": versionFile}
	cfg.Workflows = map[string][]string{"baadbaan": orchestrator.CheckV1Coverage("baadbaan", nil).Required}
	for _, name := range cfg.Workflows["baadbaan"] {
		cfg.Commands[name] = runtimeconfig.Command{Executable: "/bin/true"}
	}
	for _, suffix := range []string{"maintenance-enter", "snapshot-backup", "internal-start", "health-check", "maintenance-exit", "rollback", "rollback-health-check"} {
		cfg.Commands["baadbaan."+suffix] = runtimeconfig.Command{Executable: "/bin/true"}
	}
	cfg.Commands["baadbaan.files-apply"] = runtimeconfig.Command{Executable: "/bin/sh", Args: []string{"-c", "sleep 1; printf '%s\\n' \"$1\" > \"$2\"", "apply", "{to_version}", "{version_file}"}}
	read, write := "read-token-with-sufficient-length", "write-token-with-sufficient-length"
	h, err := NewHandlerWithMutationToken(application.Service{}, read, write, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, r)
		return res
	}
	type view struct {
		Completed   bool   `json:"is_complated"`
		Failed      bool   `json:"is_failed"`
		Percent     int    `json:"percent_value"`
		Code        string `json:"code"`
		OperationID string `json:"operation_id"`
	}
	status := func() view {
		t.Helper()
		res := request("GET", "/state?version=release.utbx", read)
		var v view
		if err := json.Unmarshal(res.Body.Bytes(), &v); err != nil || res.Code != 200 {
			t.Fatalf("bad platform state %d %s", res.Code, res.Body.String())
		}
		return v
	}
	start := func() string {
		t.Helper()
		res := request("POST", "/patch?version=release.utbx", write)
		var accepted struct {
			OperationID string `json:"operation_id"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &accepted); err != nil || res.Code != 200 || accepted.OperationID == "" {
			t.Fatalf("update not accepted: %d %s", res.Code, res.Body.String())
		}
		return accepted.OperationID
	}
	firstID := start()
	last := 0
	intermediate := false
	deadline := time.Now().Add(20 * time.Second)
	for {
		v := status()
		if v.Failed || v.Percent < last || v.Percent > 100 {
			t.Fatalf("invalid update progress: %+v", v)
		}
		if v.Percent > 0 && v.Percent < 100 {
			intermediate = true
		}
		if v.Completed {
			if v.Percent != 100 || v.OperationID != firstID || !intermediate {
				t.Fatalf("incomplete progress evidence: %+v", v)
			}
			break
		}
		last = v.Percent
		if time.Now().After(deadline) {
			t.Fatal("platform update timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.(*managedHandler).WaitBackground(ctx); err != nil {
		t.Fatal(err)
	}
	secondID := start()
	if firstID == secondID {
		t.Fatal("attempt identity reused")
	}
	if err := h.(*managedHandler).WaitBackground(ctx); err != nil {
		t.Fatal(err)
	}
	v := status()
	if !v.Failed || v.Completed || v.Code != "already_current" {
		t.Fatalf("repeated patch not rejected correctly: %+v", v)
	}
	old := request("GET", "/state?version=release.utbx&operation_id="+firstID, read)
	var original view
	if err := json.Unmarshal(old.Body.Bytes(), &original); err != nil || old.Code != 200 || !original.Completed || original.OperationID != firstID {
		t.Fatalf("original receipt lost: %s", old.Body.String())
	}
	if res := request("GET", "/state?version=release.utbx&legacy_http=1", read); res.Code != 500 {
		t.Fatalf("legacy failure code %d", res.Code)
	}
	// A fresh handler must still return the persisted final receipt.
	h, err = NewHandlerWithMutationToken(application.Service{}, read, write, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := status(); got.Code != "already_current" {
		t.Fatalf("receipt lost after restart: %+v", got)
	}
	logged, err := os.ReadFile(cfg.LogFile)
	if err != nil || !strings.Contains(string(logged), "Update process succeeded") || !strings.Contains(string(logged), "You are already using this version.") {
		t.Fatalf("API did not share operational log: %v", err)
	}

}
