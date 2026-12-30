package subprocess

import (
	"os"
	"os/exec"
	"slices"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("TEST_ROLE") == "leftover" {
		time.Sleep(time.Minute)
		return
	}
	os.Exit(m.Run())
}

func TestUnrelatedProcessesAreLeft(t *testing.T) {
	s := search{marker: marker(t.TempDir())}
	grp := syscall.Getpgrp() + 123
	targets := s.look([]process{{123401, 1, grp, "grep " + s.marker + " log.txt"}, {123402, 1, grp, "editor report.txt"}, {123403, 123402, grp + 5, "worker"}})
	if len(targets) > 0 {
		t.Errorf("unrelated processes selected %v", targets)
	}
}

func TestMarkerInArgumentIsIgnored(t *testing.T) {
	s := search{marker: marker(t.TempDir())}
	cmd := exec.Command(os.Args[0], s.marker+"todo-app-12345678/candidate/fe2f344a-a944-4c22-8d50-ab9b987130f2")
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

func TestStartupMarker(t *testing.T) {
	s := search{marker: marker(t.TempDir())}
	const id = "fe2f344a-a944-4c22-8d50-ab9b987130f2"
	for _, folder := range []string{"project/candidate/", "project/planner/"} {
		env := []byte("OTHER=1\x00" + s.marker + folder + id + "\x00PATH=/bin\x00")
		if !s.owns(turnEntry(env)) {
			t.Errorf("missed %s", folder)
		}
	}
	for _, suffix := range []string{"project/candidate/not-a-turn", "../candidate/" + id, "project/subdir/candidate/" + id, "project/candidate/" + id + " trailing"} {
		if s.owns(s.marker + suffix) {
			t.Errorf("accepted %q", suffix)
		}
	}
	if s.owns(turnEntry([]byte("OTHER=" + s.marker + "project/candidate/" + id))) {
		t.Error("marker in another variable")
	}
}
