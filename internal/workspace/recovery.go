package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

const (
	repoName       = "repo"
	plannerName    = "planner"
	reviewPrefix   = "review-" // and the reviewer
	candidateName  = "candidate"
	candidateReset = "reset-candidate"
	resetNote      = "reset-to"
)

// Checkouts gives startup cleanup the root and names of turn working directories.
func (d Disk) Checkouts(reviewers []string) (string, []string) {
	names := []string{repoName, plannerName, candidateName}
	for _, reviewer := range reviewers {
		names = append(names, reviewPrefix+reviewer)
	}
	return d.dir, names
}

// TurnDir gives concurrent build reviewers separate disposable checkouts.
func (d Disk) TurnDir(p project.Project, reviewer string) (string, func(keep bool), error) {
	name := plannerName
	if reviewer != "" {
		if !filepath.IsLocal(reviewer) || filepath.Base(reviewer) != reviewer || reviewer == "." {
			return "", nil, fs.ErrInvalid
		}
		name = reviewPrefix + reviewer
	}
	root, err := open(d.ProjectDir(p))
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(root.Name(), name), func(keep bool) {
		defer root.Close()
		if !keep {
			safefile.RemoveAll(root.Root, name)
		}
	}, nil
}

// DropTurnDirs removes the disposable checkouts of suspended turns.
func (d Disk) DropTurnDirs(p project.Project) error {
	root, err := open(d.ProjectDir(p))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	for _, e := range entries {
		if e.Name() == plannerName || strings.HasPrefix(e.Name(), reviewPrefix) {
			err = errors.Join(err, safefile.RemoveAll(root.Root, e.Name()))
		}
	}
	return err
}

// DropPartial removes what copies that were being made when the server was killed have
// left in the project folders. Nothing else may be working there. It keeps those with a
// previous folder, which can be the only copy.
func (d Disk) DropPartial() error {
	projects, err := os.ReadDir(d.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for _, p := range projects {
		if p.IsDir() {
			err = errors.Join(err, dropPartial(filepath.Join(d.dir, p.Name())))
		}
	}
	return err
}

func dropPartial(dir string) error {
	root, err := open(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	for _, e := range entries {
		if !e.IsDir() || !strings.Contains(e.Name(), safefile.PartialMark) && !strings.HasPrefix(e.Name(), stagingPrefix) {
			continue
		}
		if _, statErr := root.Lstat(e.Name() + "/old"); !errors.Is(statErr, fs.ErrNotExist) {
			err = errors.Join(err, statErr)
			continue
		}
		err = errors.Join(err, safefile.RemoveAll(root.Root, e.Name()))
	}
	return err
}

// AtCheckpoint verifies a disposable checkout's detached HEAD without
// following a replacement directory or Git metadata link.
func AtCheckpoint(dir, sha string) bool {
	root, err := safefile.OpenDir(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	head, err := safefile.Read(root, ".git/HEAD")
	return err == nil && sha != "" && strings.TrimSpace(string(head)) == sha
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
func (d Disk) MarkReset(p project.Project) error {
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
	if err = safefile.Create(root, tmp, nil); err == nil {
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

// AcceptedDir is the permanent checkout, including while a candidate is active.
func (w Disk) AcceptedDir(p project.Project) string {
	return filepath.Join(w.ProjectDir(p), repoName)
}

func (w Disk) CandidateDir(p project.Project) string {
	return filepath.Join(w.ProjectDir(p), candidateName)
}

func (w Disk) ClearCandidateReset(p project.Project) error {
	err := clearNote(w.ProjectDir(p), candidateReset)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
