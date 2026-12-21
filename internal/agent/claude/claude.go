// Package claude runs Claude Code.
package claude

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/cli"
	"github.com/pliu/projectbuilder/internal/agent/pricing"
)

// Name is the agent's name, and that of its program.
const Name = "claude"

// Agent is Claude Code.
type Agent struct{ model string }

// New returns an agent that uses a model, such as "opus" for the latest of its kind.
func New(model string) *Agent { return &Agent{model: model} }

func (*Agent) Name() string { return Name }

// Available implements agent.Agent.
func (*Agent) Available(ctx context.Context) bool {
	if !cli.Installed(Name) {
		return false
	}
	status := struct {
		LoggedIn bool `json:"loggedIn"`
	}{true}
	_ = json.Unmarshal([]byte(cli.Output(ctx, Name, "auth", "status", "--json")), &status)
	return status.LoggedIn
}

// tools leaves out what makes no sense in a turn without a human, such as waiting for
// events, scheduling work and writing to other sessions.
const tools = "Bash,Read,Edit,Write,NotebookEdit,Glob,Grep,WebSearch,WebFetch,Task,Skill"

var environment = []string{
	// With background tasks, Claude Code would not end before they do.
	"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1",
	// So commands need more time than usual. The turn has its own limit.
	"BASH_DEFAULT_TIMEOUT_MS=600000", "BASH_MAX_TIMEOUT_MS=3600000",
	// A reviewer must not see what the implementer has remembered.
	"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
}

// Run implements agent.Agent.
func (a *Agent) Run(ctx context.Context, t agent.Turn) (*agent.Result, error) {
	if t.SessionID != "" {
		result, err := a.run(ctx, t, "--resume", t.SessionID)
		if !errors.Is(err, errNoConversation) {
			return result, err
		}
		t.SessionID, t.ResumeState = "", "" // the prompt works without it
	}
	// With an id of our own, the conversation can be continued however the turn ends.
	t.SessionID = uuid.NewString()
	return a.run(ctx, t, "--session-id", t.SessionID)
}

var errNoConversation = errors.New("the conversation does not exist")

func (a *Agent) run(ctx context.Context, t agent.Turn, conversation ...string) (*agent.Result, error) {
	args := append([]string{
		"-p", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions", "--model", a.model,
		"--tools", tools, "--strict-mcp-config", // no connectors to the user's accounts
	}, conversation...)
	if t.Effort != "" {
		args = append(args, "--effort", t.Effort)
	}
	for _, dir := range append([]string{t.OutputDir}, t.ReadDirs...) {
		args = append(args, "--add-dir", dir)
	}
	s := stream{log: cli.Log{To: t.Log}, tools: map[string]string{}}
	stderr, err := cli.Run(ctx, t, cli.Command{Name: Name, Args: args, Env: environment, Line: s.line})

	result := &agent.Result{SessionID: t.SessionID, ResumeState: t.ResumeState, Message: s.log.Last(), Model: cmp.Or(s.model, a.model), CostSource: agent.CostUnknown}
	if s.end != nil {
		setUsage(result, *s.end)
	}
	if err == nil && s.end == nil {
		err = errors.New("it ended without a result")
	}
	if err == nil && !s.end.IsError {
		return result, nil
	}
	said := stderr
	if s.end != nil && s.end.IsError {
		said = cmp.Or(strings.TrimSpace(s.end.Result), strings.Join(s.end.Errors, "\n"), said, s.end.Subtype)
		if s.end.StartupFailure == "resume_target_not_found" {
			return result, errNoConversation
		}
	}
	if s.limited || limitText.MatchString(said) {
		return result, &agent.LimitError{Agent: Name, RetryAt: cmp.Or(s.resets, resetTime(said, time.Now())), Detail: cli.Shorten(said, 500)}
	}
	if err == nil {
		err = errors.New("the turn failed")
	}
	return result, fmt.Errorf("%s: %w: %s", Name, err, cli.Shorten(said, 2000))
}

// stream reads the output.
type stream struct {
	log     cli.Log
	tools   map[string]string // what was done, by id
	model   string
	limited bool
	resets  time.Time
	end     *end
}

type event struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Model   string `json:"model"`
	Parent  string `json:"parent_tool_use_id"` // set in what a subagent does
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Limit struct {
		Status   string `json:"status"`
		ResetsAt int64  `json:"resetsAt"`
	} `json:"rate_limit_info"`
}

// end is the last event. The usage and the cost are totals of the conversation.
type end struct {
	Subtype        string   `json:"subtype"`
	IsError        bool     `json:"is_error"`
	Result         string   `json:"result"`
	Errors         []string `json:"errors"`
	StartupFailure string   `json:"startup_failure_reason"`
	CostUSD        *float64 `json:"total_cost_usd"`
	Models         map[string]struct {
		Input      int64 `json:"inputTokens"`
		Output     int64 `json:"outputTokens"`
		CacheRead  int64 `json:"cacheReadInputTokens"`
		CacheWrite int64 `json:"cacheCreationInputTokens"`
	} `json:"modelUsage"`
}

