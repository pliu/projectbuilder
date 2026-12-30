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
	repoName      = "repo"
	plannerName   = "planner"
	reviewPrefix  = "review-" // and the reviewer
	candidateName = "candidate"
	resetNote     = "reset-candidate"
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
		if !e.IsDir() || !safefile.IsPartial(e.Name()) {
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

// MarkReset notes that the candidate has changes to undo.
func (d Disk) MarkReset(p project.Project) error {
	root, err := safefile.OpenDir(d.ProjectDir(p))
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(resetNote); err == nil && info.IsDir() {
		return nil // an agent's, but it says the same
	}
	// A new file, since an agent could have put a link where a fixed name points.
	tmp := resetNote + "-" + project.NewID()
	if err = safefile.Create(root, tmp, nil); err == nil {
		err = root.Rename(tmp, resetNote)
	}
	if err != nil {
		root.Remove(tmp)
	}
	return err
}

// PendingReset reports whether the candidate has changes to undo. An abandoned build or one
// whose design was not saved can leave a note, but the next build starts with a new copy.
func (d Disk) PendingReset(p project.Project) (bool, error) {
	if !p.InCandidate() {
		return false, nil
	}
	root, err := open(d.ProjectDir(p))
	if err == nil {
		defer root.Close()
		_, err = root.Lstat(resetNote)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (d Disk) ClearReset(p project.Project) error {
	root, err := open(d.ProjectDir(p))
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(resetNote); err == nil && info.IsDir() {
		return root.Rename(resetNote, resetNote+"-"+project.NewID())
	}
	if err := root.Remove(resetNote); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
