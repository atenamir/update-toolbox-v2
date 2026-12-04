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
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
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
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("nonempty API bearer token is required")
	}
	mux := http.NewServeMux()
	authenticate := func(w http.ResponseWriter, r *http.Request) bool {
		provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if provided == r.Header.Get("Authorization") || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		if !authenticate(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		mode := "read-only"
		if cfg != nil && cfg.StagingExecution {
			mode = "staging"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "mode": mode})
	})
	mux.HandleFunc("POST /v1/preflight", func(w http.ResponseWriter, r *http.Request) {
		if !authenticate(w, r) {
			return
		}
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
		request, cleanup, err := snapshotPreflightScope(cfg, request)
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
			http.Error(w, "preflight rejected", http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	if cfg != nil {
		if err := cfg.Validate(); err != nil {
			return nil, fmt.Errorf("invalid API workflow configuration: %w", err)
		}
		if cfg.StagingExecution {
			mux.HandleFunc("POST /v1/staging/update", func(w http.ResponseWriter, r *http.Request) {
				if !authenticate(w, r) {
					return
				}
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
				scoped, cleanup, err := snapshotPreflightScope(cfg, application.PreflightRequest{BundlePath: request.BundlePath})
				if err != nil {
					http.Error(w, "bundle outside approved inventory", http.StatusUnprocessableEntity)
					return
				}
				defer cleanup()
				// Keep the normal server write timeout for read-only endpoints.
				// This explicitly enabled staging route has a bounded longer deadline.
				if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(60 * time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
					http.Error(w, "cannot configure update deadline", http.StatusInternalServerError)
					return
				}
				ctx, cancel := context.WithTimeout(r.Context(), 25*time.Minute)
				defer cancel()
				result, err := service.RunStagingUpdate(ctx, *cfg, scoped.BundlePath)
				if err != nil {
					http.Error(w, "staging update failed; inspect operation state", http.StatusConflict)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(result.Result)
			})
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
			scoped, cleanup, err := snapshotPreflightScope(cfg, request.Preflight)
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
			_ = json.NewEncoder(w).Encode(result)
		})
	}
	return mux, nil
}
