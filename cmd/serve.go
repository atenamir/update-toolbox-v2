package cmd

import (
	"context"
	"errors"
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
		Use:     "serve",
		Aliases: []string{"server"},
		Short:   "Run the authenticated local HTTP API",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("listen") {
				if value, ok := os.LookupEnv("TOOLBOX_API_LISTEN"); ok {
					listen = value
				}
			}
			token := os.Getenv("TOOLBOX_API_TOKEN")
			if len(token) < 24 {
				return fmt.Errorf("TOOLBOX_API_TOKEN must contain at least 24 characters")
			}
			host, port, err := net.SplitHostPort(listen)
			if err != nil {
				return fmt.Errorf("invalid --listen: %w", err)
			}
			if host != "127.0.0.1" && host != "::1" && host != "localhost" {
				return fmt.Errorf("API must bind to loopback; configure a TLS reverse proxy for remote access")
			}
			if strings.TrimSpace(port) == "" {
				return fmt.Errorf("API port is required")
			}
			listener, err := net.Listen("tcp", listen)
			if err != nil {
				return err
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
			hostCtx, stopHost := context.WithCancel(cmd.Context())
			defer stopHost()
			handler, err := api.NewHandlerWithContext(hostCtx, application.Service{}, token, os.Getenv("TOOLBOX_API_MUTATION_TOKEN"), configured)
			if err != nil {
				_ = listener.Close()
				return err
			}
			server := &http.Server{
				Handler:           handler,
				BaseContext:       func(net.Listener) context.Context { return hostCtx },
				ReadHeaderTimeout: 5 * time.Second,
				ReadTimeout:       15 * time.Second,
				WriteTimeout:      45 * time.Second,
				IdleTimeout:       60 * time.Second,
			}
			done := make(chan error, 1)
			go func() { done <- server.Serve(listener) }()
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "API listening on %s\n", listener.Addr())
			select {
			case err := <-done:
				stopHost()
				if err == http.ErrServerClosed {
					err = nil
				}
				return errors.Join(err, shutdownBackground(handler, loaded.StagingExecution))
			case <-cmd.Context().Done():
				shutdownTimeout := 10 * time.Second
				if loaded.StagingExecution {
					shutdownTimeout = 35 * time.Minute
				}
				shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
				defer cancel()
				stopHost()
				shutdownErr := server.Shutdown(shutdownCtx)
				if managed, ok := handler.(interface{ WaitBackground(context.Context) error }); ok {
					return errors.Join(shutdownErr, managed.WaitBackground(shutdownCtx))
				}
				return shutdownErr
			}
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "127.0.0.1:9990", "Loopback HTTP listen address; override with TOOLBOX_API_LISTEN")
	cmd.Flags().StringVar(&configPath, "config", "", "Trusted JSON workflow configuration")
	return cmd
}

func shutdownBackground(handler http.Handler, staging bool) error {
	timeout := 10 * time.Second
	if staging {
		timeout = 35 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if managed, ok := handler.(interface{ WaitBackground(context.Context) error }); ok {
		return managed.WaitBackground(ctx)
	}
	return nil
}
