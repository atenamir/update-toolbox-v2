package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

func newStagingUpdateCmd() *cobra.Command {
	var configPath string
	var ack, showProgress bool
	command := &cobra.Command{
		Use:   "update-staging <bundle.tar.gz>",
		Short: "Execute configured multi-component update on an isolated staging host",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !ack {
				return errors.New("--ack-staging required")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			service := application.Service{}
			if showProgress {
				service.Log = func(line string) { printUpdateLog(cmd.ErrOrStderr(), line) }
			}
			result, err := service.RunStagingUpdate(cmd.Context(), cfg, args[0])
			if result.OperationID != "" {
				return errors.Join(err, json.NewEncoder(cmd.OutOrStdout()).Encode(result))
			}
			return err
		},
	}
	command.Flags().StringVar(&configPath, "config", "", "Trusted JSON staging configuration")
	command.Flags().BoolVar(&showProgress, "progress", true, "Display durable step progress on stderr")
	command.Flags().BoolVar(&ack, "ack-staging", false, "Acknowledge disposable staging environment")
	return command
}

// Color only an interactive terminal; redirected logs and JSON remain plain.
func printUpdateLog(w io.Writer, line string) {
	if f, ok := w.(*os.File); ok && os.Getenv("TERM") != "dumb" {
		if _, noColor := os.LookupEnv("NO_COLOR"); !noColor {
			if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
				switch {
				case strings.Contains(line, " [ERROR] "):
					line = "\x1b[31m" + line + "\x1b[0m"
				case strings.Contains(line, " [SUCCESS] "):
					line = "\x1b[32m" + line + "\x1b[0m"
				case strings.Contains(line, " [WARN] "):
					line = "\x1b[33m" + line + "\x1b[0m"
				}
			}
		}
	}
	_, _ = fmt.Fprintln(w, line)
}
