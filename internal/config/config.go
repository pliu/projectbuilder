// Package config reads the server's settings from environment variables.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds every setting, checked and with defaults applied.
type Config struct {
	Port                 int
	DataDir              string // absolute
	GitHubToken          string // empty if not configured
	DefaultPlanner       string
	DefaultImplementer   string
	DefaultReviewer      string
	ClaudeModel          string
	CodexModel           string
	AgyModel             string
	AgentTimeout         time.Duration
	CheckTimeout         time.Duration
	MaxConcurrency       int
	LimitCooldown        time.Duration
	EnableSimulatedAgent bool
	SimulatedDelay       time.Duration
	// AllowSimulatedDelivery pushes simulated work for real. It exists only
	// for testing against a throwaway repo.
	AllowSimulatedDelivery bool
}

// Load reads the configuration through getenv, normally os.Getenv. An empty
// variable counts as unset. All problems are reported in one error.
func Load(getenv func(string) string) (Config, error) {
	r := reader{getenv: getenv}
	c := Config{
		Port:                   r.port("PORT", "8090"),
		DataDir:                r.dir("DATA_DIR", "~/projectbuilder"),
		GitHubToken:            r.text("GITHUB_TOKEN", ""),
		DefaultPlanner:         r.text("DEFAULT_PLANNER", "claude"),
		DefaultImplementer:     r.text("DEFAULT_IMPLEMENTER", "claude"),
		DefaultReviewer:        r.text("DEFAULT_REVIEWER", "codex"),
		ClaudeModel:            r.text("CLAUDE_MODEL", "claude-opus-5-6"),
		CodexModel:             r.text("CODEX_MODEL", "gpt-6.3-astra"),
		AgyModel:               r.text("AGY_MODEL", "gemini-4-neon-xhigh"),
		AgentTimeout:           r.duration("AGENT_TIMEOUT", "60m", false),
		CheckTimeout:           r.duration("CHECK_TIMEOUT", "30m", false),
		MaxConcurrency:         r.positive("MAX_CONCURRENCY", "2"),
		LimitCooldown:          r.duration("LIMIT_COOLDOWN", "1h", false),
		EnableSimulatedAgent:   r.boolean("ENABLE_SIMULATED_AGENT", "false"),
		SimulatedDelay:         r.duration("SIMULATED_DELAY", "2s", true),
		AllowSimulatedDelivery: r.boolean("ALLOW_SIMULATED_DELIVERY", "false"),
	}
	if len(r.errs) > 0 {
		return Config{}, errors.Join(r.errs...)
	}
	return c, nil
}

type reader struct {
	getenv func(string) string
	errs   []error
}

func (r *reader) fail(name, format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf(name+": "+format, args...))
}

func (r *reader) text(name, def string) string {
	return cmp.Or(strings.TrimSpace(r.getenv(name)), def)
}

// port accepts plain digits only, without surrounding spaces.
func (r *reader) port(name, def string) int {
	v := cmp.Or(r.getenv(name), def)
	n, err := strconv.ParseUint(v, 10, 16)
	if err != nil || n == 0 {
		r.fail(name, "must be a port number from 1 to 65535, got %q", v)
	}
	return int(n)
}

func (r *reader) positive(name, def string) int {
	v := r.text(name, def)
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		r.fail(name, "must be a whole number of at least 1, got %q", v)
	}
	return n
}

func (r *reader) duration(name, def string, allowZero bool) time.Duration {
	v := r.text(name, def)
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 || (d == 0 && !allowZero) {
		r.fail(name, "must be a positive duration such as 90s or 30m, got %q", v)
	}
	return d
}

func (r *reader) boolean(name, def string) bool {
	v := r.text(name, def)
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.fail(name, "must be true or false, got %q", v)
	}
	return b
}

// dir returns an absolute path, expanding a leading ~ to the home directory.
// Spaces are kept, since they can be part of a path.
func (r *reader) dir(name, def string) string {
	v := cmp.Or(r.getenv(name), def)
	if rest, ok := strings.CutPrefix(v, "~"); ok {
		if rest != "" && !strings.HasPrefix(rest, "/") {
			r.fail(name, "only ~ and ~/... are supported, got %q", v)
			return ""
		}
		home, err := os.UserHomeDir()
		if err != nil {
			r.fail(name, "cannot expand ~: %v", err)
			return ""
		}
		v = filepath.Join(home, rest)
	}
	abs, err := filepath.Abs(v)
	if err != nil {
		r.fail(name, "%v", err)
	}
	return abs
}
