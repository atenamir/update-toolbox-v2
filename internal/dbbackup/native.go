package dbbackup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// NativeRequest uses local MariaDB Unix socket authentication. It deliberately
// never accepts a password or remote host, and has no customer-facing endpoint.
// Run as an OS user authorised to connect to the disposable test database.
type NativeRequest struct {
	Database string
	Username string
}

// NativeDump invokes the locally installed mariadb-dump binary, rather than
// Docker. This is a Linux laboratory adapter, not a production backup workflow.
func NativeDump(ctx context.Context, r NativeRequest) (Result, error) {
	var zero Result
	if ctx == nil {
		return zero, errors.New("context is required")
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if runtime.GOOS != "linux" {
		return zero, errors.New("native MariaDB dump requires Linux")
	}
	if !databasePattern.MatchString(r.Database) {
		return zero, errors.New("invalid database name")
	}
	if !databasePattern.MatchString(r.Username) {
		return zero, errors.New("invalid database username")
	}

	args := []string{
		"--protocol=socket",
		"--single-transaction", "--quick", "--routines", "--events", "--triggers", "--add-drop-table",
		"--user=" + r.Username,
		"--", r.Database,
	}
	dump, err := runtimeconfig.ExecutableFromEnv("TOOLBOX_NATIVE_MARIADB_DUMP_BIN", "mariadb-dump")
	if err != nil {
		return zero, err
	}
	cmd := exec.CommandContext(ctx, dump, args...)
	// The local Unix socket selects the authenticated OS principal.
	cmd.Env = filteredNativeEnv(os.Environ())
	return writeVerifiedDump(ctx, "toolbox-native-dbbackup-*", cmd, "", "native mariadb-dump", r.Database)
}

// Strip inherited credential environment variables so that the local socket
// authentication choice cannot silently become a password-based connection.
func filteredNativeEnv(env []string) []string {
	result := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "MYSQL_PWD", "MARIADB_PWD", "MYSQL_HOST", "MYSQL_TCP_PORT", "MYSQL_UNIX_PORT":
			continue
		}
		result = append(result, entry)
	}
	return result
}
