// Package cli runs the command-line programs of coding agents. It keeps the server's
// credentials from them and stops everything that a turn has started.
package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/subprocess"
)

// grace is how long a program has to end after it is interrupted, and how long its
// output is read after it has ended. The server waits longer than this when it stops.
const grace = 5 * time.Second

// maxStderr is how much of the end of the error output is kept.
const maxStderr = 64 << 10

// Command is a program that carries out a turn.
type Command struct {
	Name      string
	Args      []string
	Env       []string          // in addition to the server's environment
	Line      func(line []byte) // gets each line of the output, without its end
	SessionID *string           // updated by Line when the CLI assigns its own ID
}

// Run carries out a turn. The prompt is the program's input, where it has no size limit
// and other users can't see it. The error output goes to the turn's log at the end, and
// its last part is returned. When Run returns, nothing that the program started is
// left running, as far as it can be found.
func Run(ctx context.Context, t agent.Turn, c Command) (stderr string, err error) {
	// Claude accepts a caller-assigned UUID. All CLIs also know the ID up
	// front on resume. A missing conversation can cause a second launch.
	if t.OnSession != nil && t.SessionID != "" {
		if err := t.OnSession(t.SessionID); err != nil {
			return "", err
		}
	}
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = t.WorkDir
	cmd.Env = append(environment(), c.Env...)
	cmd.Stdin = strings.NewReader(t.Prompt)
	out, errs := &lines{each: c.Line}, &tail{}
	if c.SessionID != nil && t.OnSession != nil {
		reported := t.SessionID
		out.each = func(line []byte) {
			c.Line(line)
			if id := *c.SessionID; id != "" && id != reported {
				reported = id
				// The process is already running. Final usage records the ID
				// again if the early write failed.
				if err := t.OnSession(id); err != nil {
					fmt.Fprintf(t.Log, "Could not save the session at startup: %v\n", err)
				}
			}
		}
	}
	cmd.Stdout, cmd.Stderr = out, errs
	cmd.WaitDelay = grace
	err = subprocess.Run(ctx, cmd, syscall.SIGINT)
	out.end()
	stderr = strings.TrimSpace(strings.ToValidUTF8(string(errs.end), ""))
	if stderr != "" {
		fmt.Fprintln(t.Log, stderr)
	}
	if out.tooLong {
		err = errors.Join(err, fmt.Errorf("agent output line exceeds %d MiB", maxLine>>20))
	}
	return stderr, err
}

// Output runs a short command that is not part of a turn and returns what it prints as
// its result and as messages, even if it fails.
func Output(ctx context.Context, name string, args ...string) (result, messages string) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = os.TempDir() // the settings of a repo don't matter
	cmd.Env = environment()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	_ = cmd.Run()
	return out.String(), errs.String()
}

// Installed reports whether a program can be found.
func Installed(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// session lists variables that describe the Claude Code session in which the server was
// started, if it was. An agent must not take itself for a part of that.
var session = []string{
	"CLAUDECODE", "CLAUDE_CODE_CHILD_NOTES_DIR", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_EXECPATH",
	"CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN", "CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_SESSION_ID",
	"CLAUDE_EFFORT", "CLAUDE_PID",
}

// environment is the server's own, without its GitHub token. The rest stays, because
// the tools that a repo needs can depend on anything in it.
func environment() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == "GITHUB_TOKEN" || slices.Contains(session, name)
	})
}

const maxLine = 8 << 20

// lines passes on complete events. Drain oversized events through the next
// newline so the child can exit and later usage reports still reach the adapter.
type lines struct {
	each              func([]byte)
	rest              []byte
	skipping, tooLong bool
}

func (l *lines) Write(p []byte) (int, error) {
	n := len(p)
	for {
		i := bytes.IndexByte(p, '\n')
		part := p
		if i >= 0 {
			part = p[:i]
		}
		if len(part) > maxLine-len(l.rest) {
			l.skipping, l.tooLong = true, true
			l.rest = nil
		}
		if !l.skipping {
			l.rest = append(l.rest, part...)
		}
		if i < 0 {
			return n, nil
		}
		if !l.skipping {
			l.each(l.rest)
		}
		l.rest, l.skipping, p = nil, false, p[i+1:]
	}
}

// end passes on a last line that is not terminated.
func (l *lines) end() {
	if len(l.rest) > 0 {
		l.each(l.rest)
	}
}

// tail keeps the end of what is written.
type tail struct{ end []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.end = append(t.end, p...)
	t.end = t.end[max(0, len(t.end)-maxStderr):]
	return len(p), nil
}

// Log writes a readable account of a turn to its log. It holds back the last message,
// because the engine adds that from the result.
type Log struct {
	To   io.Writer
	last string
}

// Message adds something that the agent said.
func (l *Log) Message(text string) {
	if text = strings.TrimSpace(text); text != "" {
		l.flush()
		l.last = text
	}
}

// Last returns the last message.
func (l *Log) Last() string { return l.last }

// Step adds something that the agent did, and its outcome if there is one.
func (l *Log) Step(what, outcome string) {
	l.flush()
	fmt.Fprintf(l.To, "> %s\n", Shorten(strings.TrimSpace(what), 2000))
	if outcome = strings.TrimSpace(outcome); outcome != "" {
		fmt.Fprintln(l.To, Shorten(outcome, 2000))
	}
	fmt.Fprintln(l.To)
}

func (l *Log) flush() {
	if l.last != "" {
		fmt.Fprintf(l.To, "%s\n\n", l.last)
		l.last = ""
	}
}

// Shorten cuts the middle out of a text that has more bytes than the limit.
func Shorten(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	head, end := limit/2, len(s)-limit/2
	for head > 0 && !utf8.RuneStart(s[head]) {
		head--
	}
	for end < len(s) && !utf8.RuneStart(s[end]) {
		end++
	}
	return s[:head] + "\n[...]\n" + s[end:]
}

// NextClock returns when a clock shows a time next, in the time zone of now. A time that
// has just passed is returned as it is, because reading it took a moment. The result is
// zero if the text doesn't have the layout.
func NextClock(layout, text string, now time.Time) time.Time {
	c, err := time.Parse(layout, text)
	if err != nil {
		return time.Time{}
	}
	// Walk elapsed minutes so both occurrences of a repeated time are
	// considered in order, even where the clock changes by half an hour.
	for at := now.Add(-5 * time.Minute).Truncate(time.Minute); ; at = at.Add(time.Minute) {
		if now.Sub(at) <= 5*time.Minute && at.Hour() == c.Hour() && at.Minute() == c.Minute() {
			return at
		}
	}
}
