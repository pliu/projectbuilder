package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/subprocess"
)

// As an agent, this program leaves another running in a session of its own. Unlike those
// that come with macOS, it shows its environment.
func TestMain(m *testing.M) {
	switch os.Getenv("TEST_ROLE") {
	case "":
		os.Exit(m.Run())
	case "leftover":
		time.Sleep(time.Minute)
	case "agent":
		leave(os.Args[1])
		if os.Args[2] == "wait" {
			time.Sleep(time.Minute)
		}
	case "server":
		_, _ = Run(context.Background(), agent.Turn{WorkDir: os.Args[2], Log: os.Stderr}, asAgent(os.Args[1], "wait"))
	}
}

func asAgent(file, how string) Command {
	return Command{Name: os.Args[0], Args: []string{file, how}, Env: []string{"TEST_ROLE=agent"}, Line: func([]byte) {}}
}

// leave starts a program and writes its id to a file.
func leave(file string) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "TEST_ROLE=leftover")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	if err := os.WriteFile(file+".new", []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		panic(err)
	}
	if err := os.Rename(file+".new", file); err != nil {
		panic(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("not in time: " + what)
}

func running(pid int) bool { return syscall.Kill(pid, 0) == nil }

func pidIn(t *testing.T, file string) (pid int) {
	t.Helper()
	eventually(t, "the process starts", func() bool {
		b, err := os.ReadFile(file)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil
	})
	return pid
}

func needPS(t *testing.T) {
	if err := exec.Command("ps", "ax").Run(); err != nil {
		t.Skip("processes can't be listed here")
	}
}

func TestNothingIsLeftRunning(t *testing.T) {
	needPS(t)
	for _, how := range []string{"end", "wait"} {
		t.Run(how, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "pid")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			turn := agent.Turn{WorkDir: t.TempDir(), Log: &bytes.Buffer{}}
			go func() {
				_, err := Run(ctx, turn, asAgent(file, how))
				done <- err
			}()
			pid := pidIn(t, file)
			if how == "wait" {
				cancel()
			}
			if err := <-done; (err != nil) != (how == "wait") {
				t.Errorf("got %v", err)
			}
			eventually(t, "the leftover ends", func() bool { return !running(pid) })
		})
	}
}

// Programs that come with macOS don't show their environment, but are found as
// descendants.
func TestCancelStopsCommandsOfTheSystem(t *testing.T) {
	t.Parallel()
	needPS(t)
	file := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	turn := agent.Turn{WorkDir: t.TempDir(), Log: &bytes.Buffer{}}
	go func() {
		defer close(done)
		_, _ = Run(ctx, turn, Command{
			Name: "/bin/bash", Args: []string{"-c", `set -m; sleep 60 & echo $! > "$0.new"; mv "$0.new" "$0"; wait`, file}, Line: func([]byte) {},
		})
	}()
	pid := pidIn(t, file)
	cancel()
	<-done
	eventually(t, "sleep ends", func() bool { return !running(pid) })
}

