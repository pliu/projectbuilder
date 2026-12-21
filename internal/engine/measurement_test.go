package engine

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestImprovementCheckArtifacts(t *testing.T) {
	b := newBench(t)
	p := project.Project{DirName: "sample", Slug: "sample", Improvement: &project.Improvement{Stage: "prepare", Cycles: []project.Cycle{{Number: 1}}}}
	if err := b.workspace.Create(p); err != nil {
		t.Fatal(err)
	}
	sha, err := gitops.Init(t.Context(), b.workspace.RepoDir(p))
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var check strings.Builder
	check.WriteString("printf '")
	for _, v := range data.Bytes() {
		fmt.Fprintf(&check, "\\%03o", v)
	}
	check.WriteString("' > \"$PB_SCREENSHOT\"; printf '%10000s' x; exit 7")
	p.Improvement.Current().Settings.Check = check.String()
	a := action{Engine: b.engine, snapshot: project.Snapshot{Project: p}}
	m, err := a.measure(t.Context(), sha)
	if err != nil {
		t.Fatal(err)
	}
	if m.Exit != 7 || len(m.Log) != 8192 || m.Screenshot == "" {
		t.Fatalf("check exit %d, log bytes %d, image %q", m.Exit, len(m.Log), m.Screenshot)
	}
	if _, err := b.workspace.ReadScreenshot(p, m.Screenshot); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("unreferenced screenshot visible", err)
	}
	p.Improvement.Current().Before = m
	got, err := b.workspace.ReadScreenshot(p, m.Screenshot)
	if err != nil || !bytes.Equal(got, data.Bytes()) {
		t.Fatal("screenshot lost", err)
	}
}

func TestFailedCheckKeepsExitWithInvalidScreenshot(t *testing.T) {
	b := newBench(t)
	p := project.Project{DirName: "sample", Slug: "sample", Improvement: &project.Improvement{Stage: project.ImprovementPrepare, Cycles: []project.Cycle{{Number: 1}}}}
	if err := b.workspace.Create(p); err != nil {
		t.Fatal(err)
	}
	sha, err := gitops.Init(t.Context(), b.workspace.RepoDir(p))
	if err != nil {
		t.Fatal(err)
	}
	a := action{Engine: b.engine, snapshot: project.Snapshot{Project: p}}
	for _, write := range []string{"printf bad", "printf '%1100000s' x"} {
		p.Improvement.Current().Settings.Check = write + ` > "$PB_SCREENSHOT"; printf '%9000s' x; exit 7`
		m, err := a.measure(t.Context(), sha)
		if err != nil || m.Exit != 7 || m.Screenshot != "" || !strings.Contains(m.Log, "Screenshot unavailable") || len(m.Log) > checkLogLimit {
			t.Fatalf("lost failed check: %+v %v", m, err)
		}
	}
	p.Improvement.Current().Settings.Check = `printf bad > "$PB_SCREENSHOT"`
	if _, err := a.measure(t.Context(), sha); err == nil {
		t.Fatal("invalid evidence treated as success")
	}
}
func TestCheckStopsBackgroundHelper(t *testing.T) {
	b := newSerialBench(t)
	marker := filepath.Join(t.TempDir(), "survived")
	t.Setenv("PB_HELPER_MARKER", marker)
	p := project.Project{DirName: "sample", Slug: "sample", Improvement: &project.Improvement{Stage: project.ImprovementPrepare, Cycles: []project.Cycle{{Number: 1}}}}
	p.Improvement.Current().Settings.Check = `(sleep 2; echo survived > "$PB_HELPER_MARKER") & echo ok`
	if err := b.workspace.Create(p); err != nil {
		t.Fatal(err)
	}
	sha, err := gitops.Init(t.Context(), b.workspace.RepoDir(p))
	if err != nil {
		t.Fatal(err)
	}
	a := action{Engine: b.engine, snapshot: project.Snapshot{Project: p}}
	m, err := a.measure(t.Context(), sha)
	if err != nil || m == nil || m.Exit != 0 {
		t.Errorf("shell succeeded but measure returned %v, %v", m, err)
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Error("background helper survived command completion")
	}
}
