package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/sparsh/alkali/internal/api"
	"github.com/sparsh/alkali/internal/core"
)

func newServeCmd() *cobra.Command {
	var addr string
	var noAuth bool
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the local HTTP/JSON API",
		Long: "Serves search, preview, status and indexing jobs on loopback.\n" +
			"A random token is written under the runtime directory and required\n" +
			"on every endpoint except /v1/health.",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if err := cfg.EnsureDirs(); err != nil {
				return err
			}
			token := ""
			if !noAuth {
				token, err = api.LoadOrCreateToken(cfg)
				if err != nil {
					return err
				}
			}
			server := api.New(core.New(cfg), api.Options{Token: token, Version: version})
			defer server.Close()

			httpServer := &http.Server{
				Addr:              addr,
				Handler:           server.Handler(),
				ReadHeaderTimeout: 5 * time.Second,
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Alkali API listening on http://%s\n", addr)
			if token != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "Token file: %s\n", api.TokenPath(cfg))
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), "Authentication disabled (--no-auth)")
			}

			errCh := make(chan error, 1)
			go func() { errCh <- httpServer.ListenAndServe() }()
			select {
			case <-cmd.Context().Done():
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				return httpServer.Shutdown(ctx)
			case err := <-errCh:
				if errors.Is(err, http.ErrServerClosed) {
					return nil
				}
				return err
			}
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:18081", "listen address (loopback by default)")
	cmd.Flags().BoolVar(&noAuth, "no-auth", false, "disable the bearer token")
	return cmd
}
