package dbbackup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// Inventory records object identities and a fingerprint of selected schema
// definitions. It does not record application data or prove privilege visibility.
// The approved account must have visibility of every object in its schema.
// All writers, including DDL and events, must be fenced by the caller.
type Inventory struct {
	Objects      []string `json:"objects"`
	SchemaSHA256 string   `json:"schema_sha256,omitempty"`
}

var ErrUnexpectedObjects = errors.New("unexpected database objects; controlled schema reconciliation required before import")

const maxInventoryBytes = 8 << 20
const maxInventoryObjects = 50000

// HEX encodes identifiers without relying on SQL identifier escaping or
// delimiter conventions. The query is constant; DATABASE() selects the
// approved schema supplied through the client argument vector.
const inventoryQuery = `SELECT CONCAT('TABLE:',TABLE_TYPE,':',HEX(TABLE_NAME)) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('ROUTINE:',ROUTINE_TYPE,':',HEX(ROUTINE_NAME)) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('TRIGGER:',HEX(TRIGGER_NAME)) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('EVENT:',HEX(EVENT_NAME)) FROM information_schema.EVENTS WHERE EVENT_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('DEFINITION:',HEX(JSON_ARRAY('table',TABLE_NAME,TABLE_TYPE,ENGINE,TABLE_COLLATION,TABLE_COMMENT))) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('DEFINITION:',HEX(JSON_ARRAY('column',TABLE_NAME,COLUMN_NAME,ORDINAL_POSITION,COLUMN_TYPE,IS_NULLABLE,COLUMN_DEFAULT,EXTRA,CHARACTER_SET_NAME,COLLATION_NAME,GENERATION_EXPRESSION,COLUMN_COMMENT))) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('DEFINITION:',HEX(JSON_ARRAY('index',TABLE_NAME,INDEX_NAME,NON_UNIQUE,SEQ_IN_INDEX,COLUMN_NAME,COLLATION,SUB_PART,INDEX_TYPE,INDEX_COMMENT))) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('DEFINITION:',HEX(JSON_ARRAY('constraint',TABLE_NAME,CONSTRAINT_NAME,CONSTRAINT_TYPE))) FROM information_schema.TABLE_CONSTRAINTS WHERE TABLE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('DEFINITION:',HEX(JSON_ARRAY('key-column',TABLE_NAME,CONSTRAINT_NAME,COLUMN_NAME,ORDINAL_POSITION,POSITION_IN_UNIQUE_CONSTRAINT,REFERENCED_TABLE_SCHEMA,REFERENCED_TABLE_NAME,REFERENCED_COLUMN_NAME))) FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('DEFINITION:',HEX(JSON_ARRAY('foreign-key',TABLE_NAME,CONSTRAINT_NAME,UNIQUE_CONSTRAINT_SCHEMA,UNIQUE_CONSTRAINT_NAME,MATCH_OPTION,UPDATE_RULE,DELETE_RULE,REFERENCED_TABLE_NAME))) FROM information_schema.REFERENTIAL_CONSTRAINTS WHERE CONSTRAINT_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('DEFINITION:',HEX(JSON_ARRAY('check',TABLE_NAME,CONSTRAINT_NAME,CHECK_CLAUSE))) FROM information_schema.CHECK_CONSTRAINTS WHERE CONSTRAINT_SCHEMA=DATABASE()
UNION ALL SELECT IF(VIEW_DEFINITION IS NULL,'INVISIBLE',CONCAT('DEFINITION:',HEX(JSON_ARRAY('view',TABLE_NAME,VIEW_DEFINITION,CHECK_OPTION,DEFINER,SECURITY_TYPE)))) FROM information_schema.VIEWS WHERE TABLE_SCHEMA=DATABASE()
UNION ALL SELECT IF(ROUTINE_DEFINITION IS NULL,'INVISIBLE',CONCAT('DEFINITION:',HEX(JSON_ARRAY('routine',ROUTINE_NAME,ROUTINE_TYPE,DTD_IDENTIFIER,ROUTINE_DEFINITION,IS_DETERMINISTIC,SQL_DATA_ACCESS,SECURITY_TYPE,SQL_MODE,DEFINER)))) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA=DATABASE()
UNION ALL SELECT CONCAT('DEFINITION:',HEX(JSON_ARRAY('parameter',SPECIFIC_NAME,ORDINAL_POSITION,PARAMETER_MODE,PARAMETER_NAME,DTD_IDENTIFIER))) FROM information_schema.PARAMETERS WHERE SPECIFIC_SCHEMA=DATABASE()
UNION ALL SELECT IF(ACTION_STATEMENT IS NULL,'INVISIBLE',CONCAT('DEFINITION:',HEX(JSON_ARRAY('trigger',TRIGGER_NAME,EVENT_MANIPULATION,EVENT_OBJECT_TABLE,ACTION_ORDER,ACTION_STATEMENT,ACTION_TIMING,SQL_MODE,DEFINER)))) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA=DATABASE()
UNION ALL SELECT IF(EVENT_DEFINITION IS NULL,'INVISIBLE',CONCAT('DEFINITION:',HEX(JSON_ARRAY('event',EVENT_NAME,EVENT_DEFINITION,EVENT_TYPE,EXECUTE_AT,INTERVAL_VALUE,INTERVAL_FIELD,STARTS,ENDS,STATUS,ON_COMPLETION,SQL_MODE,DEFINER,TIME_ZONE)))) FROM information_schema.EVENTS WHERE EVENT_SCHEMA=DATABASE()`

