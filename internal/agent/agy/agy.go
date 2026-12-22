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

func New(model string) *Agent { return &Agent{model: cmp.Or(model, pricing.DefaultAgyModel)} }

func (*Agent) Name() string { return Name }

func (*Agent) Available(ctx context.Context) bool {
	if !cli.Installed(Name) {
		return false
	}
	status := strings.ToLower(cli.Output(ctx, Name, "models"))
	return !strings.Contains(status, "agy login") && !strings.Contains(status, "not logged in") &&
		!strings.Contains(status, "not authenticated") && !strings.Contains(status, "sign in required")
}

var missing = errors.New("conversation not found")

func (a *Agent) Run(ctx context.Context, t agent.Turn) (*agent.Result, error) {
	r, err := a.run(ctx, t)
	if errors.Is(err, missing) && ctx.Err() == nil {
		t.SessionID, t.ResumeState = "", ""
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
	stderr, err := cli.Run(ctx, t, cli.Command{Name: Name, Args: args, Line: s.line})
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
	if quota.MatchString(detail) {
		reset, _ := time.Parse(time.RFC3339, timestamp.FindString(detail))
		return r, &agent.LimitError{Agent: Name, RetryAt: reset, Detail: cli.Shorten(detail, 500)}
	}
	if err == nil {
		err = errors.New("no successful result")
	}
	return r, fmt.Errorf("%s: %w: %s", Name, err, cli.Shorten(cmp.Or(detail, s.result.Response), 2000))
}

var quota = regexp.MustCompile(`(?i)resource_exhausted|quota (?:has been )?(?:exhausted|exceeded|limit)|(?:usage|rate) limit|exhausted your (?:model )?quota|reached (?:your |the )?(?:model )?quota`)
var timestamp = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)`)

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
	s.session = cmp.Or(e.ID, e.Step.ID, e.Result.ID, s.session)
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
