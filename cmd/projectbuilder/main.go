// Command projectbuilder orchestrates coding agents that build whole projects.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/pliu/projectbuilder/internal/config"
	"github.com/pliu/projectbuilder/internal/datadir"
	"github.com/pliu/projectbuilder/internal/server"
	"github.com/pliu/projectbuilder/web"
)

const shutdownTimeout = 10 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal, restore the default so that a second one ends
	// the process at once.
	context.AfterFunc(ctx, stop)
	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintf(os.Stderr, "projectbuilder: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	lock, err := datadir.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()

	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port)))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: server.New(web.Files()), ReadHeaderTimeout: 10 * time.Second}
	// scripts/dev.mjs waits for this line.
	log.Printf("listening on http://%s, data in %s", ln.Addr(), cfg.DataDir)

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}

	log.Print("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shut down: %w", err)
	}
	return nil
}
