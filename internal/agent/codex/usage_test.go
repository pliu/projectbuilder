package codex

import (
	"testing"

	"github.com/pliu/projectbuilder/internal/agent/cli/clitest"
)

func TestMissingUsagePreservesResumeState(t *testing.T) {
	clitest.New(t, Name, `echo '{"type":"thread.started","thread_id":"t1"}'
echo '{"type":"turn.completed"}'`)
	in, _ := clitest.Turn(t)
	in.ResumeState = "previous"
	got, err := New("gpt-6.2-sol").Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Usage != nil || got.ResumeState != in.ResumeState {
		t.Errorf("missing usage: %+v", got)
	}
	if got.CostUSD != nil {
		t.Errorf("missing usage recorded as $%v, tokens %+v", *got.CostUSD, got.Usage)
	}
}

func TestReportedZeroUsage(t *testing.T) {
	clitest.New(t, Name, `echo '{"type":"thread.started","thread_id":"t1"}'
echo '{"type":"turn.completed","usage":{"input_tokens":0,"output_tokens":0}}'`)
	in, _ := clitest.Turn(t)
	got, err := New("gpt-6.2-sol").Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Usage == nil || got.CostUSD == nil || *got.CostUSD != 0 {
		t.Fatalf("explicit zero usage: %+v", got)
	}
}
