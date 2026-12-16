package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

// newOperationCmd inspects persisted update state; it never mutates an
// interrupted journal or removes a stale lock automatically.
func newOperationCmd() *cobra.Command {
	var configPath string
	root := &cobra.Command{
		Use:   "operation",
		Short: "Inspect durable execution status and archived successful operations",
	}
	root.PersistentFlags().StringVar(&configPath, "config", "", "Trusted JSON runtime configuration")
	root.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show the current operation from the host journal",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			status, err := application.CurrentOperation(cfg)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(status)
		},
	})
	root.AddCommand(&cobra.Command{
		Use:   "history <operation-id>",
		Short: "Show an archived successful execution by exact ID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			status, err := application.CompletedOperation(cfg, args[0])
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(status)
		},
	})
	var acknowledge bool
	recover := &cobra.Command{
		Use:     "recover-staging <operation-id>",
		Aliases: []string{"recover"},
		Short:   "Retry compensation from a durable execution journal",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !acknowledge {
				return errors.New("--ack-offline required: verify the previous process and its external commands have stopped")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			executable, err := os.Executable()
			if err != nil {
				return err
			}
			target := filepath.Clean(executable)
			if strings.HasSuffix(target, ".previous") {
				target = strings.TrimSuffix(target, ".previous")
			}
			return application.RecoverOperationWithCapability(cmd.Context(), cfg, args[0], &application.SelfUpdateExecution{Target: target})
		},
	}
	recover.Flags().BoolVar(&acknowledge, "ack-offline", false, "Confirm previous execution and external commands are stopped")
	root.AddCommand(recover)
	var confirmed bool
	reconcile := &cobra.Command{
		Use:     "reconcile-staging <operation-id>",
		Aliases: []string{"reconcile"},
		Short:   "Archive a compensated failure after independent health verification",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !confirmed {
				return errors.New("--ack-recovered required: independently verify restored files, database and service health")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			return application.ReconcileOperation(cfg, args[0])
		},
	}
	reconcile.Flags().BoolVar(&confirmed, "ack-recovered", false, "Confirm independently verified recovery")
	root.AddCommand(reconcile)
	var forwardConfirmed bool
	forward := &cobra.Command{
		Use:   "reconcile-forward <operation-id>",
		Short: "Archive an interrupted verified release after independent public health checks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !forwardConfirmed {
				return errors.New("--ack-forward required: independently finish release and verify writer safety")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			executable, err := os.Executable()
			if err != nil {
				return err
			}
			target := filepath.Clean(executable)
			if strings.HasSuffix(target, ".previous") {
				target = strings.TrimSuffix(target, ".previous")
			}
			return application.ReconcileForwardWithCapability(cmd.Context(), cfg, args[0], &application.SelfUpdateExecution{Target: target})
		},
	}
	forward.Flags().BoolVar(&forwardConfirmed, "ack-forward", false, "Confirm external processes and forward release have been independently reconciled")
	root.AddCommand(forward)
	var offline bool
	unlock := &cobra.Command{
		Use:   "clear-stale-lock <operation-id>",
		Short: "Clear a verified stale Linux staging lock",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !offline {
				return errors.New("--ack-offline required: independently verify all external commands have stopped")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			if !cfg.ExecutionEnabled() {
				return errors.New("explicit execution configuration required")
			}
			journal, err := orchestrator.OpenJournal(cfg.StateDir)
			if err != nil {
				return err
			}
			return journal.ClearStaleLock(args[0])
		},
	}
	unlock.Flags().BoolVar(&offline, "ack-offline", false, "Confirm external processes and remote mutations are stopped")
	root.AddCommand(unlock)
	var orphanOffline bool
	orphan := &cobra.Command{
		Use:   "clear-orphaned-lock",
		Short: "Clear a verified dead-owner lock when no journal was published",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !orphanOffline {
				return errors.New("--ack-offline required: independently verify all external commands have stopped")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			if !cfg.ExecutionEnabled() {
				return errors.New("explicit execution configuration required")
			}
			journal, err := orchestrator.OpenJournal(cfg.StateDir)
			if err != nil {
				return err
			}
			return journal.ClearOrphanedLock()
		},
	}
	orphan.Flags().BoolVar(&orphanOffline, "ack-offline", false, "Confirm all external processes have stopped")
	root.AddCommand(orphan)
	var keep int
	var age time.Duration
	var apply bool
	prune := &cobra.Command{
		Use:     "prune-staging",
		Aliases: []string{"prune"},
		Short:   "Plan cleanup of old successful archived workspaces (dry run by default)",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			result, err := application.PruneCompletedStaging(cmd.Context(), cfg, keep, age, apply)
			if encodeErr := json.NewEncoder(cmd.OutOrStdout()).Encode(result); encodeErr != nil {
				return errors.Join(err, encodeErr)
			}
			return err
		},
	}
	prune.Flags().IntVar(&keep, "keep", 3, "Minimum number of archived successful workspaces to retain")
	prune.Flags().DurationVar(&age, "older-than", 7*24*time.Hour, "Minimum age before a successful workspace is eligible")
	prune.Flags().BoolVar(&apply, "apply", false, "Explicitly remove eligible workspaces; default is dry run")
	root.AddCommand(prune)
	var nativeKeep int
	var nativeAge time.Duration
	var nativeApply, nativeAck bool
	native := &cobra.Command{Use: "prune-native", Short: "Review old verified native snapshots (dry run by default)", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if nativeApply && !nativeAck {
			return errors.New("--ack-retention required: confirm external backup retention policy")
		}
		cfg, err := runtimeconfig.Load(configPath)
		if err != nil {
			return err
		}
		result, err := application.PruneNativeSnapshots(cmd.Context(), cfg, nativeKeep, nativeAge, nativeApply)
		return errors.Join(err, json.NewEncoder(cmd.OutOrStdout()).Encode(result))
	}}
	native.Flags().IntVar(&nativeKeep, "keep", 3, "Minimum verified archived snapshots retained per component")
	native.Flags().DurationVar(&nativeAge, "older-than", 7*24*time.Hour, "Minimum snapshot age")
	native.Flags().BoolVar(&nativeApply, "apply", false, "Delete reviewed eligible native snapshots")
	native.Flags().BoolVar(&nativeAck, "ack-retention", false, "Confirm approved external backup retention")
	root.AddCommand(native)
	return root
}
