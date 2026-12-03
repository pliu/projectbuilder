// Command projectbuilder orchestrates coding agents that build whole projects.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/claude"
	"github.com/pliu/projectbuilder/internal/agent/cli"
	"github.com/pliu/projectbuilder/internal/agent/codex"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/config"
	"github.com/pliu/projectbuilder/internal/control"
	"github.com/pliu/projectbuilder/internal/datadir"
	"github.com/pliu/projectbuilder/internal/engine"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/server"
	"github.com/pliu/projectbuilder/internal/store/sqlite"
	"github.com/pliu/projectbuilder/internal/workspace"
	"github.com/pliu/projectbuilder/web"
)

const shutdownTimeout = 10 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal, restore the default so that a second one ends
	// the process at once.
	context.AfterFunc(ctx, stop)
	if err := run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "projectbuilder: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	lock, err := datadir.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	cli.StopLeftovers(filepath.Join(cfg.DataDir, "projects"))

	db, err := sqlite.Open(ctx, filepath.Join(cfg.DataDir, "projectbuilder.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	defaults := project.Agents{Planner: cfg.DefaultPlanner, Implementer: cfg.DefaultImplementer, Reviewer: cfg.DefaultReviewer}
	agents, err := agent.NewRegistry(
		[]string{defaults.Planner, defaults.Implementer, defaults.Reviewer},
		claude.New(cfg.ClaudeModel), codex.New(cfg.CodexModel), simulated.New(cfg.SimulatedDelay),
	)
	if err != nil {
		return err
	}
	github, err := hosting.NewGitHub(cfg.GitHubToken)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port)))
	if err != nil {
		return err
	}
	defer ln.Close()

	agents.Refresh(ctx)
	go agents.KeepFresh(ctx)
	disk, logger := workspace.NewDisk(cfg.DataDir), slog.Default()
	eng := engine.New(engine.Deps{
		Store: db, Workspace: disk, Agents: agents, Hosting: github, Log: logger,
		GitHubToken: cfg.GitHubToken, AgentTimeout: cfg.AgentTimeout, MaxConcurrency: cfg.MaxConcurrency, LimitCooldown: cfg.LimitCooldown,
	})
	service := control.New(control.Deps{
		Store: db, Workspace: disk, Agents: agents, Hosting: github,
		GitHubToken: cfg.GitHubToken, DeliverSimulated: cfg.AllowSimulatedDelivery,
		Defaults: defaults,
		Wake:     eng.Wake, Interrupt: eng.Interrupt,
	})
	serving, stopServing := context.WithCancel(ctx)
	defer stopServing()
	srv := &http.Server{
		Handler:           server.New(server.Deps{Control: service, UI: web.Files(), Log: logger, Port: cfg.Port, Done: serving.Done()}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := eng.Start(ctx); err != nil {
		return err
	}
	// scripts/dev.mjs waits for this line.
	log.Printf("listening on http://%s, data in %s", ln.Addr(), cfg.DataDir)

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err = <-served:
	case <-ctx.Done():
		log.Print("shutting down")
	}

	stopServing() // ends the event streams, which Shutdown would wait for
	// Both at once, so that a slow request leaves the engine its time.
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- eng.Stop(sctx) }()
	return errors.Join(err, srv.Shutdown(sctx), <-stopped)
}
