package cli

import (
	"os"
	"os/exec"
	"slices"
	"syscall"
	"testing"
	"time"
)

func TestAuditCleanup(t *testing.T) {
	s := search{marker: marker(t.TempDir()), checkouts: []string{"repo", "planner"}}
	grp := syscall.Getpgrp() + 123
	targets := s.look([]process{{123401, 1, grp, "grep " + s.marker + " log.txt"}, {123402, 1, grp, "editor report.txt"}, {123403, 123402, grp + 5, "worker"}})
	if len(targets) > 0 {
		t.Errorf("unrelated processes selected %v", targets)
	}
}

func TestAuditActualArgs(t *testing.T) {
	s := search{marker: marker(t.TempDir()), checkouts: []string{"repo", "planner"}}
	cmd := exec.Command(os.Args[0], s.marker+"todo-app-12345678/repo/fe2f344a-a944-4c22-8d50-ab9b987130f2")
	cmd.Env = append(os.Environ(), "TEST_ROLE=leftover")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	time.Sleep(100 * time.Millisecond)
	all := processes()
	if len(all) == 0 {
		t.Skip("no ps")
	}
	if slices.Contains(s.look(all), cmd.Process.Pid) {
		t.Error("real unrelated helper matched solely by argument")
	}
}

func TestAuditClock(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 25, 0, 25, 0, 0, time.UTC).In(zone)
	if got := NextClock("15:04", "02:30", now); got.Sub(now) != 5*time.Minute {
		t.Errorf("at %s, got %s, wait %s", now, got, got.Sub(now))
	}
}

func TestStartupMarker(t *testing.T) {
	s := search{marker: marker(t.TempDir()), checkouts: []string{"repo", "planner"}}
	const id = "fe2f344a-a944-4c22-8d50-ab9b987130f2"
	for _, folder := range []string{"project/repo/", "project/planner/"} {
		env := []byte("OTHER=1\x00" + s.marker + folder + id + "\x00PATH=/bin\x00")
		if !s.owns(turnEntry(env)) {
			t.Errorf("missed %s", folder)
		}
	}
	for _, suffix := range []string{"project/repo/not-a-turn", "../repo/" + id, "project/subdir/repo/" + id, "project/repo/" + id + " trailing"} {
		if s.owns(s.marker + suffix) {
			t.Errorf("accepted %q", suffix)
		}
	}
	if s.owns(turnEntry([]byte("OTHER=" + s.marker + "project/repo/" + id))) {
		t.Error("marker in another variable")
	}
}
