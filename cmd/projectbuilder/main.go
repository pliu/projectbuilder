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
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/agy"
	"github.com/pliu/projectbuilder/internal/agent/claude"
	"github.com/pliu/projectbuilder/internal/agent/codex"
	"github.com/pliu/projectbuilder/internal/agent/routing"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/config"
	"github.com/pliu/projectbuilder/internal/control"
	"github.com/pliu/projectbuilder/internal/datadir"
	"github.com/pliu/projectbuilder/internal/engine"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/server"
	"github.com/pliu/projectbuilder/internal/store/sqlite"
	"github.com/pliu/projectbuilder/internal/subprocess"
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

func newRegistry(cfg config.Config, defaults project.Agents) (*agent.Registry, error) {
	enabled := []agent.Agent{claude.New(cfg.ClaudeModel), codex.New(cfg.CodexModel), agy.New(cfg.AgyModel)}
	names := []string{defaults.Planner, defaults.Implementer, defaults.Reviewer}
	if cfg.EnableSimulatedAgent {
		enabled = append(enabled, simulated.New(cfg.SimulatedDelay))
	} else if slices.Contains(names, simulated.Name) {
		return nil, errors.New("a default role uses the simulated agent. Set ENABLE_SIMULATED_AGENT=true or choose an installed agent")
	}
	return agent.NewRegistry(names, enabled...)
}

func run(ctx context.Context) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	defaults := project.Agents{Planner: cfg.DefaultPlanner, Implementer: cfg.DefaultImplementer, Reviewer: cfg.DefaultReviewer}
	agents, err := newRegistry(cfg, defaults)
	if err != nil {
		return err
	}
	lock, err := datadir.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	disk := workspace.NewDisk(cfg.DataDir)
	subprocess.StopLeftovers(disk.Checkouts(routing.RealBuildReviewers()))

	db, err := sqlite.Open(ctx, filepath.Join(cfg.DataDir, "projectbuilder.db"))
	if err != nil {
		return err
	}
	defer db.Close()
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
	logger := slog.Default()
	eng := engine.New(engine.Deps{
		Store: db, Workspace: disk, Agents: agents, Hosting: github, Log: logger,
		GitHubToken: cfg.GitHubToken, AgentTimeout: cfg.AgentTimeout, MaxConcurrency: cfg.MaxConcurrency, LimitCooldown: cfg.LimitCooldown,
	})
	service := control.New(control.Deps{
		Store: db, Workspace: disk, Agents: agents, Hosting: github,
		GitHubToken: cfg.GitHubToken, AllowTestDelivery: cfg.AllowSimulatedDelivery,
		Defaults: defaults,
		Wake:     eng.Wake, Interrupt: eng.Interrupt, Busy: eng.Busy, LiftHold: eng.LiftHold,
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
