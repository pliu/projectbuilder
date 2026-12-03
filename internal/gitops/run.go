package gitops

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Errors that repeating the same command cannot fix. Anything else, such as a
// network problem, may be temporary.
var (
	ErrInvalidSource = errors.New("not a usable git source")
	ErrAccess        = errors.New("access to the repository was denied")
	ErrNotFound      = errors.New("the repository or branch does not exist, or is not visible with these credentials")
	ErrEmpty         = errors.New("the repository has no commits")
	ErrRejected      = errors.New("the remote rejected the push")
)

// killDelay is how long git's output is read after it has been stopped.
const killDelay = 5 * time.Second

// tokenScope is the only place a token is sent to. A variable for tests.
var tokenScope = "https://github.com/"

// githubSSH matches the part of a GitHub URL for ssh that comes before the repo.
var githubSSH = regexp.MustCompile(`(?i)^(ssh://([^@/]+@)?(github\.com(:22)?|ssh\.github\.com:443)/|([^@/:]+@)?github\.com:/?)`)

// command is one git invocation.
type command struct {
	gitDir   string // empty for commands outside a repo
	workTree string // empty for commands that need none
	env      []string
	token    string // sent to tokenScope only
	stdin    string
	settings []setting // besides those for every command
}

type setting struct{ key, value string }

// run executes git and returns its output without the final newline.
func (c command) run(ctx context.Context, args ...string) (string, error) {
	settings := []setting{
		{"core.hooksPath", "/dev/null"}, // never run hooks
		{"core.fsmonitor", "false"},     // can name a program too
		{"gc.auto", "0"},                // leave nothing running in the background
		{"core.quotePath", "false"},
		{"advice.addEmbeddedRepo", "false"},
		{"submodule.recurse", "false"},
		{"credential.interactive", "false"}, // helpers must not open a sign-in window
		{"http.lowSpeedLimit", "1000"},      // give up on a stalled connection
		{"http.lowSpeedTime", "60"},
	}
	settings = append(settings, c.settings...)
	var secrets []string
	if c.token != "" {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + c.token))
		secrets = []string{c.token, basic}
		settings = append(settings,
			setting{"http." + tokenScope + ".extraHeader", "Authorization: Basic " + basic},
			// Git would repeat the header to wherever it is redirected.
			setting{"http.followRedirects", "false"},
			// The token is the credential to use; don't consult or fill a store.
			setting{"credential.helper", ""})
	}

	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(baseEnv(), c.env...)
	if c.gitDir != "" {
		// Naming the repo keeps git from looking for one in parent folders,
		// should an agent have deleted or broken this one.
		cmd.Env = append(cmd.Env, "GIT_DIR="+c.gitDir)
	}
	if c.workTree != "" {
		cmd.Env = append(cmd.Env, "GIT_WORK_TREE="+c.workTree)
	}
	cmd.Dir = cmp.Or(c.workTree, c.gitDir, "/")
	// Settings go through the environment, where other users can't see them.
	cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(settings)))
	for i, s := range settings {
		cmd.Env = append(cmd.Env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, s.key), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, s.value))
	}

	// A session of its own has no terminal, so nothing can prompt on it, and
	// git can be stopped together with its helpers.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = killDelay
	cmd.Stdin = strings.NewReader(c.stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err == nil {
		return strings.TrimSuffix(stdout.String(), "\n"), nil
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("git %s: %w", args[0], ctx.Err())
	}
	detail := strings.TrimSpace(stderr.String())
	for _, s := range secrets {
		detail = strings.ReplaceAll(detail, s, "***")
	}
	return "", &gitError{op: args[0], detail: detail, err: err}
}

// gitError is a failed git command. The detail is what git said about it, with
// secrets removed.
type gitError struct {
	op, detail string
	err        error
}

func (e *gitError) Error() string { return fmt.Sprintf("git %s: %v: %s", e.op, e.err, e.detail) }
func (e *gitError) Unwrap() error { return e.err }

// baseEnv is the server's environment without its credentials, without
// variables that point git at another repo, and without anything that could
// prompt or write requests to a log.
func baseEnv() []string {
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		if name == "GITHUB_TOKEN" || name == "GIT_CURL_VERBOSE" || strings.HasPrefix(name, "GIT_TRACE") {
			return true
		}
		// GIT_CONFIG_GLOBAL and GIT_CONFIG_SYSTEM choose the user's own
		// config files. Every other GIT_CONFIG variable injects settings.
		if strings.HasPrefix(name, "GIT_CONFIG") {
			return name != "GIT_CONFIG_GLOBAL" && name != "GIT_CONFIG_SYSTEM" && name != "GIT_CONFIG_NOSYSTEM"
		}
		return slices.Contains(repoEnv, name)
	})
	return append(env,
		// These can also be turned on in the user's config.
		"GIT_TRACE2=0", "GIT_TRACE2_EVENT=0", "GIT_TRACE2_PERF=0",
		"LC_ALL=C", // errors are recognized by their English text
		"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never",
		"GIT_ALLOW_PROTOCOL=https:ssh:file",
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_NO_REPLACE_OBJECTS=1",
	)
}

// repoEnv lists the variables that select a repo or parts of one, as printed by
// git rev-parse --local-env-vars.
var repoEnv = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_OBJECT_DIRECTORY", "GIT_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE",
	"GIT_GRAFT_FILE", "GIT_INDEX_FILE", "GIT_NO_REPLACE_OBJECTS", "GIT_REPLACE_REF_BASE", "GIT_PREFIX",
	"GIT_SHALLOW_FILE", "GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_CEILING_DIRECTORIES",
}

// remoteErrors maps what git and servers say to the errors above.
var remoteErrors = []struct {
	err     error
	phrases []string
}{
	{ErrRejected, []string{"non-fast-forward", "fetch first", "refusing to allow", "protected branch", "push declined", "exists; cannot create"}},
	{ErrAccess, []string{
		"could not read username", "could not read password", "authentication failed", "invalid username or password",
		"permission denied", "permission to", "error: 401", "error: 403", "host key verification failed", "access denied",
	}},
	{ErrNotFound, []string{
		"not found", "error: 404", "does not exist", "does not appear to be a git repository", "no such file or directory",
		"unable to update url base from redirection", "error: 301",
	}},
}

// classify adds the matching error to a failed command that used a remote.
func classify(err error) error {
	ge, ok := errors.AsType[*gitError](err)
	if !ok {
		return err
	}
	detail := strings.ToLower(ge.detail)
	for _, e := range remoteErrors {
		for _, p := range e.phrases {
			if strings.Contains(detail, p) {
				return fmt.Errorf("%w: %w", e.err, err)
			}
		}
	}
	return err
}
