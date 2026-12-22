package workspace

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

const (
	repoName       = "repo"
	plannerName    = "planner"
	candidateName  = "candidate"
	candidateReset = "reset-candidate"
	resetNote      = "reset-to"
)

// Checkouts gives startup cleanup the root and names of turn working directories.
func (d Disk) Checkouts() (string, []string) {
	return d.dir, []string{repoName, plannerName, candidateName, "review-claude", "review-codex", "review-agy"}
}

// TurnDir gives concurrent build reviewers separate disposable checkouts.
func (d Disk) TurnDir(p project.Project, reviewer string) (string, func(), error) {
	name := plannerName
	switch reviewer {
	case "":
	case "claude", "codex", "agy":
		name = "review-" + reviewer
	default:
		return "", nil, fs.ErrInvalid
	}
	root, err := open(d.ProjectDir(p))
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(root.Name(), name), func() { defer root.Close(); root.RemoveAll(name) }, nil
}

// The repo and reset marker must always belong to the same checkout.
type checkout struct{ folder, reset string }

func checkoutFor(p project.Project) checkout {
	if p.Candidate() {
		return checkout{candidateName, candidateReset}
	}
	return checkout{repoName, resetNote}
}

// MarkReset writes the note.
func (d Disk) MarkReset(p project.Project, sha string) error {
	name := checkoutFor(p).reset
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
		_, err = root.Lstat(checkoutFor(p).reset)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (d Disk) ClearReset(p project.Project) error {
	return clearNote(d.ProjectDir(p), checkoutFor(p).reset)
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
