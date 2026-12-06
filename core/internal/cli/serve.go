package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/robertkozinov/llm-hub/core/internal/catalog"
	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/integrations"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/anthropic"
	"github.com/robertkozinov/llm-hub/core/internal/provider/gemini"
	"github.com/robertkozinov/llm-hub/core/internal/provider/openai"
	"github.com/robertkozinov/llm-hub/core/internal/runfile"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
	"github.com/robertkozinov/llm-hub/core/internal/server"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

const dbName = "llmhub.db"

type serveOptions struct {
	DataDir string
	// OwnDataDir is true for the default directory: it holds only our data, so serve
	// makes it 0700. A directory from --data-dir may be the user's own folder.
	OwnDataDir bool
	Port       int
	Secrets    secrets.Store // nil: the keychain
	// UpdateCatalog fetches a fresh model catalog for models sync; nil: from models.dev.
	UpdateCatalog func(context.Context) (*catalog.Catalog, error)
	// Zero: the setting serve.shutdown_timeout, else the default.
	ShutdownTimeout time.Duration
}

func newServeCmd(dataDir *dataDirFlag) *cobra.Command {
	var port int
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the gateway on 127.0.0.1",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, own, err := dataDir.resolve()
			if err != nil {
				return err
			}
			return runServe(cmd.Context(), serveOptions{DataDir: dir, OwnDataDir: own, Port: port}, cmd.ErrOrStderr())
		},
	}
	cmd.Flags().IntVar(&port, "port", 4000, "port on 127.0.0.1")
	return cmd
}

// runServe returns after ctx is done and the server has stopped.
func runServe(ctx context.Context, opts serveOptions, out io.Writer) error {
	if opts.OwnDataDir {
		if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
			return fmt.Errorf("create data directory: %w", err)
		}
		if err := os.Chmod(opts.DataDir, 0o700); err != nil {
			return fmt.Errorf("data directory: %w", err)
		}
	}
	if port, ok := runningPort(ctx, opts.DataDir); ok {
		return fmt.Errorf("llmhub serve is already running on port %d", port)
	}

	db, err := store.Open(ctx, filepath.Join(opts.DataDir, dbName))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.SyncBuiltin(ctx, provider.Builtin); err != nil {
		return err
	}
	if err := db.ResetMCPServerStatuses(ctx); err != nil {
		return err
	}
	shutdownTimeout := opts.ShutdownTimeout
	if shutdownTimeout == 0 {
		shutdownTimeout = durationSetting(ctx, db, store.SettingShutdownTimeout, defaults.ShutdownTimeout, out)
	}

	keys := opts.Secrets
	if keys == nil {
		keys = secrets.Keychain{Service: secrets.KeychainService}
	}
	updateCatalog := opts.UpdateCatalog
	if updateCatalog == nil {
		updateCatalog = func(ctx context.Context) (*catalog.Catalog, error) {
			if err := (catalog.Updater{}).Update(ctx, opts.DataDir); err != nil {
				return nil, err
			}
			return catalog.Load(opts.DataDir)
		}
	}
	logger := slog.New(slog.NewTextHandler(out, nil))
	token := server.NewPassword()
	ic := &integrations.Client{Token: token}
	srv, err := server.New(ctx, server.Deps{
		DB:            db,
		Secrets:       keys,
		Adapter:       adapters(provider.NewHTTPClient()),
		ServiceToken:  token,
		DataDir:       opts.DataDir,
		Logger:        logger,
		UpdateCatalog: updateCatalog,
		Integrations:  ic,
		Tools:         &integrations.Tools{DB: db, Secrets: keys, Client: ic},
	})
	if err != nil {
		return err
	}
	// Runs after the HTTP server has stopped (defers run last first) and before db.Close:
	// the request log queue is written out.
	defer srv.Close()
	// Local models change with ollama pull; refreshing them must not delay the start,
	// and must end before the database is closed.
	syncCtx, stopSync := context.WithCancel(ctx)
	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		srv.SyncLocal(syncCtx)
	}()
	defer func() {
		stopSync()
		<-syncDone
	}()
	printHints(ctx, db, opts.DataDir, out)

	ln, err := listen(opts.Port)
	if err != nil {
		return err
	}
	// No WriteTimeout: it would cut streams that run for minutes.
	httpSrv := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	serveErr := make(chan error, 1)
	go func() { serveErr <- httpSrv.Serve(ln) }()
	// Written only once the port is ours, so that whoever reads it can connect.
	if err := runfile.Write(opts.DataDir, runfile.Info{PID: os.Getpid(), Port: opts.Port, Token: token}); err != nil {
		httpSrv.Close()
		return err
	}
	defer runfile.Remove(opts.DataDir)
	fmt.Fprintf(out, "LLM Hub is listening on http://%s/v1\n", ln.Addr())
	// After the port is ours: the service writes to /internal as soon as it starts.
	// Stopped after the HTTP server, before the database is closed (defers run last first).
	defer startIntegrations(ctx, db, ln.Addr().String(), token, logger, out)()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	if n := srv.Running(); n > 0 {
		fmt.Fprintf(out, "Stopping: waiting up to %s for %d unfinished requests, press Ctrl+C again to quit now\n", shutdownTimeout, n)
	} else {
		fmt.Fprintln(out, "Stopping")
	}

	// ctx is already done, so Shutdown gets its own deadline.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		// Streams get a "gateway is shutting down" error event and every request its log
		// entry; a request that still hangs is cut when the connections close.
		fmt.Fprintln(out, "Time is up, stopping the remaining requests")
		srv.StopRequests(defaults.StopRequestsWait)
		httpSrv.Close()
	}
	return nil
}

