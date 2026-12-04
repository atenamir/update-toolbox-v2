package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestPlatformRouteRejectsTraversalAndReportsAsyncFailure(t *testing.T) {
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
	cfg.Target = runtimeconfig.Target{OS: "linux", Arch: "amd64"}
	cfg.BackupDir = "/tmp"
	cfg.StateDir = state
	cfg.BundleRoot = root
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
