// Package codex runs the Codex CLI.
package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/cli"
	"github.com/pliu/projectbuilder/internal/agent/pricing"
)

// Name is the agent's name, and that of its program.
const Name = "codex"

// Agent is Codex.
type Agent struct{ model string }

// New returns an agent that uses a model.
func New(model string) *Agent { return &Agent{model: model} }

func (*Agent) Name() string { return Name }

// Available implements agent.Agent.
func (*Agent) Available(ctx context.Context) bool {
	if !cli.Installed(Name) {
		return false
	}
	result, messages := cli.Output(ctx, Name, "login", "status")
	return !strings.Contains(strings.ToLower(result+messages), "not logged in")
}

// Run implements agent.Agent.
func (a *Agent) Run(ctx context.Context, t agent.Turn) (*agent.Result, error) {
	result, err := a.run(ctx, t)
	if t.SessionID != "" && errors.Is(err, errNoConversation) {
		t.StartFresh()
		return a.run(ctx, t)
	}
	return result, err
}

var errNoConversation = errors.New("the conversation does not exist")

func (a *Agent) run(ctx context.Context, t agent.Turn) (*agent.Result, error) {
	args := []string{"exec"}
	if t.SessionID != "" {
		args = append(args, "resume")
	}
	args = append(args, "--json", "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check", "--model", a.model)
	if t.Effort != "" {
		args = append(args, "--effort", t.Effort)
	}
	if t.SessionID != "" {
		args = append(args, t.SessionID)
	}
	s := stream{log: cli.Log{To: t.Log}, session: t.SessionID}
	stderr, err := cli.Run(ctx, t, cli.Command{Name: Name, Args: append(args, "-"), Line: s.line, SessionID: &s.session})

	result := &agent.Result{SessionID: s.session, Message: s.log.Last(), Model: a.model}
	result.Usage, result.ResumeState = pricing.SinceLastTurn(s.session, t.ResumeState, s.totals)
	pricing.SetCost(result)
	if err == nil && s.completed {
		return result, nil
	}
	said := cmp.Or(s.problem, stderr)
	if strings.Contains(stderr, "no rollout found for thread") {
		return result, errNoConversation
	}
	// The reported problem can be an earlier one that Codex has overcome.
	for _, text := range []string{s.problem, stderr} {
		if strings.Contains(strings.ToLower(text), "hit your usage limit") {
			return result, &agent.LimitError{Agent: Name, RetryAt: resetTime(text, time.Now()), Detail: cli.Shorten(text, 500)}
		}
	}
	if err == nil {
		err = errors.New("the turn failed")
	}
	return result, fmt.Errorf("%s: %w: %s", Name, err, cli.Shorten(said, 2000))
}

// stream reads the output.
type stream struct {
	log       cli.Log
	session   string
	completed bool
	totals    *agent.Usage // of the conversation, once the turn is complete
	problem   string       // the last one, which Codex may have overcome
}

type event struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Error    struct {
		Message string `json:"message"`
	} `json:"error"`
	Item  item `json:"item"`
	Usage *struct {
		Input      int64 `json:"input_tokens"` // including the next two
		Cached     int64 `json:"cached_input_tokens"`
		CacheWrite int64 `json:"cache_write_input_tokens"`
		Output     int64 `json:"output_tokens"`
	} `json:"usage"`
}

type item struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Message  string `json:"message"`
	Command  string `json:"command"`
	Output   string `json:"aggregated_output"`
	ExitCode *int   `json:"exit_code"`
	Query    string `json:"query"`
	Changes  []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"changes"`
}

func (s *stream) line(line []byte) {
	var e event
	if json.Unmarshal(line, &e) != nil {
		return
	}
	switch e.Type {
	case "thread.started":
		s.session = e.ThreadID
	case "item.completed":
		s.item(e.Item)
	case "turn.completed":
		s.completed = true
		u := e.Usage
		if u == nil {
			return
		}
		s.totals = &agent.Usage{
			InputTokens: max(0, u.Input-u.Cached-u.CacheWrite), CachedInputTokens: u.Cached, CacheWriteTokens: u.CacheWrite, OutputTokens: u.Output,
		}
	case "error", "turn.failed":
		s.problem = cmp.Or(e.Error.Message, e.Message, s.problem)
		s.log.Step("Problem", s.problem)
	}
}

func (s *stream) item(i item) {
	switch i.Type {
	case "agent_message":
		s.log.Message(i.Text)
	case "command_execution":
		outcome := i.Output
		if i.ExitCode != nil && *i.ExitCode != 0 {
			outcome += fmt.Sprintf("\n(exit code %d)", *i.ExitCode)
		}
		s.log.Step(i.Command, outcome)
	case "file_change":
		var changes []string
		for _, c := range i.Changes {
			changes = append(changes, c.Kind+" "+c.Path)
		}
		s.log.Step("Files: "+strings.Join(changes, ", "), "")
	case "web_search":
		s.log.Step("Search: "+i.Query, "")
	case "error":
		s.log.Step("Warning", i.Message)
	}
}

var resetText = regexp.MustCompile(`try again at (?:([A-Z][a-z]{2} \d{1,2})(?:st|nd|rd|th), (\d{4}) )?(\d{1,2}:\d{2} [AP]M)`)

// resetTime reads a time such as "try again at 10:46 AM" or "try again at Sep 5th, 2026
// 2:09 AM", in the computer's time zone. It is zero if there is none.
func resetTime(said string, now time.Time) time.Time {
	m := resetText.FindStringSubmatch(said)
	if m == nil {
		return time.Time{}
	}
	if m[1] == "" {
		return cli.NextClock("3:04 PM", m[3], now)
	}
	at, err := time.ParseInLocation("Jan 2 2006 3:04 PM", m[1]+" "+m[2]+" "+m[3], now.Location())
	if err != nil {
		return time.Time{}
	}
	return at
}
