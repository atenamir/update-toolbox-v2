package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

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
			var display *updateTable
			if showProgress {
				display = newUpdateTable(cmd.ErrOrStderr())
				service.Log = display.WriteLine
			}
			result, err := service.RunStagingUpdate(cmd.Context(), cfg, args[0])
			if display != nil {
				display.Close()
			}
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

func newProductionUpdateCmd() *cobra.Command {
	var configPath string
	var acknowledge, showProgress bool
	command := &cobra.Command{
		Use:   "update <bundle>",
		Short: "Execute a signed, production-admitted multi-component update",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !acknowledge {
				return errors.New("--ack-production required")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			if !cfg.ProductionExecution {
				return errors.New("runtime configuration does not enable production execution")
			}
			executable, err := os.Executable()
			if err != nil {
				return err
			}
			service := application.Service{SelfUpdate: &application.SelfUpdateExecution{Target: filepath.Clean(executable)}}
			var display *updateTable
			if showProgress {
				display = newUpdateTable(cmd.ErrOrStderr())
				service.Log = display.WriteLine
			}
			result, err := service.RunUpdate(cmd.Context(), cfg, args[0])
			if display != nil {
				display.Close()
			}
			if result.OperationID != "" {
				return errors.Join(err, json.NewEncoder(cmd.OutOrStdout()).Encode(result))
			}
			return err
		},
	}
	command.Flags().StringVar(&configPath, "config", "", "Trusted production runtime configuration")
	command.Flags().BoolVar(&showProgress, "progress", true, "Display durable step progress on stderr")
	command.Flags().BoolVar(&acknowledge, "ack-production", false, "Acknowledge production mutation and verified recovery prerequisites")
	return command
}
