package cmd

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/servicebackup"
	"github.com/spf13/cobra"
)

func newServiceBackupLabCmd() *cobra.Command {
	var configPath string
	var ack bool
	command := &cobra.Command{
		Use:   "service-backup-lab <baadbaan|technical>",
		Short: "Create a verified SQL and storage/app backup using Docker Compose on WSL lab",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !ack || os.Getenv("TOOLBOX_ALLOW_LAB_EXEC") != "1" {
				return errors.New("lab backup requires --ack-lab and TOOLBOX_ALLOW_LAB_EXEC=1")
			}
			if runtime.GOOS != "linux" {
				return errors.New("lab backup is Linux-only")
			}
			release, err := os.ReadFile("/proc/sys/kernel/osrelease")
			if err != nil || !strings.Contains(strings.ToLower(string(release)), "microsoft") {
				return errors.New("lab backup runs only on disposable WSL")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			snapshot, err := servicebackup.CreateFromHostDocker(cmd.Context(), cfg, args[0])
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Lab service snapshot (temporary, sensitive): %s\n", snapshot)
			return err
		},
	}
	command.Flags().StringVar(&configPath, "config", "", "Trusted host JSON inventory")
	command.Flags().BoolVar(&ack, "ack-lab", false, "Acknowledge disposable WSL backup execution")
	return command
}
