package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/version"
)

// NewHandler exposes a deliberately read-only V2 API. A bearer token is
// mandatory even when served on loopback. A later update API must use the
// very same application service and require separate authorization.
func NewHandler(service application.Service, token string) (http.Handler, error) {
	return NewHandlerWithConfig(service, token, nil)
}

// NewHandlerWithConfig additionally exposes a read-only command-plan endpoint.
// Configuration is loaded by the operator at server startup, not by HTTP clients.
func NewHandlerWithConfig(service application.Service, token string, cfg *runtimeconfig.Config) (http.Handler, error) {
	return NewHandlerWithMutationToken(service, token, "", cfg)
}

// NewHandlerWithMutationToken keeps observation and mutation privileges separate.
func NewHandlerWithMutationToken(service application.Service, token, mutationToken string, cfg *runtimeconfig.Config) (http.Handler, error) {
	return NewHandlerWithContext(context.Background(), service, token, mutationToken, cfg)
}

// NewHandlerWithContext binds accepted asynchronous platform jobs to the
// server lifetime, not the initiating HTTP request.
func NewHandlerWithContext(host context.Context, service application.Service, token, mutationToken string, cfg *runtimeconfig.Config) (http.Handler, error) {
	if host == nil {
		return nil, errors.New("server context required")
	}
	jobs := &platformJobs{}
	if cfg != nil && cfg.ExecutionEnabled() && (len(mutationToken) < 24 || mutationToken == token) {
		return nil, errors.New("mutation API requires a distinct token of at least 24 characters")
	}
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("nonempty API bearer token is required")
	}
	mux := http.NewServeMux()
	authenticateToken := func(w http.ResponseWriter, r *http.Request, expected string) bool {
		provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if provided == r.Header.Get("Authorization") || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return false
		}
		return true
	}
	authenticate := func(w http.ResponseWriter, r *http.Request) bool {
		return authenticateToken(w, r, token)
	}
	// Bound expensive snapshot/verification requests before disk allocation.
	// Keep health and operation status accessible while an update runs.
	heavy := make(chan struct{}, 1)
	admit := func(w http.ResponseWriter) bool {
		select {
		case heavy <- struct{}{}:
			return true
		default:
			http.Error(w, "another artifact operation is active", http.StatusTooManyRequests)
			return false
		}
	}
	var activeMu sync.Mutex
	var activeCancel context.CancelFunc
	setCancel := func(cancel context.CancelFunc) {
		activeMu.Lock()
		defer activeMu.Unlock()
		activeCancel = cancel
	}
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		if !authenticate(w, r) {
			return
		}
		_, _ = w.Write([]byte("pong"))
	})
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		if !authenticate(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		mode := "read-only"
		if cfg != nil && cfg.StagingExecution {
			mode = "staging"
		} else if cfg != nil && cfg.ProductionExecution {
			mode = "production"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "mode": mode})
	})
	mux.HandleFunc("POST /v1/preflight", func(w http.ResponseWriter, r *http.Request) {
		if !authenticate(w, r) {
			return
		}
		if !admit(w) {
			return
		}
		defer func() { <-heavy }()
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		defer r.Body.Close()
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var request application.PreflightRequest
		if err := decoder.Decode(&request); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		var trailing any
		if err := decoder.Decode(&trailing); err != io.EOF {
			http.Error(w, "unexpected trailing JSON", http.StatusBadRequest)
			return
		}
		request, cleanup, err := snapshotPreflightScopeContext(r.Context(), cfg, request)
		if err != nil {
			http.Error(w, "request outside approved API inventory", http.StatusUnprocessableEntity)
			return
		}
		defer cleanup()
		var result application.PreflightResult
		if cfg != nil {
			result, err = service.PreflightWithConfig(r.Context(), *cfg, request)
		} else {
			result, err = service.Preflight(r.Context(), request)
		}
		if err != nil {
			code, message := publicUpdateError(err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "error": message})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	if cfg != nil {
		if err := cfg.Validate(); err != nil {
			return nil, fmt.Errorf("invalid API workflow configuration: %w", err)
		}
		if cfg.ExecutionEnabled() {
			if cfg.RequireBundleSignature && cfg.BundlePublicKey != "" && cfg.BundleRoot != "" && cfg.StateDir != "" {
				registerPlatformRoutes(mux, host, service, *cfg, jobs, authenticate, func(w http.ResponseWriter, r *http.Request) bool { return authenticateToken(w, r, mutationToken) }, admit, func() { <-heavy }, setCancel)
			}
			if cfg.Organization != nil {
				registerOrganization(mux, *cfg, func(w http.ResponseWriter, r *http.Request) bool { return authenticateToken(w, r, mutationToken) }, admit, func() { <-heavy })
			}
			updateHandler := func(w http.ResponseWriter, r *http.Request) {
				if !authenticateToken(w, r, mutationToken) {
					return
				}
				if !admit(w) {
					return
				}
				defer func() { <-heavy }()
				// Keep the normal server write timeout for read-only endpoints.
				// This explicitly enabled staging route has a bounded longer deadline.
				if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(cfg.UpdateTimeout() + cfg.RecoveryTimeout() + 5*time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
					http.Error(w, "cannot configure update deadline", http.StatusInternalServerError)
					return
				}
				ctx, cancel := context.WithTimeout(r.Context(), cfg.UpdateTimeout())
				activeMu.Lock()
				activeCancel = cancel
				activeMu.Unlock()
				defer func() {
					activeMu.Lock()
					activeCancel = nil
					activeMu.Unlock()
					cancel()
				}()
				r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
				defer r.Body.Close()
				var request struct {
					BundlePath string `json:"bundle_path"`
				}
				decoder := json.NewDecoder(r.Body)
				decoder.DisallowUnknownFields()
				if err := decoder.Decode(&request); err != nil {
					http.Error(w, "invalid request", http.StatusBadRequest)
					return
				}
				var trailing any
				if err := decoder.Decode(&trailing); err != io.EOF {
					http.Error(w, "invalid request", http.StatusBadRequest)
					return
				}
				scoped, cleanup, err := snapshotPreflightScopeContext(ctx, cfg, application.PreflightRequest{BundlePath: request.BundlePath})
				if err != nil {
					application.LogRejectedUpload(*cfg)
					http.Error(w, "bundle outside approved inventory", http.StatusUnprocessableEntity)
					return
				}
				defer cleanup()
				result, err := service.RunUpdate(ctx, *cfg, scoped.BundlePath)
				writeStagingUpdateResponse(w, result, err)
			}
			mux.HandleFunc("POST /v1/update", updateHandler)
			if cfg.StagingExecution {
				mux.HandleFunc("POST /v1/staging/update", updateHandler)
			}
			stop := func(w http.ResponseWriter, r *http.Request) {
				if !authenticateToken(w, r, mutationToken) {
					return
				}
				activeMu.Lock()
				defer activeMu.Unlock()
				if activeCancel == nil {
					http.Error(w, "no active API update", http.StatusConflict)
					return
				}
				activeCancel()
				// Cancellation is a request, never proof that remote writers stopped.
				w.WriteHeader(http.StatusAccepted)
			}
			mux.HandleFunc("POST /v1/operations/stop", stop)
			mux.HandleFunc("POST /stop", stop)
		}
		mux.HandleFunc("GET /v1/operations/current", func(w http.ResponseWriter, r *http.Request) {
			if !authenticate(w, r) {
				return
			}
			record, err := application.CurrentOperation(*cfg)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					http.Error(w, "no current operation", http.StatusNotFound)
					return
				}
				http.Error(w, "operation state unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(record)
		})
		mux.HandleFunc("GET /v1/operations/history/{id}", func(w http.ResponseWriter, r *http.Request) {
			if !authenticate(w, r) {
				return
			}
			record, err := application.CompletedOperation(*cfg, r.PathValue("id"))
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					http.Error(w, "operation not found", http.StatusNotFound)
					return
				}
				http.Error(w, "operation history unavailable", http.StatusUnprocessableEntity)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(record)
		})
		mux.HandleFunc("POST /v1/workflow/plan", func(w http.ResponseWriter, r *http.Request) {
			if !authenticate(w, r) {
				return
			}
			if !admit(w) {
				return
			}
			defer func() { <-heavy }()
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			defer r.Body.Close()
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			var request application.WorkflowPlanRequest
			if err := decoder.Decode(&request); err != nil {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			var trailing any
			if err := decoder.Decode(&trailing); err != io.EOF {
				http.Error(w, "unexpected trailing JSON", http.StatusBadRequest)
				return
			}
			scoped, cleanup, err := snapshotPreflightScopeContext(r.Context(), cfg, request.Preflight)
			if err != nil {
				http.Error(w, "request outside approved API inventory", http.StatusUnprocessableEntity)
				return
			}
			defer cleanup()
			request.Preflight = scoped
			result, err := service.PlanWorkflow(r.Context(), *cfg, request)
			if err != nil {
				// Do not leak absolute host filesystem paths or command arguments.
				http.Error(w, "workflow preflight or configuration rejected", http.StatusUnprocessableEntity)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			// Never return executable paths or configured arguments over HTTP.
			for i := range result.Commands.Steps {
				result.Commands.Steps[i].Executable = ""
				result.Commands.Steps[i].Args = nil
			}
			_ = json.NewEncoder(w).Encode(result)
		})
	}
	return &managedHandler{Handler: mux, jobs: jobs}, nil
}

// writeStagingUpdateResponse preserves the operation ID on failure without
// exposing internal command output or private workspace paths.
func writeStagingUpdateResponse(w http.ResponseWriter, result application.StagingUpdateResult, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		code, message := publicUpdateError(err)
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(struct {
			Error       string `json:"error"`
			Code        string `json:"code"`
			OperationID string `json:"operation_id,omitempty"`
		}{
			Error:       message,
			Code:        code,
			OperationID: result.OperationID,
		})
		return
	}
	_ = json.NewEncoder(w).Encode(application.OperationRecord{OperationID: result.OperationID, State: result.State, Progress: result.State.Progress()})
}

func publicUpdateError(err error) (string, string) {
	switch {
	case errors.Is(err, version.ErrSameVersion):
		return "already_current", "You are already using this version."
	case errors.Is(err, version.ErrDowngrade):
		return "downgrade_forbidden", "Installing an older version is not allowed."
	case errors.Is(err, version.ErrInstalledMismatch):
		return "source_version_mismatch", "The patch does not match the installed version."
	default:
		return "update_rejected", "Update rejected or failed; inspect operation state."
	}
}
