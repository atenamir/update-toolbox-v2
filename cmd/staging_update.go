package cmd

import (
	"encoding/json"
	"errors"
	"fmt"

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
				service.Log = func(line string) { _, _ = fmt.Fprintln(cmd.ErrOrStderr(), line) }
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
