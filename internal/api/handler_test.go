package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/engine"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/version"
)

func TestNewHandlerRequiresToken(t *testing.T) {
	if _, err := NewHandler(application.Service{}, ""); err == nil {
		t.Fatal("expected missing API token to be rejected")
	}
}

func TestReadOnlyAPIRequiresAuthAndRejectsBadJSON(t *testing.T) {
	handler, err := NewHandler(application.Service{}, "a-test-token-with-sufficient-length")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", res.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	req.Header.Set("Authorization", "Bearer a-test-token-with-sufficient-length")
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", res.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/v1/preflight", bytes.NewBufferString(`{"unknown":1}`))
	req.Header.Set("Authorization", "Bearer a-test-token-with-sufficient-length")
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("expected invalid body 400, got %d: %s", res.Code, res.Body.String())
	}
}

func TestAPIIsReadOnly(t *testing.T) {
	handler, err := NewHandler(application.Service{}, "a-test-token-with-sufficient-length")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/apply", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer a-test-token-with-sufficient-length")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("apply should not be exposed: got %d", res.Code)
	}
}

func TestWorkflowAPIRequiresAuthAndRejectsBadJSON(t *testing.T) {
	c := runtimeconfig.Default()
	handler, err := NewHandlerWithConfig(application.Service{}, "a-test-token-with-sufficient-length", &c)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/workflow/plan", strings.NewReader("{}"))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("workflow must require token: %d", recorder.Code)
	}
	request = httptest.NewRequest(http.MethodPost, "/v1/workflow/plan", strings.NewReader(`{"unexpected":"field"}`))
	request.Header.Set("Authorization", "Bearer a-test-token-with-sufficient-length")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("workflow must reject unknown fields: %d", recorder.Code)
	}
}

func TestOperationHTTPStatusAndHistoryRequireAuthentication(t *testing.T) {
	cfg := runtimeconfig.Default()
	stateDir, err := os.MkdirTemp(".", ".toolbox-state-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(stateDir) })
	cfg.StateDir, err = filepath.Abs(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandlerWithConfig(application.Service{}, "a-test-token-with-sufficient-length", &cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/v1/operations/current", "/v1/operations/history/validoperation123"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("%s without token got %d", target, res.Code)
		}
		req.Header.Set("Authorization", "Bearer a-test-token-with-sufficient-length")
		res = httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusNotFound {
			t.Fatalf("%s empty journal should give 404, got %d", target, res.Code)
		}
	}
}

func TestPreflightErrorDoesNotExposeHostPath(t *testing.T) {
	handler, err := NewHandler(application.Service{}, "a-test-token-with-sufficient-length")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/preflight", strings.NewReader(`{"bundle_path":"/nonexistent/private/customer-release.tar.gz"}`))
	req.Header.Set("Authorization", "Bearer a-test-token-with-sufficient-length")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusUnprocessableEntity || strings.Contains(res.Body.String(), "customer-release") {
		t.Fatalf("unexpected preflight response: %d %s", res.Code, res.Body.String())
	}
}

func TestStagingMutationTokenIsSeparate(t *testing.T) {
	cfg := runtimeconfig.Default()
	cfg.StagingExecution = true
	read := "read-token-with-sufficient-length"
	write := "write-token-with-sufficient-length"
	if _, err := NewHandlerWithConfig(application.Service{}, read, &cfg); err == nil {
		t.Fatal("missing mutation token accepted")
	}
	if _, err := NewHandlerWithMutationToken(application.Service{}, read, read, &cfg); err == nil {
		t.Fatal("shared token accepted")
	}
	handler, err := NewHandlerWithMutationToken(application.Service{}, read, write, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/staging/update", "/v1/operations/stop"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+read)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("read token authorized mutation %s: %d", path, res.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/operations/stop", nil)
	req.Header.Set("Authorization", "Bearer "+write)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusConflict {
		t.Fatalf("unexpected no-active-operation status %d", res.Code)
	}
}

func TestProductionAPIUsesGenericUpdateRouteOnly(t *testing.T) {
	cfg := runtimeconfig.Default()
	cfg.Target = runtimeconfig.Target{OS: "linux", Arch: "amd64"}
	cfg.BackupDir = "/tmp"
	cfg.StateDir = "/var/lib/update-toolbox/state"
	cfg.BundleRoot = "/var/lib/update-toolbox/bundles"
	cfg.DurableBackupDir = "/var/lib/update-toolbox/backups"
	cfg.BundlePublicKey = strings.Repeat("01", 32)
	cfg.RequireBundleSignature = true
	cfg.RequireDeploymentChecks = true
	cfg.NativeServiceBackup = true
	cfg.ProductionExecution = true
	read := "read-token-with-sufficient-length"
	write := "write-token-with-sufficient-length"
	handler, err := NewHandlerWithMutationToken(application.Service{}, read, write, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/update", strings.NewReader("{}"))
	request.Header.Set("Authorization", "Bearer "+read)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("read token authorized production update: %d", response.Code)
	}
	request = httptest.NewRequest(http.MethodPost, "/v1/staging/update", strings.NewReader("{}"))
	request.Header.Set("Authorization", "Bearer "+write)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("staging route exposed in production: %d", response.Code)
	}
}

func TestStagingFailureResponsePreservesOperationIDWithoutLeakingDetails(t *testing.T) {
	for _, id := range []string{"operation123", ""} {
		result := application.StagingUpdateResult{
			Result:    engine.Result{OperationID: id},
			Workspace: "/private/customer-workspace",
		}
		res := httptest.NewRecorder()
		writeStagingUpdateResponse(res, result, errors.New("private command output"))
		if res.Code != http.StatusConflict || res.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("unexpected response: %d %v", res.Code, res.Header())
		}
		var body map[string]string
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["operation_id"] != id || body["error"] == "" {
			t.Fatalf("unexpected response body: %v", body)
		}
		if strings.Contains(res.Body.String(), "private") {
			t.Fatal("failure response exposed private details")
		}
	}
}

func TestVersionErrorsAreMachineReadable(t *testing.T) {
	for err, want := range map[error]string{version.ErrSameVersion: "already_current", version.ErrDowngrade: "downgrade_forbidden", version.ErrInstalledMismatch: "source_version_mismatch"} {
		res := httptest.NewRecorder()
		writeStagingUpdateResponse(res, application.StagingUpdateResult{}, err)
		var body map[string]string
		if decodeErr := json.Unmarshal(res.Body.Bytes(), &body); decodeErr != nil || body["code"] != want {
			t.Fatalf("unexpected error response %s", res.Body.String())
		}
	}
}
