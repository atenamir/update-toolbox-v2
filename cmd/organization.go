package cmd

import (
	"encoding/json"
	"errors"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/organization"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

func newOrganizationCmd() *cobra.Command {
	var configPath string
	var acknowledge bool
	root := &cobra.Command{Use: "organization", Short: "Scoped V1-compatible organization snapshots"}
	root.PersistentFlags().StringVar(&configPath, "config", "", "Trusted staging runtime configuration")
	root.AddCommand(&cobra.Command{Use: "catalog", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(organization.Catalog())
	}})
	root.AddCommand(&cobra.Command{Use: "backup <organization-id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := runtimeconfig.Load(configPath)
		if err != nil {
			return err
		}
		p, err := application.RunOrganization(cmd.Context(), cfg, args[0], "backup", "")
		if p.OperationID != "" {
			err = errors.Join(err, json.NewEncoder(cmd.OutOrStdout()).Encode(p))
		}
		return err
	}})
	restore := &cobra.Command{Use: "restore <organization-id> <backup-id>", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		if !acknowledge {
			return errors.New("--ack-restore required")
		}
		cfg, err := runtimeconfig.Load(configPath)
		if err != nil {
			return err
		}
		p, err := application.RunOrganization(cmd.Context(), cfg, args[0], "restore", args[1])
		if p.OperationID != "" {
			err = errors.Join(err, json.NewEncoder(cmd.OutOrStdout()).Encode(p))
		}
		return err
	}}
	restore.Flags().BoolVar(&acknowledge, "ack-restore", false, "Confirm restore scope and organization identity")
	root.AddCommand(restore)
	var offline bool
	reconcile := &cobra.Command{Use: "reconcile <organization-id> <backup|restore> <operation-id>", Short: "Verify exact unresolved tenant operation without modifying database rows", Args: cobra.ExactArgs(3), RunE: func(cmd *cobra.Command, args []string) error {
		if !offline {
			return errors.New("--ack-offline required: independently fence writers and verify the old operation stopped")
		}
		cfg, err := runtimeconfig.Load(configPath)
		if err != nil {
			return err
		}
		p, err := application.ReconcileOrganization(cmd.Context(), cfg, args[0], args[1], args[2])
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(p)
	}}
	reconcile.Flags().BoolVar(&offline, "ack-offline", false, "Confirm independent offline writer and stale lock verification")
	root.AddCommand(reconcile)
	root.AddCommand(&cobra.Command{Use: "progress <organization-id> <backup|restore>", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := runtimeconfig.Load(configPath)
		if err != nil {
			return err
		}
		p, err := application.OrganizationStatus(cfg, args[0], args[1])
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(p)
	}})
	return root
}
