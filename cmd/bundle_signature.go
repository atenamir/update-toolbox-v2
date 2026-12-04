package cmd

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/spf13/cobra"
)

func writeNewPrivateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

func newSigningKeyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "signing-key-create <private-seed-file>",
		Short: "Create a private Ed25519 seed and print its public key in hex",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			public, private, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				return err
			}
			if err := writeNewPrivateFile(args[0], private.Seed()); err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), hex.EncodeToString(public))
			return err
		},
	}
}

func newBundleSignCmd() *cobra.Command {
	var key string
	cmd := &cobra.Command{
		Use:   "bundle-sign <bundle.tar.gz>",
		Short: "Sign a verified bundle into a detached .sig file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			seed, err := patch.ReadSigningSeed(key)
			if err != nil {
				return err
			}
			defer clear(seed)
			snapshot, cleanup, err := patch.CaptureBundleSnapshotInContext(cmd.Context(), "", args[0])
			if err != nil {
				return err
			}
			defer cleanup()
			_, digest, err := patch.ReadPrivateBundleSnapshotIdentityContext(cmd.Context(), snapshot)
			if err != nil {
				return err
			}
			signature, err := patch.BundleSignature(digest, seed)
			if err != nil {
				return err
			}
			return writeNewPrivateFile(args[0]+".sig", signature)
		},
	}
	cmd.Flags().StringVar(&key, "key", "", "Private signing seed file (never on customer servers)")
	_ = cmd.MarkFlagRequired("key")
	return cmd
}

func newBundleSignatureVerifyCmd() *cobra.Command {
	var public string
	cmd := &cobra.Command{
		Use:   "bundle-signature-verify <bundle.tar.gz>",
		Short: "Verify complete bundle integrity and detached signature",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			snapshot, cleanup, err := patch.CaptureBundleSnapshotInContext(cmd.Context(), "", args[0])
			if err != nil {
				return err
			}
			defer cleanup()
			digest, err := patch.HashBundleSnapshot(cmd.Context(), snapshot)
			if err != nil {
				return err
			}
			signature, err := patch.ReadSignature(args[0] + ".sig")
			if err != nil {
				return err
			}
			if err := patch.VerifyBundleSignature(digest, public, signature); err != nil {
				return err
			}
			_, verifiedDigest, err := patch.ReadPrivateBundleSnapshotIdentityContext(cmd.Context(), snapshot)
			if err != nil {
				return err
			}
			if verifiedDigest != digest {
				return errors.New("authenticated bundle identity changed")
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "Bundle signature verified")
			return err
		},
	}
	cmd.Flags().StringVar(&public, "public-key", "", "Trusted Ed25519 public key in hex")
	_ = cmd.MarkFlagRequired("public-key")
	return cmd
}

func newBundleSealCmd() *cobra.Command {
	var key string
	cmd := &cobra.Command{
		Use:   "bundle-seal <bundle.tar.gz> <upload.utbx>",
		Short: "Create a single signed V2 file for platform upload",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			seed, err := patch.ReadSigningSeed(key)
			if err != nil {
				return err
			}
			defer clear(seed)
			return patch.SealBundleContext(cmd.Context(), args[0], args[1], seed)
		},
	}
	cmd.Flags().StringVar(&key, "key", "", "Private signing seed file (release builder only)")
	_ = cmd.MarkFlagRequired("key")
	return cmd
}
