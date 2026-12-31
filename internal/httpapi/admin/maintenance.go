package admin

import (
	"context"
	"errors"
	"net/http"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/maintenance"
)

func (h *Handler) reauth(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &request) {
		return
	}
	token, err := h.auth.Reauthenticate(r.Context(), currentSession(r), request.Password, h.client(r))
	if errors.Is(err, auth.ErrInvalidCredentials) {
		apiErrorReason(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "ADMIN_PASSWORD_INVALID", "Incorrect administrator password")
		return
	}
	if errors.Is(err, auth.ErrLoginLocked) {
		apiError(w, r, http.StatusTooManyRequests, "REAUTH_LOCKED", "Reauthentication temporarily locked")
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"token": token, "expires_in_seconds": 300})
}

func (h *Handler) requireReauth(w http.ResponseWriter, r *http.Request) bool {
	if !h.auth.ConsumeReauth(currentSession(r), r.Header.Get("X-Reauth-Token")) {
		apiError(w, r, http.StatusForbidden, "REAUTH_REQUIRED", "Verify the administrator password again to continue")
		return false
	}
	return true
}

func (h *Handler) checkpoint(w http.ResponseWriter, r *http.Request) {
	if !h.requireReauth(w, r) {
		return
	}
	if h.maintenance.Driver() == config.Postgres {
		apiError(w, r, http.StatusBadRequest, "CHECKPOINT_UNSUPPORTED", "PostgreSQL manages checkpoints automatically")
		return
	}
	result, err := h.maintenance.Checkpoint(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	if err := h.auth.RecordAdminAudit(r.Context(), currentSession(r), "maintenance.checkpoint", "database", "main", h.client(r), map[string]any{"busy": result.Busy, "checkpointed_frames": result.Checkpointed}); err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"busy": result.Busy, "log_frames": result.LogFrames, "checkpointed_frames": result.Checkpointed, "duration_ms": result.Duration.Milliseconds()})
}

func (h *Handler) integrityCheck(w http.ResponseWriter, r *http.Request) {
	if !h.requireReauth(w, r) {
		return
	}
	result, err := h.maintenance.IntegrityCheck(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	if err := h.auth.RecordAdminAudit(r.Context(), currentSession(r), "maintenance.integrity_check", "database", "main", h.client(r), map[string]any{"result": result}); err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]string{"result": result})
}

func (h *Handler) createBackup(w http.ResponseWriter, r *http.Request) {
	if !h.requireReauth(w, r) {
		return
	}
	if h.maintenance.Driver() == config.Postgres {
		session, client := currentSession(r), h.client(r)
		job, err := h.maintenance.StartBackup(func(ctx context.Context, job maintenance.BackupJob) error {
			id := job.ID
			summary := map[string]any{"job_id": job.ID, "status": job.Status, "driver": config.Postgres}
			if job.Backup != nil {
				id = job.Backup.Name
				summary["size_bytes"] = job.Backup.SizeBytes
			}
			return h.auth.RecordAdminAudit(ctx, session, "backup.create", "backup", id, client, summary)
		})
		if errors.Is(err, maintenance.ErrBackupBusy) {
			apiError(w, r, http.StatusConflict, "BACKUP_BUSY", "A backup is already running")
			return
		}
		if err != nil {
			apiError(w, r, http.StatusServiceUnavailable, "BACKUP_UNAVAILABLE", "Install matching PostgreSQL client tools to enable backups")
			return
		}
		response.JSON(w, r, http.StatusAccepted, job)
		return
	}
	item, err := h.maintenance.CreateBackup(r.Context(), "")
	if err != nil {
		internalError(w, r)
		return
	}
	if err := h.auth.RecordAdminAudit(r.Context(), currentSession(r), "backup.create", "backup", item.Name, h.client(r), map[string]any{"size_bytes": item.SizeBytes}); err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusCreated, item)
}

func (h *Handler) listBackups(w http.ResponseWriter, r *http.Request) {
	items, err := h.maintenance.ListBackups()
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"items": items, "driver": h.maintenance.Driver(), "available": h.maintenance.BackupAvailable(), "job": h.maintenance.BackupJob()})
}
