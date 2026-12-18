package engine

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"strings"
	"testing"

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