type block struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Input   map[string]any  `json:"input"`
	ToolID  string          `json:"tool_use_id"`
	Content json.RawMessage `json:"content"`
}

func (s *stream) line(line []byte) {
	var e event
	if json.Unmarshal(line, &e) != nil {
		return
	}
	switch e.Type {
	case "system":
		if e.Subtype == "init" {
			s.model = e.Model
		}
	case "rate_limit_event":
		s.limited, s.resets = e.Limit.Status == "rejected", time.Time{}
		if s.limited && e.Limit.ResetsAt > 0 {
			s.resets = time.Unix(e.Limit.ResetsAt, 0)
		}
	case "assistant", "user":
		var blocks []block
		_ = json.Unmarshal(e.Message.Content, &blocks) // or it is a plain text, which is not of interest
		for _, b := range blocks {
			s.block(e, b)
		}
	case "result":
		s.end = new(end)
		_ = json.Unmarshal(line, s.end)
	}
}

func (s *stream) block(e event, b block) {
	switch b.Type {
	case "text":
		if e.Type == "assistant" && e.Parent == "" {
			s.log.Message(b.Text)
		}
	case "tool_use":
		what := b.Name
		for _, field := range []string{"command", "file_path", "pattern", "query", "url", "description"} {
			if v, ok := b.Input[field].(string); ok {
				what += ": " + v
				break
			}
		}
		s.tools[b.ID] = what
	case "tool_result":
		what, outcome := s.tools[b.ToolID], text(b.Content)
		delete(s.tools, b.ToolID)
		if strings.HasPrefix(what, "Read") {
			outcome = "" // the content of a file says little
		}
		s.log.Step(what, outcome)
	}
}

// text returns the text of a tool's result, which is a string or a list of blocks.
func text(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var blocks []block
	_ = json.Unmarshal(content, &blocks)
	var parts []string
	for _, b := range blocks {
		parts = append(parts, b.Text)
	}
	return strings.Join(parts, "\n")
}

// state is what the next turn needs to know its own part of the totals.
type state struct {
	Session string  `json:"session"`
	CostUSD float64 `json:"cost_usd"`
	Tokens  string  `json:"tokens"` // for pricing.SinceLastTurn
}

// setUsage fills in what the turn itself took.
func setUsage(r *agent.Result, e end) {
	if len(e.Models) == 0 && (e.CostUSD == nil || e.IsError && *e.CostUSD == 0) {
		return // no measurements, or a failed startup reporting a placeholder zero
	}
	var last state
	if json.Unmarshal([]byte(r.ResumeState), &last) != nil || last.Session != r.SessionID {
		last = state{Session: r.SessionID} // the totals have started again
	}
	var totals agent.Usage
	for _, m := range e.Models {
		totals.InputTokens += m.Input
		totals.OutputTokens += m.Output
		totals.CachedInputTokens += m.CacheRead
		totals.CacheWriteTokens += m.CacheWrite
	}
	if e.CostUSD != nil {
		if *e.CostUSD < last.CostUSD {
			last.CostUSD = 0
			if len(e.Models) > 0 {
				last.Tokens = ""
			}
		}
		cost := *e.CostUSD - last.CostUSD
		r.CostUSD, r.CostSource = &cost, agent.CostReported
		last.CostUSD = *e.CostUSD
	}
	if len(e.Models) > 0 {
		r.Usage, last.Tokens = pricing.SinceLastTurn(r.SessionID, last.Tokens, &totals)
	}
	next, err := json.Marshal(last)
	if err != nil {
		panic(err) // it contains only text and numbers
	}
	r.ResumeState = string(next)
}

var (
	limitText = regexp.MustCompile(`(?i)\b(session|usage|weekly) limit\b`)
	resetText = regexp.MustCompile(`(?i)resets (\d{1,2}(?::\d{2})?[ap]m) \(([^)]+)\)`)
)

// resetTime reads a time such as "resets 7:30pm (America/New_York)". It is zero if there
// is none.
func resetTime(said string, now time.Time) time.Time {
	m := resetText.FindStringSubmatch(said)
	if m == nil {
		return time.Time{}
	}
	zone, err := time.LoadLocation(m[2])
	if err != nil {
		return time.Time{}
	}
	layout := "3pm"
	if strings.Contains(m[1], ":") {
		layout = "3:04pm"
	}
	return cli.NextClock(layout, strings.ToLower(m[1]), now.In(zone))
}
