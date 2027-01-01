// Command aida-mcp serves the AIDA working time records of one user over MCP.
package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jannes-dailidow/aida-mcp/internal/aida"
	"github.com/jannes-dailidow/aida-mcp/internal/server"
)

const (
	defaultAddr     = "127.0.0.1:8080"
	shutdownTimeout = 10 * time.Second
)

var version = "dev"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, log, os.Getenv); err != nil {
		log.Error("aida-mcp stopped", "error", err)
		os.Exit(1)
	}
}

// run serves until ctx is done, then logs out of AIDA.
func run(ctx context.Context, log *slog.Logger, getenv func(string) string) error {
	for _, name := range []string{"AIDA_URL", "AIDA_USER", "AIDA_PASSWORD"} {
		if getenv(name) == "" {
			return errors.New(name + " is not set")
		}
	}
	client, err := aida.New(
		aida.Config{getenv("AIDA_URL"), getenv("AIDA_USER"), getenv("AIDA_PASSWORD")},
		&http.Client{},
		log,
	)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cmp.Or(getenv("LISTEN_ADDR"), defaultAddr),
		Handler:           server.NewHandler(client, version, log),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Info("listening", "addr", srv.Addr, "version", version)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	return errors.Join(srv.Shutdown(stopCtx), client.Close(stopCtx))
}
