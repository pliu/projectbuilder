// Package workspace owns the project folders. File names in them come from
// agents and URLs, so every access is confined to the project's own folder and
// refuses links.
package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

// ErrInvalidFile means that a document's name or the file itself is not
// acceptable. After an agent turn, the agent can correct it.
var ErrInvalidFile = safefile.ErrInvalid

// tasksDir holds the task documents, within the project folder.
const tasksDir = "tasks"

// The first build uses the base directory name.
// Later builds replace only their own task files and frozen design.
func buildDir(dir string, build int) string {
	if build == 1 {
		return dir
	}
	return fmt.Sprintf("%s-%03d", dir, build)
}

// DesignDir is where agents find a design revision.
func (w Disk) DesignDir(p project.Project, revision int) string {
	return filepath.Join(w.ProjectDir(p), designDir(revision))
}

// TaskFile is where agents find a task's document.
func (w Disk) TaskFile(p project.Project, build int, path string) string {
	return filepath.Join(w.ProjectDir(p), buildDir(tasksDir, build), path)
}

// ResetFile is where the engine notes that the repo must be reset.
func (w Disk) ResetFile(p project.Project) string {
	return filepath.Join(w.ProjectDir(p), checkoutFor(p).reset)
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
