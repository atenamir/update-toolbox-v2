package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func registerOrganization(mux *http.ServeMux, cfg runtimeconfig.Config, auth func(http.ResponseWriter, *http.Request) bool, admit func(http.ResponseWriter) bool, release func()) {
	mutate := func(action string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !auth(w, r) {
				return
			}
			if !admit(w) {
				return
			}
			defer release()
			if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(cfg.OrganizationTimeout() + 5*time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
				http.Error(w, "cannot set organization deadline", 500)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			defer r.Body.Close()
			d := json.NewDecoder(r.Body)
			d.DisallowUnknownFields()
			var req struct {
				OrganizationID string `json:"organization_id"`
				BackupID       string `json:"backup_id,omitempty"`
				Acknowledge    bool   `json:"ack_restore,omitempty"`
			}
			if err := d.Decode(&req); err != nil {
				http.Error(w, "invalid organization request", 400)
				return
			}
			var trailing any
			if err := d.Decode(&trailing); err != io.EOF || (action == "restore" && !req.Acknowledge) {
				http.Error(w, "invalid organization request or missing restore acknowledgment", 400)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), cfg.OrganizationTimeout())
			defer cancel()
			p, err := application.RunOrganization(ctx, cfg, req.OrganizationID, action, req.BackupID)
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(struct {
					Error    string                           `json:"error"`
					Progress application.OrganizationProgress `json:"progress"`
				}{"organization operation rejected or failed; inspect local state", p})
				return
			}
			_ = json.NewEncoder(w).Encode(p)
		}
	}
	progress := func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		p, err := application.OrganizationStatus(cfg, r.URL.Query().Get("organization_id"), r.URL.Query().Get("action"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				http.Error(w, "organization operation not found", 404)
			} else {
				http.Error(w, "organization status unavailable", 422)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p)
	}
	for _, prefix := range []string{"", "/v1"} {
		mux.HandleFunc("POST "+prefix+"/backup-organization", mutate("backup"))
		mux.HandleFunc("POST "+prefix+"/backup-organization-restore", mutate("restore"))
		mux.HandleFunc("GET "+prefix+"/backup-organization-progress", progress)
	}
}
