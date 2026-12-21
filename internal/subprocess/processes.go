package subprocess

import (
	"bytes"
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
)

// turnMarker is a variable in the environment of everything that a turn starts. Agents
// run commands in process groups and sessions of their own, so stopping the agent's
// group is not enough. The value starts with the folder that the agent works in.
const turnMarker = "PROJECTBUILDER_TURN"

// marker returns the start of the variable for turns in a folder or below it.
func marker(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return turnMarker + "=" + dir + "/"
}

// StopLeftovers stops what a server that was killed has left running in the projects
// below a folder. None of their turns may be running.
func StopLeftovers(projects string, checkouts []string) {
	s := search{marker: marker(projects), checkouts: checkouts}
	s.stop()
}

// watchInterval is how often the processes of a running turn are listed, which takes about
// 30 ms.
const watchInterval = 2 * time.Second

type process struct {
	pid, parent, group int
	turn               string // exact environment entry, if visible
}

// processes lists what is running. macOS doesn't show the environment of its own
// programs, such as sh and sleep.
func processes() []process {
	out, err := exec.Command("ps", "axeww", "-o", "pid=,ppid=,pgid=,stat=,command=").Output()
	if err != nil {
		return nil
	}
	var all []process
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) < 5 || strings.HasPrefix(f[3], "Z") {
			continue
		}
		p := process{}
		var errs [3]error
		p.pid, errs[0] = strconv.Atoi(f[0])
		p.parent, errs[1] = strconv.Atoi(f[1])
		p.group, errs[2] = strconv.Atoi(f[2])
		if errs == [3]error{} {
			// ps combines arguments and environment. Only use that text as
			// a cheap filter before reading the environment separately.
			if strings.Contains(line, turnMarker+"=") {
				p.turn = turnEntry(processEnvironment(p.pid))
			}
			all = append(all, p)
		}
	}
	return all
}

func turnEntry(env []byte) string {
	for entry := range bytes.SplitSeq(env, []byte{0}) {
		if bytes.HasPrefix(entry, []byte(turnMarker+"=")) {
			return string(entry)
		}
	}
	return ""
}

// A running turn has an exact marker. At startup the marker is a
// directory prefix, followed by a working directory and a turn UUID.
func (s *search) owns(entry string) bool {
	if entry == "" || s.marker == "" {
		return false
	}
	if !strings.HasSuffix(s.marker, "/") {
		return entry == s.marker
	}
	rest, ok := strings.CutPrefix(entry, s.marker)
	parts := strings.Split(rest, "/")
	return ok && filepath.IsLocal(rest) && filepath.Clean(rest) == rest && len(parts) == 3 &&
		slices.Contains(s.checkouts, parts[1]) && len(parts[2]) == 36 && uuid.Validate(parts[2]) == nil
}

// search finds the processes of a turn.
type search struct {
	checkouts []string
	marker    string
	mu        sync.Mutex
	groups    []int // of the turn's processes when they were last seen
}

// add tells it about a group of the turn.
func (s *search) add(group int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groups = append(s.groups, group)
}

// watch looks regularly until the context ends. What has a clean environment and a
// session of its own can only be found while its parent is running.
func (s *search) watch(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(watchInterval):
			s.look(processes())
		}
	}
}

// look returns the processes that have the marker or are in a group of the turn, with
// their descendants and everything in the same groups. It remembers the groups that
// still exist, since the number of one that has ended can be used again.
func (s *search) look(all []process) []int {
	if len(all) == 0 {
		return nil // they can't be listed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	self, own := os.Getpid(), syscall.Getpgrp()
	found, groups := map[int]bool{}, map[int]bool{}
	for before := -1; before < len(found); {
		before = len(found)
		for _, p := range all {
			if p.pid == self || p.pid <= 1 || found[p.pid] {
				continue
			}
			if found[p.parent] || groups[p.group] || slices.Contains(s.groups, p.group) || s.owns(p.turn) {
				found[p.pid] = true
				if p.group != own {
					groups[p.group] = true
				}
			}
		}
	}
	s.groups = slices.Collect(maps.Keys(groups))
	return slices.Collect(maps.Keys(found))
}

// stop kills the processes of the turn. It looks again until there are none, because
// they can start others meanwhile.
func (s *search) stop() {
	for range 20 {
		found := s.look(processes())
		if len(found) == 0 {
			return
		}
		for _, pid := range found {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
