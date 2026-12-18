package workspace

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

const (
	repoName    = "repo"
	plannerName = "planner"
)

// Checkouts gives startup cleanup the root and names of turn working directories.
func (d Disk) Checkouts() (string, []string) {
	return d.dir, []string{repoName, plannerName, "candidate"}
}

// PlannerDir holds a disposable checkout. Remove it through the same project root.
func (d Disk) PlannerDir(p project.Project) (string, func(), error) {
	root, err := open(d.ProjectDir(p))
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(root.Name(), plannerName), func() { defer root.Close(); root.RemoveAll(plannerName) }, nil
}

const resetNote = "reset-to"

func repoFolder(p project.Project) string {
	if p.Candidate() {
		return "candidate"
	}
	return repoName
}
func note(p project.Project) string {
	if p.Candidate() {
		return "reset-candidate"
	}
	return resetNote
}

// MarkReset writes the note.
func (d Disk) MarkReset(p project.Project, sha string) error {
	name := note(p)
	root, err := safefile.OpenDir(d.ProjectDir(p))
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(name); err == nil && info.IsDir() {
		return nil // an agent's, but it says the same
	}
	// A new file, since an agent could have put a link where a fixed name points.
	tmp := name + "-" + project.NewID()
	if err = safefile.Create(root, tmp, []byte(sha)); err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		root.Remove(tmp)
	}
	return err
}

func (d Disk) PendingReset(p project.Project) (bool, error) {
	root, err := open(d.ProjectDir(p))
	if err == nil {
		defer root.Close()
		_, err = root.Lstat(note(p))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (d Disk) ClearReset(p project.Project) error {
	return clearNote(d.ProjectDir(p), note(p))
}
func clearNote(dir, name string) error {
	root, err := open(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(name); err == nil && info.IsDir() {
		return root.Rename(name, name+"-"+project.NewID())
	}
	return root.Remove(name)
}