// What drops the marker is found while its parent is running.
func TestCleanEnvironment(t *testing.T) {
	t.Parallel()
	needPS(t)
	file := filepath.Join(t.TempDir(), "pid")
	_, err := Run(t.Context(), agent.Turn{WorkDir: t.TempDir(), Log: &bytes.Buffer{}}, Command{
		Name: "/bin/bash", Args: []string{"-c", `set -m; env -i TEST_ROLE=leftover "$1" > /dev/null 2>&1 & echo $! > "$0"; sleep 3`, file, os.Args[0]}, Line: func([]byte) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	pid := pidIn(t, file)
	eventually(t, "the leftover ends", func() bool { return !running(pid) })
}

func TestStopLeftovers(t *testing.T) {
	needPS(t)
	data, file := t.TempDir(), filepath.Join(t.TempDir(), "pid")
	work := filepath.Join(data, "projects", "x", "repo")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	server := exec.Command(os.Args[0], file, work)
	server.Env = append(os.Environ(), "TEST_ROLE=server")
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	pid := pidIn(t, file)
	_ = server.Process.Kill()
	_ = server.Wait()
	subprocess.StopLeftovers(filepath.Join(data, "proj"), []string{"repo", "planner"}) // another server's
	subprocess.StopLeftovers(filepath.Dir(data)+"/projects", []string{"repo", "planner"})
	if !running(pid) {
		t.Fatal("the agent of another server was stopped")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(data, link); err != nil {
		t.Fatal(err)
	}
	subprocess.StopLeftovers(filepath.Join(link, "projects"), []string{"repo", "planner"})
	eventually(t, "the leftover ends", func() bool { return !running(pid) })
}

func TestRun(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghp_secret")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "outer")
	t.Setenv("KEPT", "kept")
	var lines []string
	var log bytes.Buffer
	dir := t.TempDir()
	long := strings.Repeat("x", 1<<20)
	stderr, err := Run(t.Context(), agent.Turn{WorkDir: dir, Prompt: long + "\nlast", Log: &log}, Command{
		Name: "sh", Args: []string{"-c", `cat; echo; echo "[$GITHUB_TOKEN$CLAUDE_CODE_SESSION_ID$KEPT$MORE]"; pwd -P; printf end; echo problem >&2; exit 3`},
		Env: []string{"MORE=more"}, Line: func(l []byte) { lines = append(lines, string(l)) },
	})
	real, _ := filepath.EvalSymlinks(dir)
	if want := []string{long, "last", "[keptmore]", real, "end"}; fmt.Sprint(lines) != fmt.Sprint(want) {
		t.Errorf("got %d lines, the last are %q", len(lines), lines[max(0, len(lines)-4):])
	}
	if stderr != "problem" || log.String() != "problem\n" || err == nil || !strings.Contains(err.Error(), "3") {
		t.Errorf("got %q, %v, log %q", stderr, err, log.String())
	}
	if _, err := Run(t.Context(), agent.Turn{WorkDir: dir}, Command{Name: "no-such-program"}); err == nil {
		t.Error("a missing program can be run")
	}
}

func TestLog(t *testing.T) {
	var b bytes.Buffer
	l := Log{To: &b}
	l.Message(" one ")
	l.Message("")
	l.Step("ls", "a\n")
	l.Message("two")
	l.Message("three")
	if want := "one\n\n> ls\na\n\ntwo\n\n"; b.String() != want || l.Last() != "three" {
		t.Errorf("got %q and %q", b.String(), l.Last())
	}
}

func TestShorten(t *testing.T) {
	if got := Shorten("short", 5); got != "short" {
		t.Error(got)
	}
	if got := Shorten("ééééé", 6); got != "é\n[...]\né" {
		t.Errorf("%q", got)
	}
}

func TestNextClock(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 46, 30, 0, time.UTC)
	for text, want := range map[string]time.Time{
		"10:47": time.Date(2026, 12, 31, 10, 47, 0, 0, time.UTC),
		"10:46": time.Date(2026, 12, 31, 10, 46, 0, 0, time.UTC),
		"10:40": time.Date(2027, 1, 1, 10, 40, 0, 0, time.UTC),
		"x":     {},
	} {
		if got := NextClock("15:04", text, now); !got.Equal(want) {
			t.Errorf("%s: got %s", text, got)
		}
	}
	midnight := time.Date(2027, 1, 1, 0, 0, 2, 0, time.UTC)
	if got := NextClock("15:04", "23:59", midnight); !got.Equal(midnight.Add(-62 * time.Second)) {
		t.Errorf("just before midnight: got %s", got)
	}
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	after := time.Date(2026, 3, 9, 0, 0, 0, 0, zone) // the day before had no 2:30
	if got := NextClock("15:04", "02:30", after); !got.Equal(after.Add(150 * time.Minute)) {
		t.Errorf("after the clock change: got %s", got)
	}
	again := time.Date(2026, 11, 1, 0, 0, 0, 0, zone).Add(145 * time.Minute) // 1:25 for the second time
	if got := NextClock("15:04", "01:30", again); !got.Equal(again.Add(5 * time.Minute)) {
		t.Errorf("when the clock shows it twice: got %s", got)
	}
	first := time.Date(2026, 11, 1, 0, 0, 0, 0, zone).Add(85 * time.Minute) // and for the first time
	if got := NextClock("15:04", "01:30", first); !got.Equal(first.Add(5 * time.Minute)) {
		t.Errorf("before the clock shows it twice: got %s", got)
	}
}

func TestOutputLimit(t *testing.T) {
	line := strings.Repeat("x", maxLine)
	for _, suffix := range []string{"", "\nusage\n"} {
		var got []int
		turn := agent.Turn{WorkDir: t.TempDir(), Log: &bytes.Buffer{}, Prompt: line + "\n" + line + "x" + suffix}
		_, err := Run(t.Context(), turn, Command{Name: "cat", Line: func(b []byte) { got = append(got, len(b)) }})
		if err == nil || !strings.Contains(err.Error(), "output line exceeds") {
			t.Fatalf("expected oversized output error, got %v", err)
		}
		want := []int{maxLine}
		if suffix != "" {
			want = append(want, len("usage"))
		}
		if !slices.Equal(got, want) {
			t.Errorf("processed lines %v", got)
		}
	}
}