// startIntegrations runs the integrations service if the user has set its command
// (decision 2) and returns the function that stops it.
func startIntegrations(ctx context.Context, db *store.DB, addr, token string, logger *slog.Logger, out io.Writer) (stop func()) {
	command, ok, err := db.Setting(ctx, store.SettingIntegrationsCommand)
	if err != nil {
		fmt.Fprintf(out, "Warning: read %s: %v\n", store.SettingIntegrationsCommand, err)
	}
	if !ok || command == "" {
		return func() {}
	}
	// Its own context: ctx ends with Ctrl+C, but the service should outlive the
	// requests that are still being finished.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &integrations.Supervisor{
		Command: command,
		Env:     []string{"LLMHUB_URL=http://" + addr, "LLMHUB_TOKEN=" + token},
		Logger:  logger,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(runCtx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// adapters speak each provider's API (ADR 3); they share one HTTP client and its connections.
func adapters(client *http.Client) provider.Mux {
	return provider.Mux{
		provider.APIOpenAI:    openai.New(client),
		provider.APIAnthropic: anthropic.New(client),
		provider.APIGemini:    gemini.New(client),
	}
}

// runningPort reports a serve that answers on the port from serve.json. A file left
// by a killed serve points at a port nobody answers on, and is simply replaced.
func runningPort(ctx context.Context, dataDir string) (int, bool) {
	info, err := runfile.Read(dataDir)
	if err != nil {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	c := &apiClient{base: fmt.Sprintf("http://127.0.0.1:%d", info.Port), token: info.Token}
	if err := c.do(ctx, http.MethodGet, "/api/status", nil, nil); err != nil {
		return 0, false
	}
	return info.Port, true
}

func durationSetting(ctx context.Context, db *store.DB, key string, def time.Duration, out io.Writer) time.Duration {
	d, ok, err := db.DurationSetting(ctx, key)
	if err != nil {
		fmt.Fprintf(out, "Warning: %v; using %s\n", err, def)
	}
	if !ok {
		return def
	}
	return d
}

func printHints(ctx context.Context, db *store.DB, dataDir string, out io.Writer) {
	if _, err := os.Stat(filepath.Join(dataDir, "config.json")); err == nil {
		fmt.Fprintln(out, "Warning: config.json is no longer used: add keys with llmhub keys add <provider>, then delete the file")
	}
	if tokens, err := db.Tokens(ctx); err == nil && len(tokens) == 0 {
		fmt.Fprintln(out, "No gateway passwords yet: create one for your programs with llmhub tokens add <name>")
	}
}

func listen(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil, fmt.Errorf("port %d is in use: llmhub serve may be running already, or another program took the port.\n"+
			"See who holds it: lsof -i :%d. Use another port: llmhub serve --port %d", port, port, port+1)
	}
	return ln, err
}
