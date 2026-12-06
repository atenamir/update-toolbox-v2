package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/engine"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// managedHandler tracks detached HTTP jobs so graceful shutdown does not
// abandon compensation. The existing synchronous update route is unchanged.
type managedHandler struct {
	http.Handler
	jobs *platformJobs
}

func (h *managedHandler) WaitBackground(ctx context.Context) error {
	h.jobs.mu.Lock()
	done := h.jobs.done
	h.jobs.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type platformJobs struct {
	mu     sync.Mutex
	done   chan struct{}
	active application.PlatformReceipt
}

func (j *platformJobs) begin(p application.PlatformReceipt) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.done = make(chan struct{})
	j.active = p
}
func (j *platformJobs) update(p application.PlatformReceipt) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.active = p
}
func (j *platformJobs) finish() {
	j.mu.Lock()
	defer j.mu.Unlock()
	close(j.done)
	j.done = nil
	j.active = application.PlatformReceipt{}
}
func (j *platformJobs) status(name string) (application.PlatformReceipt, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.active, j.done != nil && j.active.Filename == name
}

// registerPlatformRoutes keeps the V1 filename-keyed UI contract, without
// accepting the insecure unauthenticated GET mutation or legacy unsigned
// package format. The uploaded V2 bundle and detached signature are copied
// through the same rooted scope used by the synchronous API.
func registerPlatformRoutes(mux *http.ServeMux, host context.Context, service application.Service, cfg runtimeconfig.Config, jobs *platformJobs, readAuth, writeAuth func(http.ResponseWriter, *http.Request) bool, admit func(http.ResponseWriter) bool, release func(), setCancel func(context.CancelFunc)) {
	mux.HandleFunc("POST /patch", func(w http.ResponseWriter, r *http.Request) {
		if !writeAuth(w, r) {
			return
		}
		name := r.URL.Query().Get("version")
		if !application.ValidPlatformFilename(name) {
			http.Error(w, "invalid bundle filename", http.StatusBadRequest)
			return
		}
		if !admit(w) {
			return
		}
		accepted := false
		defer func() {
			if !accepted {
				release()
			}
		}()
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(cfg.UpdateTimeout())); err != nil && !errors.Is(err, http.ErrNotSupported) {
			http.Error(w, "cannot configure update deadline", http.StatusInternalServerError)
			return
		}
		if err := host.Err(); err != nil {
			http.Error(w, "server shutting down", http.StatusServiceUnavailable)
			return
		}
		scoped, cleanup, err := snapshotPreflightScopeContext(r.Context(), &cfg, application.PreflightRequest{BundlePath: filepath.Join(cfg.BundleRoot, name)})
		if err != nil {
			application.LogRejectedUpload(cfg)
			http.Error(w, "bundle or signature outside approved inventory", http.StatusUnprocessableEntity)
			return
		}
		if err := host.Err(); err != nil {
			cleanup()
			http.Error(w, "server shutting down", http.StatusServiceUnavailable)
			return
		}
		id, err := orchestrator.NewOperationID()
		if err != nil {
			cleanup()
			http.Error(w, "cannot reserve operation ID", http.StatusServiceUnavailable)
			return
		}
		p := application.PlatformReceipt{Filename: name, OperationID: id, Status: "queued"}
		if err := application.SavePlatformReceipt(cfg, p); err != nil {
			cleanup()
			http.Error(w, "cannot persist platform request", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(host, cfg.UpdateTimeout())
		setCancel(cancel)
		jobs.begin(p)
		accepted = true
		go func() {
			defer func() {
				cancel()
				setCancel(nil)
				cleanup()
				jobs.finish()
				release()
			}()
			local := service
			local.OperationID = id
			local.Progress = func(result engine.Result) {
				p.OperationID = result.OperationID
				p.Status = "running"
				p.Progress = result.State.Progress()
				jobs.update(p)
				// The actual execution journal was already persisted. A
				// receipt write failure cannot authorize further mutations
				// or erase that journal. A stale receipt after a crash is
				// conservatively reported as interrupted.
				_ = application.SavePlatformReceipt(cfg, p)
			}
			result, runErr := local.RunStagingUpdate(ctx, cfg, scoped.BundlePath)
			if result.OperationID != "" {
				p.OperationID = result.OperationID
				p.Progress = result.State.Progress()
			}
			if runErr != nil {
				p.Status = "failed"
				p.Code, p.Message = publicUpdateError(runErr)
				if p.Progress.Percent == 100 {
					p.Progress.Percent = 99
				}
			} else {
				p.Status = "succeeded"
			}
			if err := application.SavePlatformReceipt(cfg, p); err != nil {
				p.Status = "failed"
				p.Code = "receipt_unavailable"
				p.Message = "Update receipt unavailable; inspect operation state."
				if p.Progress.Percent == 100 {
					p.Progress.Percent = 99
				}
			}
			jobs.update(p)
		}()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "GOOD", "status": "accepted", "operation_id": id})
	})
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		if !readAuth(w, r) {
			return
		}
		name := r.URL.Query().Get("version")
		if !application.ValidPlatformFilename(name) {
			http.Error(w, "invalid bundle filename", http.StatusBadRequest)
			return
		}
		id := r.URL.Query().Get("operation_id")
		if id != "" && !orchestrator.ValidOperationID(id) {
			http.Error(w, "invalid operation ID", http.StatusBadRequest)
			return
		}
		p, active := jobs.status(name)
		if !active || (id != "" && p.OperationID != id) {
			var err error
			if id == "" {
				p, err = application.ReadPlatformReceipt(cfg, name)
			} else {
				p, err = application.ReadPlatformReceiptByID(cfg, name, id)
			}
			if errors.Is(err, os.ErrNotExist) {
				if id != "" {
					http.Error(w, "operation not found", http.StatusNotFound)
					return
				}
				p = application.PlatformReceipt{Filename: name, Status: "Not Started"}
			} else if err != nil {
				http.Error(w, "platform state unavailable", http.StatusServiceUnavailable)
				return
			} else if p.Status == "queued" || p.Status == "running" {
				// No worker in this server owns this receipt. Never imply
				// an interrupted operation automatically resumed.
				p = application.ReconcilePlatformReceipt(cfg, p)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		// Opt-in legacy failure status; preserve existing JSON polling by default.
		if r.URL.Query().Get("legacy_http") == "1" && p.Status == "failed" {
			w.WriteHeader(http.StatusInternalServerError)
		}
		_ = json.NewEncoder(w).Encode(struct {
			IsCompleted  bool   `json:"is_complated"`
			IsFailed     bool   `json:"is_failed"`
			MessageFail  string `json:"message_fail"`
			Percent      string `json:"percent"`
			State        string `json:"state"`
			OperationID  string `json:"operation_id,omitempty"`
			Code         string `json:"code,omitempty"`
			PercentValue int    `json:"percent_value"`
			CurrentStage string `json:"current_stage,omitempty"`
		}{p.Status == "succeeded", p.Status == "failed", p.Message, strconv.Itoa(p.Progress.Percent), p.Status, p.OperationID, p.Code, p.Progress.Percent, p.Progress.CurrentStage})
	})
}
