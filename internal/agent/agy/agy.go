// Package agy runs the Google Antigravity CLI.
package agy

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

const Name = "agy"

type Agent struct{ model string }

func New(model string) *Agent { return &Agent{model: model} }

func (*Agent) Name() string { return Name }

func (*Agent) Available(ctx context.Context) bool {
	if !cli.Installed(Name) {
		return false
	}
	result, messages := cli.Output(ctx, Name, "models")
	status := strings.ToLower(result + messages)
	return !strings.Contains(status, "agy login") && !strings.Contains(status, "not logged in") &&
		!strings.Contains(status, "not authenticated") && !strings.Contains(status, "sign in required")
}

var missing = errors.New("conversation not found")

func (a *Agent) Run(ctx context.Context, t agent.Turn) (*agent.Result, error) {
	r, err := a.run(ctx, t)
	if errors.Is(err, missing) {
		t.StartFresh()
		return a.run(ctx, t)
	}
	return r, err
}

// Agy model IDs encode effort. Passing a separate, conflicting --effort
// would reject the turn before it starts.
func (a *Agent) run(ctx context.Context, t agent.Turn) (*agent.Result, error) {
	args := []string{"--no-server", "--input-format", "stream-json", "--output-format", "stream-json",
		"--disable-slash-commands", "--dangerously-skip-permissions", "--model", a.model}
	if t.SessionID != "" {
		args = append(args, "--conversation", t.SessionID)
	}
	for _, dir := range append([]string{t.OutputDir}, t.ReadDirs...) {
		args = append(args, "--add-dir", dir)
	}
	input, err := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": t.Prompt}})
	if err != nil {
		return nil, err
	}
	t.Prompt = string(input) + "\n"
	s := stream{session: t.SessionID, log: cli.Log{To: t.Log}}
	stderr, err := cli.Run(ctx, t, cli.Command{Name: Name, Args: args, Line: s.line, SessionID: &s.session})
	r := &agent.Result{SessionID: s.session, Model: cmp.Or(s.model, a.model), Message: strings.TrimSpace(s.result.Response)}
	if r.Message == "" {
		r.Message = strings.TrimSpace(s.text.String())
	}
	var totals *agent.Usage
	if u := s.result.Usage; u != nil {
		// Cache reads are separate. Output already includes thinking tokens.
		totals = &agent.Usage{InputTokens: u.Input, OutputTokens: u.Output, CachedInputTokens: u.Cached}
	}
	r.Usage, r.ResumeState = pricing.SinceLastTurn(s.session, t.ResumeState, totals)
	pricing.SetCost(r)
	if err == nil && s.result.Status == "SUCCESS" {
		return r, nil
	}
	// Assistant prose can describe quotas or missing conversations even
	// when a later process error is unrelated. Only trust error channels.
	detail := cmp.Or(s.result.Error, stderr)
	if t.SessionID != "" && strings.Contains(detail, fmt.Sprintf("conversation %q not found", t.SessionID)) {
		return r, missing
	}
	// The structured result can be less specific than the CLI's stderr.
	var limit *agent.LimitError
	for _, problem := range []string{s.result.Error, stderr} {
		if !quota.MatchString(problem) {
			continue
		}
		limit = &agent.LimitError{Agent: Name, RetryAt: resetTime(problem, time.Now()), Detail: cli.Shorten(problem, 500)}
		if !limit.RetryAt.IsZero() {
			break
		}
	}
	if limit != nil {
		return r, limit
	}
	if err == nil {
		err = errors.New("no successful result")
	}
	return r, fmt.Errorf("%s: %w: %s", Name, err, cli.Shorten(cmp.Or(detail, s.result.Response), 2000))
}

var quota = regexp.MustCompile(`(?i)resource_exhausted|quota (?:has been )?(?:exhausted|exceeded|limit|reached)|(?:usage|rate) limit|exhausted your (?:model )?quota|reached (?:your |the )?(?:model )?quota`)
var timestamp = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)`)
var named = regexp.MustCompile(`(?i)\b(?:until|resets?(?: at| on)?):?\s+(` + timestamp.String() + `)`)
var countdown = regexp.MustCompile(`(?i)\bresets in\s+((?:\d+(?:\.\d+)?[hms])+)\b`)

// Agy reports either a countdown such as "Resets in 1h6m22s." or an
// absolute reset time. Its log lines can have timestamps too, which are in the past. A zero
// time lets the engine use its default cooldown.
func resetTime(detail string, now time.Time) time.Time {
	if match := countdown.FindStringSubmatch(detail); match != nil {
		if wait, err := time.ParseDuration(strings.ToLower(match[1])); err == nil && wait > 0 {
			return now.Add(wait)
		}
	}
	if match := named.FindStringSubmatch(detail); match != nil {
		reset, _ := time.Parse(time.RFC3339, match[1])
		return reset
	}
	reset := now
	for _, text := range timestamp.FindAllString(detail, -1) {
		if t, err := time.Parse(time.RFC3339, text); err == nil && t.After(reset) {
			reset = t
		}
	}
	if reset.Equal(now) {
		return time.Time{}
	}
	return reset
}

type result struct {
	ID                      string `json:"conversation_id"`
	Status, Response, Error string
	Usage                   *struct {
		Input  int64 `json:"input_tokens"`
		Output int64 `json:"output_tokens"`
		Cached int64 `json:"cache_read_tokens"`
	}
}

type stream struct {
	log            cli.Log
	model, session string
	text           strings.Builder
	result         result
}

func (s *stream) line(line []byte) {
	var e struct {
		Event  string
		ID     string `json:"conversation_id"`
		Init   struct{ Model string }
		Result result
		Step   struct {
			ID    string `json:"conversation_id"`
			Type  string `json:"step_type"`
			Delta string `json:"text_delta"`
			State string
			Tool  string `json:"tool_name"`
			Info  struct {
				Name       string
				Parameters json.RawMessage
				Output     string
				Error      struct{ Message string }
			} `json:"tool_info"`
		} `json:"step_update"`
	}
	if json.Unmarshal(line, &e) != nil {
		return
	}
	// Keep the original conversation even if a later step has its own ID.
	s.session = cmp.Or(s.session, e.ID, e.Step.ID, e.Result.ID)
	switch e.Event {
	case "init":
		s.model = e.Init.Model
	case "result":
		s.result = e.Result
	case "step_update":
		v := e.Step
		if v.Type == "agent_response" {
			s.text.WriteString(v.Delta)
		}
		if v.Type == "tool" && v.State == "DONE" {
			s.log.Message(s.text.String())
			s.text.Reset()
			s.log.Step(cmp.Or(v.Tool, v.Info.Name)+" "+string(v.Info.Parameters), cmp.Or(v.Info.Error.Message, v.Info.Output))
		}
	}
}
