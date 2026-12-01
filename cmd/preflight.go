package cmd

import (
	"fmt"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	toolboxversion "github.com/atenamir/update-toolbox-v2/internal/version"
	"github.com/spf13/cobra"
)

func newPreflightCmd() *cobra.Command {
	var scheme string
	var allowDowngrade bool
	var allowSame bool
	var allowUnordered bool

	command := &cobra.Command{
		Use:   "preflight <patch.tar.gz> <installed-version-file>",
		Short: "Check that a patch matches the installed version",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			manifest, err := patch.ReadVerifiedPatchManifest(args[0])
			if err != nil {
				return err
			}

			transition, err := patch.CheckInstalledVersionWithPolicy(
				manifest,
				args[1],
				toolboxversion.TransitionPolicy{
					Scheme:         toolboxversion.Scheme(strings.ToLower(strings.TrimSpace(scheme))),
					AllowDowngrade: allowDowngrade,
					AllowSame:      allowSame,
					AllowUnordered: allowUnordered,
				},
			)
			if err != nil {
				return err
			}

			_, err = fmt.Fprintf(
				cmd.OutOrStdout(),
				"Installed version matches patch source: %s\nVersion transition: %s -> %s (%s)\n",
				manifest.FromVersion,
				transition.Source,
				transition.Target,
				transition.Change,
			)
			return err
		},
	}

	command.Flags().StringVar(
		&scheme,
		"version-scheme",
		string(toolboxversion.SchemeAuto),
		"version scheme: auto, semver, numeric, or opaque",
	)
	command.Flags().BoolVar(
		&allowSame,
		"allow-same-version",
		false,
		"accept an explicitly requested same-version transition",
	)
	command.Flags().BoolVar(
		&allowDowngrade,
		"allow-downgrade",
		false,
		"accept a downgrade during this non-destructive check",
	)
	command.Flags().BoolVar(
		&allowUnordered,
		"allow-unordered-version",
		false,
		"accept unequal opaque versions whose order cannot be proven",
	)

	return command
}
