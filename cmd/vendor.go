package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/spf13/cobra"
)

func newVendorCreateCmd() *cobra.Command {
	var key string
	command := &cobra.Command{
		Use:   "vendor-create <source-composer.lock> <prepared-target-root> <new-artifact-dir>",
		Short: "Build a signed offline vendor artifact from a prepared release tree",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			seed, err := patch.ReadSigningSeed(key)
			if err != nil {
				return err
			}
			defer clear(seed)
			for i := range args {
				args[i], err = filepath.Abs(args[i])
				if err != nil {
					return err
				}
			}
			return patch.BuildVendorArtifact(cmd.Context(), args[0], args[1], args[2], seed)
		},
	}
	command.Flags().StringVar(&key, "key", "", "Private Ed25519 seed file")
	_ = command.MarkFlagRequired("key")
	return command
}

func newVendorExtractCmd() *cobra.Command {
	var public string
	command := &cobra.Command{
		Use:   "vendor-extract <artifact-dir> <source-composer.lock>",
		Short: "Authenticate and extract vendor into a private lab workspace (no live apply)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			source, err := filepath.Abs(args[1])
			if err != nil {
				return err
			}
			dir, err := patch.ExtractVendorArtifact(cmd.Context(), args[0], source, public)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), dir)
			return err
		},
	}
	command.Flags().StringVar(&public, "public-key", "", "Trusted Ed25519 public key")
	_ = command.MarkFlagRequired("public-key")
	return command
}
