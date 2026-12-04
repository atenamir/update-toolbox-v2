package dbbackup

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// Inventory records object identities, not their definitions or contents.
// The approved account must have visibility of every object in its schema.
// All writers, including DDL and events, must be fenced by the caller.
type Inventory struct {
	Objects []string `json:"objects"`
}

const maxInventoryBytes = 8 << 20
const maxInventoryObjects = 50000

// HEX encodes identifiers without relying on SQL identifier escaping or
// delimiter conventions. The query is constant; DATABASE() selects the
// approved schema supplied through the client argument vector.
const inventoryQuery = `SELECT CONCAT('TABLE:',TABLE_TYPE,':',HEX(TABLE_NAME)) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('ROUTINE:',ROUTINE_TYPE,':',HEX(ROUTINE_NAME)) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('TRIGGER:',HEX(TRIGGER_NAME)) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('EVENT:',HEX(EVENT_NAME)) FROM information_schema.EVENTS WHERE EVENT_SCHEMA=DATABASE()`

func (i Inventory) Validate() error {
	if i.Objects == nil || len(i.Objects) > maxInventoryObjects {
		return errors.New("invalid database object inventory")
	}
	total := 0
	for n, object := range i.Objects {
		total += len(object) + 1
		if total > maxInventoryBytes || (n > 0 && i.Objects[n-1] >= object) {
			return errors.New("database object inventory must be bounded, sorted and unique")
		}
		prefix, name, ok := strings.Cut(object, ":")
		if !ok {
			return errors.New("invalid database object inventory entry")
		}
		switch prefix {
		case "TABLE":
			kind, rest, ok := strings.Cut(name, ":")
			if !ok {
				return errors.New("missing table type")
			}
			switch kind {
			case "BASE TABLE", "VIEW", "SEQUENCE", "SYSTEM VERSIONED":
			default:
				return errors.New("unsupported database table type")
			}
			name = rest
		case "ROUTINE":
			kind, rest, ok := strings.Cut(name, ":")
			if !ok || (kind != "FUNCTION" && kind != "PROCEDURE") {
				return errors.New("unsupported database routine type")
			}
			name = rest
		case "TRIGGER", "EVENT":
		default:
			return errors.New("unsupported database object type")
		}
		decoded, err := hex.DecodeString(name)
		if err != nil || len(decoded) == 0 || len(decoded) > 256 || strings.ToUpper(name) != name {
			return errors.New("invalid database object identifier")
		}
	}
	return nil
}

func parseInventory(data []byte) (Inventory, error) {
	out := Inventory{Objects: []string{}}
	if len(data) > maxInventoryBytes {
		return Inventory{}, errors.New("database inventory exceeds byte limit")
	}
	if len(data) != 0 {
		if data[len(data)-1] != '\n' {
			return Inventory{}, errors.New("incomplete database inventory output")
		}
		out.Objects = strings.Split(string(data[:len(data)-1]), "\n")
		sort.Strings(out.Objects)
	}
	return out, out.Validate()
}

func CaptureInventory(ctx context.Context, r Request) (Inventory, error) {
	if ctx == nil {
		return Inventory{}, errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return Inventory{}, err
	}
	if err := r.validate(); err != nil {
		return Inventory{}, err
	}
	args := []string{"compose", "-f", r.ComposeFile, "run", "--rm", "--no-deps", "-T", "-e", "MYSQL_PWD", r.DatabaseService,
		"mariadb", "--batch", "--skip-column-names", "--raw", "--user=" + r.Username, "--host=" + r.Host, "--port=" + r.Port, "--database=" + r.Database, "--execute=" + inventoryQuery}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "MYSQL_PWD="+r.Password)
	var output bytes.Buffer
	cmd.Stdout = &boundedDumpWriter{writer: &output, remaining: maxInventoryBytes}
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return Inventory{}, fmt.Errorf("database inventory query failed: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Inventory{}, err
	}
	return parseInventory(output.Bytes())
}

// CheckNoUnexpectedObjects refuses a destructive import when unknown
// objects exist. We cannot prove their provenance or safely drop them.
// Missing source objects may be recreated by the verified SQL dump.
func (i Inventory) CheckNoUnexpectedObjects(current Inventory) error {
	if err := i.Validate(); err != nil {
		return err
	}
	if err := current.Validate(); err != nil {
		return err
	}
	expected := make(map[string]bool, len(i.Objects))
	for _, object := range i.Objects {
		expected[object] = true
	}
	for _, object := range current.Objects {
		if !expected[object] {
			return errors.New("unexpected database objects; controlled schema reconciliation required before import")
		}
	}
	return nil
}

func (i Inventory) CheckEqual(current Inventory) error {
	if err := i.CheckNoUnexpectedObjects(current); err != nil {
		return err
	}
	if len(i.Objects) != len(current.Objects) {
		return errors.New("database object inventory differs from approved snapshot")
	}
	return nil
}