func (i Inventory) Validate() error {
	if i.Objects == nil || len(i.Objects) > maxInventoryObjects {
		return errors.New("invalid database object inventory")
	}
	if i.SchemaSHA256 != "" {
		digest, err := hex.DecodeString(i.SchemaSHA256)
		if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != i.SchemaSHA256 {
			return errors.New("invalid schema fingerprint")
		}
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
		var definitions []string
		for _, line := range strings.Split(string(data[:len(data)-1]), "\n") {
			if line == "INVISIBLE" {
				return Inventory{}, errors.New("database account cannot inspect all object definitions")
			}
			if payload, ok := strings.CutPrefix(line, "DEFINITION:"); ok {
				decoded, err := hex.DecodeString(payload)
				if err != nil || len(decoded) == 0 || strings.ToUpper(payload) != payload {
					return Inventory{}, errors.New("invalid schema definition record")
				}
				definitions = append(definitions, payload)
				continue
			}
			out.Objects = append(out.Objects, line)
		}
		sort.Strings(out.Objects)
		if len(definitions) > 0 {
			sort.Strings(definitions)
			hash := sha256.New()
			for _, definition := range definitions {
				_, _ = io.WriteString(hash, definition+"\n")
			}
			out.SchemaSHA256 = hex.EncodeToString(hash.Sum(nil))
		}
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
	docker, err := runtimeconfig.ExecutableFromEnv("TOOLBOX_DOCKER_BIN", "docker")
	if err != nil {
		return Inventory{}, err
	}
	client, err := runtimeconfig.ExecutableFromEnv("TOOLBOX_CONTAINER_MARIADB_BIN", "mariadb")
	if err != nil {
		return Inventory{}, err
	}
	args := []string{"compose", "-f", r.ComposeFile, "run", "--rm", "--no-deps", "-T", "-e", "MYSQL_PWD", r.DatabaseService,
		client, "--batch", "--skip-column-names", "--raw", "--user=" + r.Username, "--host=" + r.Host, "--port=" + r.Port, "--database=" + r.Database, "--execute=" + inventoryQuery}
	cmd := exec.CommandContext(ctx, docker, args...)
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
	inventory, err := parseInventory(output.Bytes())
	if err != nil {
		return Inventory{}, err
	}
	if inventory.SchemaSHA256 == "" {
		if len(inventory.Objects) != 0 {
			return Inventory{}, errors.New("schema definitions unavailable")
		}
		digest := sha256.Sum256(nil)
		inventory.SchemaSHA256 = hex.EncodeToString(digest[:])
	}
	return inventory, nil
}

// CheckNoUnexpectedObjects refuses a destructive import when unknown
// objects exist. We cannot prove their provenance or safely drop them.
// Missing source objects may be recreated by the verified SQL dump.
func (i Inventory) CheckApprovedUnexpectedObjects(current Inventory, approved []string) error {
	if err := i.Validate(); err != nil {
		return err
	}
	if err := current.Validate(); err != nil {
		return err
	}
	allow := Inventory{Objects: append([]string{}, approved...)}
	if err := allow.Validate(); err != nil {
		return err
	}
	expected := map[string]bool{}
	for _, o := range i.Objects {
		expected[o] = true
	}
	for _, o := range approved {
		if expected[o] {
			return errors.New("migration approval includes a preexisting object")
		}
		expected[o] = true
	}
	for _, o := range current.Objects {
		if !expected[o] {
			return errors.Join(ErrUnexpectedObjects, errors.New("object not covered by exact migration approval"))
		}
	}
	return nil
}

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
			return ErrUnexpectedObjects
		}
	}
	return nil
}

func (i Inventory) CheckEqual(current Inventory) error {
	if err := i.CheckNoUnexpectedObjects(current); err != nil {
		return err
	}
	if i.SchemaSHA256 != current.SchemaSHA256 {
		return errors.New("database schema definitions differ from approved snapshot")
	}
	if len(i.Objects) != len(current.Objects) {
		return errors.New("database object inventory differs from approved snapshot")
	}
	return nil
}
