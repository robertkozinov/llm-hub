package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/robertkozinov/llm-hub/core/internal/config"
	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/openai"
	"github.com/robertkozinov/llm-hub/core/internal/router"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
	"github.com/robertkozinov/llm-hub/core/internal/server"
)

// A var so tests can lower it.
var shutdownTimeout = defaults.ShutdownTimeout

func newServeCmd() *cobra.Command {
	defaultPath, _ := config.DefaultPath()
	var (
		configPath string
		port       int
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the gateway on 127.0.0.1",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if configPath == "" {
				return errors.New("cannot find the default config.json location, pass it with --config <path>")
			}
			return runServe(cmd.Context(), configPath, port, cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringVar(&configPath, "config", defaultPath, "path to config.json")
	cmd.Flags().IntVar(&port, "port", 4000, "port on 127.0.0.1")
	return cmd
}

// runServe returns after ctx is done and the server has stopped.
func runServe(ctx context.Context, configPath string, port int, out io.Writer) error {
	cfg, warnings, err := config.Load(configPath)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		fmt.Fprintln(out, "Warning:", w)
	}

	handler := server.New(server.Deps{
		GatewayToken: cfg.GatewayToken,
		Router:       router.New(configEntries(cfg.Providers)),
		Adapter:      openai.New(provider.NewHTTPClient()),
		Logger:       slog.New(slog.NewTextHandler(out, nil)),
	})

	ln, err := listen(port)
	if err != nil {
		return err
	}
	// No WriteTimeout: it would cut streams that run for minutes.
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	fmt.Fprintf(out, "LLM Hub is listening on http://%s/v1\n", ln.Addr())

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	fmt.Fprintf(out, "Stopping: waiting up to %s for unfinished requests, press Ctrl+C again to quit now\n", shutdownTimeout)

	// ctx is already done, so Shutdown gets its own deadline.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		// Closing the connections cancels the request contexts and with them the provider requests.
		fmt.Fprintln(out, "Time is up, cutting the remaining requests")
		srv.Close()
	}
	return nil
}

// configEntries keeps the behavior of config.json, which has no provider kind:
// a provider without api_key is called without a key, as before.
func configEntries(providers []config.Provider) []router.Entry {
	entries := make([]router.Entry, 0, len(providers))
	for _, p := range providers {
		spec, _ := provider.BuiltinSpec(p.Code)
		e := router.Entry{
			Conn: provider.Conn{
				Code:             p.Code,
				BaseURL:          p.BaseURL,
				APIKey:           p.APIKey,
				FirstByteTimeout: spec.FirstByteTimeout,
				IdleTimeout:      spec.IdleTimeout,
			},
			Kind: provider.KindCloud,
		}
		if p.APIKey == "" {
			e.Kind = provider.KindLocal
			e.KeyErr = secrets.ErrNotFound
		}
		entries = append(entries, e)
	}
	return entries
}

func listen(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil, fmt.Errorf("port %d is in use: llmhub serve may be running already, or another program took the port.\n"+
			"See who holds it: lsof -i :%d. Use another port: llmhub serve --port %d", port, port, port+1)
	}
	return ln, err
}
