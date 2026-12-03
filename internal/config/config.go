// Package config reads the server's settings from environment variables.
package config

import (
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
	Port               int
	DataDir            string // absolute
	GitHubToken        string // empty if not configured
	DefaultPlanner     string
	DefaultImplementer string
	DefaultReviewer    string
	AgentTimeout       time.Duration
	MaxConcurrency     int
	LimitCooldown      time.Duration
	SimulatedDelay     time.Duration
	// AllowSimulatedDelivery pushes simulated work for real. It exists only
	// for testing against a throwaway repo.
	AllowSimulatedDelivery bool
}

// Load reads the configuration through getenv, normally os.Getenv. An empty
// variable counts as unset. All problems are reported in one error.
func Load(getenv func(string) string) (Config, error) {
	r := reader{getenv: getenv}
	c := Config{
		Port:                   r.port("PORT", 8090),
		DataDir:                r.dir("DATA_DIR", "~/projectbuilder"),
		GitHubToken:            strings.TrimSpace(getenv("GITHUB_TOKEN")),
		DefaultPlanner:         r.text("DEFAULT_PLANNER", "simulated"),
		DefaultImplementer:     r.text("DEFAULT_IMPLEMENTER", "simulated"),
		DefaultReviewer:        r.text("DEFAULT_REVIEWER", "simulated"),
		AgentTimeout:           r.duration("AGENT_TIMEOUT", 30*time.Minute, false),
		MaxConcurrency:         r.positive("MAX_CONCURRENCY", 2),
		LimitCooldown:          r.duration("LIMIT_COOLDOWN", time.Hour, false),
		SimulatedDelay:         r.duration("SIMULATED_DELAY", 2*time.Second, true),
		AllowSimulatedDelivery: r.boolean("ALLOW_SIMULATED_DELIVERY", false),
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
	r.errs = append(r.errs, fmt.Errorf("%s: %s", name, fmt.Sprintf(format, args...)))
}

func (r *reader) text(name, def string) string {
	if v := strings.TrimSpace(r.getenv(name)); v != "" {
		return v
	}
	return def
}

// port accepts plain digits only, without surrounding spaces, because the Vite
// config uses the same variable as text.
func (r *reader) port(name string, def int) int {
	v := r.getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.ParseUint(v, 10, 16)
	if err != nil || n == 0 {
		r.fail(name, "must be a port number from 1 to 65535, got %q", v)
	}
	return int(n)
}

func (r *reader) positive(name string, def int) int {
	v := r.text(name, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		r.fail(name, "must be a whole number of at least 1, got %q", v)
	}
	return n
}

func (r *reader) duration(name string, def time.Duration, allowZero bool) time.Duration {
	v := r.text(name, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 || (d == 0 && !allowZero) {
		r.fail(name, "must be a positive duration such as 90s or 30m, got %q", v)
	}
	return d
}

func (r *reader) boolean(name string, def bool) bool {
	v := r.text(name, "")
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.fail(name, "must be true or false, got %q", v)
	}
	return b
}

// dir returns an absolute path, expanding a leading ~ to the home directory.
// Spaces are kept, since they can be part of a path.
func (r *reader) dir(name, def string) string {
	v := r.getenv(name)
	if v == "" {
		v = def
	}
	if strings.HasPrefix(v, "~") {
		if v != "~" && !strings.HasPrefix(v, "~/") {
			r.fail(name, "only ~ and ~/... are supported, got %q", v)
			return ""
		}
		home, err := os.UserHomeDir()
		if err != nil {
			r.fail(name, "cannot expand ~: %v", err)
			return ""
		}
		v = filepath.Join(home, strings.TrimPrefix(v, "~"))
	}
	abs, err := filepath.Abs(v)
	if err != nil {
		r.fail(name, "%v", err)
	}
	return abs
}
