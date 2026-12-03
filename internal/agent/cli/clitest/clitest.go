// Package clitest puts a fake program in place of an agent's.
package clitest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
)

// Turn returns a turn and its log.
func Turn(t *testing.T) (agent.Turn, *bytes.Buffer) {
	var log bytes.Buffer
	return agent.Turn{WorkDir: t.TempDir(), OutputDir: "/out", Prompt: "do it", Log: &log}, &log
}

// Available checks whether an agent is available for each script in place of its
// program, and that it isn't without one.
func Available(t *testing.T, a agent.Agent, scripts map[string]bool) {
	t.Helper()
	for script, want := range scripts {
		New(t, a.Name(), script)
		if got := a.Available(t.Context()); got != want {
			t.Errorf("%s: got %v", script, got)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if a.Available(t.Context()) {
		t.Error("available without being installed")
	}
}

// Fake is a program that records how it is called.
type Fake struct{ dir string }

// New replaces a program for the rest of the test by a shell script. The script can find
// out in $CALL how often it was called.
func New(t *testing.T, name, script string) Fake {
	t.Helper()
	dir := t.TempDir()
	script = `#!/bin/sh
DIR='` + dir + `'
echo x >> "$DIR/calls"
CALL=$(wc -l < "$DIR/calls" | tr -d ' ')
echo "$*" > "$DIR/args$CALL"
cat > "$DIR/stdin"
` + script
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	return Fake{dir}
}

// Args returns the arguments of a call, counted from 1, separated by spaces.
func (f Fake) Args(call string) string { return f.read("args" + call) }

// Input returns the input of the last call.
func (f Fake) Input() string { return f.read("stdin") }

func (f Fake) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(f.dir, name))
	return strings.TrimSuffix(string(b), "\n")
}
