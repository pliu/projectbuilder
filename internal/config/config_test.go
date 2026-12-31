package config

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	got, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Port: 8090, DataDir: "/home/me/projectbuilder",
		DefaultPlanner: "claude", DefaultImplementer: "claude", DefaultReviewer: "codex",
		ClaudeModel: "claude-opus-5-6", CodexModel: "gpt-6.3-astra", AgyModel: "gemini-4-neon-xhigh",
		AgentTimeout: time.Hour, CheckTimeout: 30 * time.Minute, MaxConcurrency: 2, LimitCooldown: time.Hour,
		SimulatedDelay: 2 * time.Second,
	}
	if got != want {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestAllValuesSet(t *testing.T) {
	got, err := Load(env(map[string]string{
		"PORT": "9000", "DATA_DIR": "/srv/pb", "GITHUB_TOKEN": " tok\n",
		"DEFAULT_PLANNER": "claude", "DEFAULT_IMPLEMENTER": "agy", "DEFAULT_REVIEWER": "codex",
		"CLAUDE_MODEL": "sonnet", "CODEX_MODEL": "gpt-6.2-astra", "AGY_MODEL": "gemini-4-carbon-high",
		"AGENT_TIMEOUT": "45m", "CHECK_TIMEOUT": "90m", "MAX_CONCURRENCY": "5", "LIMIT_COOLDOWN": "10m",
		"ENABLE_SIMULATED_AGENT": "true", "SIMULATED_DELAY": "0s", "ALLOW_SIMULATED_DELIVERY": "true",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Port: 9000, DataDir: "/srv/pb", GitHubToken: "tok",
		DefaultPlanner: "claude", DefaultImplementer: "agy", DefaultReviewer: "codex",
		ClaudeModel: "sonnet", CodexModel: "gpt-6.2-astra", AgyModel: "gemini-4-carbon-high",
		AgentTimeout: 45 * time.Minute, CheckTimeout: 90 * time.Minute, MaxConcurrency: 5, LimitCooldown: 10 * time.Minute,
		EnableSimulatedAgent: true, AllowSimulatedDelivery: true,
	}
	if got != want {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestInvalidValues(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"PORT", "web"}, {"PORT", "0"}, {"PORT", "65536"}, {"PORT", "+9000"}, {"PORT", " 9000"}, {"PORT", "\u00859000\u0085"},
		{"DATA_DIR", "~someone/data"},
		{"AGENT_TIMEOUT", "30"}, {"AGENT_TIMEOUT", "0s"}, {"AGENT_TIMEOUT", "-1m"},
		{"CHECK_TIMEOUT", "30"}, {"CHECK_TIMEOUT", "0s"},
		{"MAX_CONCURRENCY", "0"}, {"MAX_CONCURRENCY", "many"},
		{"LIMIT_COOLDOWN", "soon"}, {"LIMIT_COOLDOWN", "0s"},
		{"ENABLE_SIMULATED_AGENT", "maybe"}, {"SIMULATED_DELAY", "-1s"}, {"SIMULATED_DELAY", "x"},
		{"ALLOW_SIMULATED_DELIVERY", "maybe"},
	} {
		t.Run(tc.name+"="+tc.value, func(t *testing.T) {
			_, err := Load(env(map[string]string{tc.name: tc.value}))
			if err == nil || !strings.HasPrefix(err.Error(), tc.name+": ") {
				t.Errorf("error should start with the variable name, got %v", err)
			}
		})
	}
}

func TestSmallAndLargeValues(t *testing.T) {
	c, err := Load(env(map[string]string{
		"AGENT_TIMEOUT": "250ms", "LIMIT_COOLDOWN": "500ms", "MAX_CONCURRENCY": "1001",
	}))
	if err != nil || c.AgentTimeout != 250*time.Millisecond || c.LimitCooldown != 500*time.Millisecond || c.MaxConcurrency != 1001 {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestReportsEveryProblem(t *testing.T) {
	_, err := Load(env(map[string]string{"PORT": "x", "MAX_CONCURRENCY": "0", "AGENT_TIMEOUT": "y"}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, name := range []string{"PORT", "MAX_CONCURRENCY", "AGENT_TIMEOUT"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%s missing from: %v", name, err)
		}
	}
}

func TestDataDirExpansion(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"~": "/home/me", "~/a/b": "/home/me/a/b", "rel": filepath.Join(wd, "rel"), "/abs/": "/abs", "/a/work ": "/a/work ",
	} {
		c, err := Load(env(map[string]string{"DATA_DIR": in}))
		if err != nil || c.DataDir != want {
			t.Errorf("%q: got %q, %v; want %q", in, c.DataDir, err, want)
		}
	}
}

// The README lists every variable with its default.
func TestReadme(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([A-Z_]+)` \\| `?([^`|]+?)`? \\|").FindAllStringSubmatch(string(readme), -1) {
		listed[m[1]] = strings.Replace(m[2], "none", "", 1)
	}
	used := map[string]string{}
	defaults, err := Load(func(name string) string {
		used[name] = listed[name]
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(used, listed) {
		t.Errorf("the README lists %v, but these are used: %v", listed, used)
	}
	if got, err := Load(env(listed)); err != nil || got != defaults {
		t.Errorf("with the values in the README: %+v, %v\nwithout: %+v", got, err, defaults)
	}
}
