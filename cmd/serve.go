package cmd

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/api"
	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

func newServeCmd() *cobra.Command {
	var listen, configPath string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the authenticated, read-only local HTTP API",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			token := os.Getenv("TOOLBOX_API_TOKEN")
			if len(token) < 24 {
				return fmt.Errorf("TOOLBOX_API_TOKEN must contain at least 24 characters")
			}
			host, port, err := net.SplitHostPort(listen)
			if err != nil {
				return fmt.Errorf("invalid --listen: %w", err)
			}
			if host != "127.0.0.1" && host != "::1" && host != "localhost" {
				return fmt.Errorf("API is read-only and currently must bind to loopback; configure a TLS reverse proxy for remote access")
			}
			if strings.TrimSpace(port) == "" {
				return fmt.Errorf("API port is required")
			}
			listener, err := net.Listen("tcp", listen)
			if err != nil {
				return err
			}
			if configPath == "" && os.Getenv("TOOLBOX_CONFIG") == "" {
				_ = listener.Close()
				return fmt.Errorf("API requires --config or TOOLBOX_CONFIG with approved bundle_root and version_files")
			}
			loaded, loadErr := runtimeconfig.Load(configPath)
			if loadErr != nil {
				_ = listener.Close()
				return loadErr
			}
			if loaded.BundleRoot == "" || len(loaded.VersionFiles) == 0 {
				_ = listener.Close()
				return fmt.Errorf("API configuration must approve bundle_root and version_files")
			}
			configured := &loaded
			handler, err := api.NewHandlerWithConfig(application.Service{}, token, configured)
			if err != nil {
				_ = listener.Close()
				return err
			}
			server := &http.Server{
				Handler:           handler,
				ReadHeaderTimeout: 5 * time.Second,
				ReadTimeout:       15 * time.Second,
				WriteTimeout:      45 * time.Second,
				IdleTimeout:       60 * time.Second,
			}
			done := make(chan error, 1)
			go func() { done <- server.Serve(listener) }()
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Read-only API listening on %s\n", listener.Addr())
			select {
			case err := <-done:
				if err == http.ErrServerClosed {
					return nil
				}
				return err
			case <-cmd.Context().Done():
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if err := server.Shutdown(shutdownCtx); err != nil {
					return err
				}
				return nil
			}
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "127.0.0.1:8089", "Loopback HTTP listen address")
	cmd.Flags().StringVar(&configPath, "config", "", "Trusted JSON workflow config for read-only planner")
	return cmd
}
