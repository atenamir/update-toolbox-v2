package application

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

var platformFilename = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,254}$")

// PlatformReceipt binds the filename polled by the V1-style UI to a V2
// operation. The execution journal remains authoritative for recovery.
type PlatformReceipt struct {
	Filename    string                `json:"filename"`
	OperationID string                `json:"operation_id,omitempty"`
	Status      string                `json:"status"`
	Code        string                `json:"code,omitempty"`
	Message     string                `json:"message,omitempty"`
	Progress    orchestrator.Progress `json:"progress"`
}

func ValidPlatformFilename(name string) bool { return platformFilename.MatchString(name) }

func receiptFilename(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "platform-" + hex.EncodeToString(sum[:]) + ".json"
}

func SavePlatformReceipt(cfg runtimeconfig.Config, p PlatformReceipt) error {
	if !ValidPlatformFilename(p.Filename) {
		return errors.New("invalid bundle filename")
	}
	if _, err := orchestrator.OpenJournal(cfg.StateDir); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if p.OperationID != "" {
		if !orchestrator.ValidOperationID(p.OperationID) {
			return errors.New("invalid receipt operation ID")
		}
		if err := writeRecoveryFile(cfg.StateDir, "platform-operation-"+p.OperationID+".json", b); err != nil {
			return err
		}
	}
	return writeRecoveryFile(cfg.StateDir, receiptFilename(p.Filename), b)
}

func ReadPlatformReceipt(cfg runtimeconfig.Config, name string) (PlatformReceipt, error) {
	return readPlatformReceipt(cfg, name, "")
}

// ReadPlatformReceiptByID retains the exact attempt even when a filename is reused.
func ReadPlatformReceiptByID(cfg runtimeconfig.Config, name, id string) (PlatformReceipt, error) {
	if !orchestrator.ValidOperationID(id) {
		return PlatformReceipt{}, errors.New("invalid receipt operation ID")
	}
	return readPlatformReceipt(cfg, name, id)
}
func readPlatformReceipt(cfg runtimeconfig.Config, name, id string) (PlatformReceipt, error) {
	var p PlatformReceipt
	if !ValidPlatformFilename(name) {
		return p, errors.New("invalid bundle filename")
	}
	if _, err := orchestrator.OpenJournal(cfg.StateDir); err != nil {
		return p, err
	}
	recordName := receiptFilename(name)
	if id != "" {
		recordName = "platform-operation-" + id + ".json"
	}
	b, err := readPrivateRecord(cfg.StateDir, recordName, 8192)
	if err != nil {
		return p, err
	}
	if err := strictRecordJSON(b, &p); err != nil {
		return p, err
	}
	if p.Filename != name || (id != "" && p.OperationID != id) || p.Progress.Percent < 0 || p.Progress.Percent > 100 {
		return PlatformReceipt{}, errors.New("platform receipt identity mismatch")
	}
	switch p.Status {
	case "queued", "running", "failed", "succeeded":
	default:
		return PlatformReceipt{}, errors.New("invalid platform receipt status")
	}
	if (p.Status == "succeeded") != (p.Progress.Percent == 100) {
		return PlatformReceipt{}, errors.New("invalid terminal platform progress")
	}
	return p, nil
}

// ReconcilePlatformReceipt derives a read-only view of a stale receipt from
// its exact operation. An existing lock is never ignored or removed.
func ReconcilePlatformReceipt(cfg runtimeconfig.Config, p PlatformReceipt) PlatformReceipt {
	p.Status = "failed"
	p.Code = "interrupted"
	p.Message = "Update interrupted; inspect operation state."
	if p.OperationID == "" {
		return p
	}
	// Successful immutable history is independent of another operation's lock.
	if archived, err := CompletedOperation(cfg, p.OperationID); err == nil {
		p.Status = "succeeded"
		p.Code = ""
		p.Message = ""
		p.Progress = archived.Progress
		return p
	}
	if _, err := os.Lstat(filepath.Join(cfg.StateDir, "operation.lock")); !errors.Is(err, os.ErrNotExist) {
		return p
	}
	record, err := CurrentOperation(cfg)
	if err != nil || record.OperationID != p.OperationID {
		record, err = CompletedOperation(cfg, p.OperationID)
	}
	if err != nil || record.OperationID != p.OperationID || record.State.Status != orchestrator.ExecutionSucceeded {
		return p
	}
	// Recheck after reading the journal to avoid accepting an active lock.
	if _, err := os.Lstat(filepath.Join(cfg.StateDir, "operation.lock")); !errors.Is(err, os.ErrNotExist) {
		return p
	}
	p.Status = "succeeded"
	p.Code = ""
	p.Message = ""
	p.Progress = record.Progress
	return p
}
