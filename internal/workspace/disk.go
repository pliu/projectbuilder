// Package workspace owns the project folders. File names in them come from
// agents and URLs, so every access is confined to the project's own folder and
// refuses links.
package workspace

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

// ErrInvalidFile means that a document's name or the file itself is not
// acceptable. After an agent turn, the agent can correct it.
var ErrInvalidFile = safefile.ErrInvalid

// tasksDir holds the task documents, within the project folder.
const tasksDir = "tasks"

// Disk holds the project folders on the local disk.
type Disk struct {
	dir string // holds one folder per project
}

// NewDisk returns a workspace that keeps projects in a data directory.
func NewDisk(dataDir string) Disk { return Disk{dir: filepath.Join(dataDir, "projects")} }

// Projects is the folder that holds the project folders.
func (d Disk) Projects() string { return d.dir }

func (d Disk) ProjectDir(p project.Project) string { return filepath.Join(d.dir, p.DirName) }

func (d Disk) Create(p project.Project) error {
	dir := d.ProjectDir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, dir := range []string{"design", buildDir(tasksDir, 1), "runs"} {
		if err := safefile.NoLinks(f.Root, dir); err != nil {
			return err
		}
		if err := f.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// RepoDir is the human's checkout of what they have accepted. No agent works in it, and only
// a finished build or a sync changes it.
func (d Disk) RepoDir(p project.Project) string {
	return filepath.Join(d.ProjectDir(p), repoName)
}

// CandidateDir is the checkout that a build works in, until its result is promoted to the repo.
func (d Disk) CandidateDir(p project.Project) string {
	return filepath.Join(d.ProjectDir(p), candidateName)
}

// SavedDir is the checkout with the project's saved commit.
func (d Disk) SavedDir(p project.Project) string {
	if p.InCandidate() {
		return d.CandidateDir(p)
	}
	return d.RepoDir(p)
}

func (d Disk) RunDir(p project.Project, runID string) RunDir {
	return RunDir{project: d.ProjectDir(p), id: runID}
}

// NewRun creates the folder of an attempt, with its prompt and an empty log. An
// attempt that resumes a suspended turn has no output folder of its own.
func (d Disk) NewRun(p project.Project, r project.Run, prompt string) (RunDir, error) {
	run := d.RunDir(p, r.ID)
	dir, err := run.path()
	if err != nil {
		return run, err
	}
	f, err := open(run.project)
	if err != nil {
		return run, err
	}
	defer f.Close()
	if err := safefile.NoLinks(f.Root, dir); err != nil {
		return run, err
	}
	if err := f.Mkdir(dir, 0o755); err != nil {
		return run, err
	}
	if r.OutputRunID == r.ID {
		if err := f.Mkdir(path.Join(dir, "output"), 0o755); err != nil {
			return run, err
		}
	}
	if err := f.WriteFile(path.Join(dir, "log.txt"), nil, 0o644); err != nil {
		return run, err
	}
	return run, f.WriteFile(path.Join(dir, "prompt.md"), []byte(prompt), 0o644)
}

func (d Disk) OpenLog(p project.Project, runID string) (io.ReadSeekCloser, error) {
	return d.RunDir(p, runID).open("log.txt", os.O_RDONLY)
}

func (d Disk) ImportDesign(p project.Project, output OutputFiles, revision int, files []string) error {
	return d.importFrom(p, output, files, designDir(revision))
}

func (d Disk) ImportTasks(p project.Project, output OutputFiles, build int, files []string) error {
	return d.importFrom(p, output, files, buildDir(tasksDir, build))
}

func (d Disk) importFrom(p project.Project, output OutputFiles, files []string, to string) error {
	run := output.run
	_, err := run.path()
	if err != nil {
		return err
	}
	if run.project != d.ProjectDir(p) {
		return fmt.Errorf("run %s belongs to another project", run.id)
	}
	f, err := open(run.project)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.copyDocuments(output.document, files, to, nil)
}

// Each digest includes the path, so the ordered list binds approval to
// both the names and the bytes. NUL is forbidden in paths.
func DocumentHash(name string, b []byte) string {
	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write(b)
	return fmt.Sprintf("%x", h.Sum(nil))
}

const approvedDir = "design/approved"

func revisionDir(r project.DesignRevision) string {
	if r.Decision == project.DecisionApproved {
		return buildDir(approvedDir, r.Number)
	}
	return designDir(r.Number)
}

func (d Disk) SaveApproval(p project.Project, r project.DesignRevision) error {
	if len(r.Hashes) != len(r.Documents) || len(r.Hashes) == 0 {
		return fmt.Errorf("%w: reopen the design to review its current documents", project.ErrConflict)
	}
	return d.copyRevision(p, r, designDir(r.Number), buildDir(approvedDir, r.Number))
}

// ErrFrozen identifies a permanent mismatch in an already approved copy.
var ErrFrozen = errors.New("the frozen design changed")

// PublishDesign copies the frozen documents of an approved revision into the candidate.
func (d Disk) PublishDesign(p project.Project, r project.DesignRevision) error {
	if r.Decision != project.DecisionApproved || len(r.Hashes) != len(r.Documents) {
		return fmt.Errorf("%w: revision %d has no approval", ErrFrozen, r.Number)
	}
	err := d.copyRevision(p, r, revisionDir(r), path.Join(candidateName, p.DocsDir()))
	if errors.Is(err, project.ErrConflict) {
		return fmt.Errorf("%w: %w", ErrFrozen, err)
	}
	return err
}

func (d Disk) copyRevision(p project.Project, r project.DesignRevision, from, to string) error {
	f, err := open(d.ProjectDir(p))
	if err != nil {
		return err
	}
	defer f.Close()
	files := make([]string, len(r.Documents))
	for i, doc := range r.Documents {
		files[i] = doc.Path
	}
	return f.copyDocuments(func(name string) ([]byte, error) { return f.document(from, name) }, files, to, r.Hashes)
}

func (d Disk) ReadDesign(p project.Project, r project.DesignRevision, name string) ([]byte, error) {
	b, err := d.read(p, revisionDir(r), name)
	if err == nil && r.Decision == project.DecisionApproved {
		i := slices.IndexFunc(r.Documents, func(d project.Document) bool { return d.Path == name })
		if i < 0 || i >= len(r.Hashes) || r.Hashes[i] != DocumentHash(name, b) {
			return nil, fmt.Errorf("%w: approved document %q changed", ErrInvalidFile, name)
		}
	}
	return b, err
}

func (d Disk) ReadTask(p project.Project, build int, name string) ([]byte, error) {
	return d.read(p, buildDir(tasksDir, build), name)
}

func (d Disk) read(p project.Project, dir, name string) ([]byte, error) {
	f, err := open(d.ProjectDir(p))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.document(dir, name)
}

// copyDocuments replaces a folder with the named documents from another one.
// Everything is read and checked first.
func (f folder) copyDocuments(read func(string) ([]byte, error), files []string, to string, hashes []string) error {
	if len(files) == 0 {
		return fmt.Errorf("%w: there are no documents", ErrInvalidFile)
	}
	if len(hashes) > 0 && len(hashes) != len(files) {
		return fmt.Errorf("%w: the approved file list has changed", ErrInvalidFile)
	}
	var changed []string
	contents := make([][]byte, len(files))
	seen := map[string]bool{}
	var problems []error
	for i, name := range files {
		// Some disks ignore case, so two such names would be one file.
		key := strings.ToLower(name)
		if seen[key] {
			problems = append(problems, fmt.Errorf("%w: %q is listed twice", ErrInvalidFile, name))
			continue
		}
		seen[key] = true
		var err error
		contents[i], err = read(name)
		if len(hashes) > 0 && (err != nil || hashes[i] != DocumentHash(name, contents[i])) {
			changed = append(changed, name)
		}
		if err != nil && !errors.Is(err, ErrInvalidFile) {
			err = fmt.Errorf("%w: %w", ErrInvalidFile, err) // missing or unreadable
		}
		problems = append(problems, err)
	}
	if len(changed) > 0 {
		return fmt.Errorf("%w: review these changed or unreadable documents again: %s", project.ErrConflict, strings.Join(changed, ", "))
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}
	return safefile.Replace(f.Root, to, func(built string) error {
		for i, name := range files {
			target := path.Join(built, name)
			if err := f.MkdirAll(path.Dir(target), 0o755); err != nil {
				return err
			}
			if err := f.WriteFile(target, contents[i], 0o644); err != nil {
				return err
			}
		}
		// Names that differ only in case or accents can be the same file or folder, which
		// then has the spelling of the first.
		stored := map[string]bool{}
		err := fs.WalkDir(f.FS(), built, func(name string, _ fs.DirEntry, err error) error {
			stored[name] = true
			return err
		})
		if err != nil {
			return err
		}
		for _, name := range files {
			if !stored[path.Join(built, name)] {
				return fmt.Errorf("%w: the disk stores %q under another name; spell each file and folder in only one way", ErrInvalidFile, name)
			}
		}
		if err := safefile.NoLinks(f.Root, to); err != nil {
			return err
		}
		return f.MkdirAll(path.Dir(to), 0o755)
	})
}

func designDir(revision int) string { return fmt.Sprintf("design/rev-%03d", revision) }

// folder is a project's folder. Paths are relative to it and use slashes.
type folder struct{ *os.Root }

// open gives access to a project's folder and nothing outside it.
func open(dir string) (folder, error) {
	root, err := safefile.OpenDir(dir)
	return folder{root}, err
}

// document reads one Markdown file below dir.
func (f folder) document(dir, name string) ([]byte, error) {
	if err := safefile.CheckDocumentName(name); err != nil {
		return nil, err
	}
	return safefile.Read(f.Root, path.Join(dir, name))
}

// RunDir is the directory of one agent turn.
type RunDir struct{ project, id string }

// Output is the absolute path of the folder that the agent writes its result to.
func (r RunDir) Output() string { return filepath.Join(r.project, "runs", r.id, "output") }

// path returns the directory relative to the project. The id can come from a URL
// and must not name anything else.
func (r RunDir) path() (string, error) {
	if r.id == "" || r.id == "." || r.id == ".." || strings.ContainsAny(r.id, "/\\\x00") {
		return "", fmt.Errorf("%w: run id %q", ErrInvalidFile, r.id)
	}
	return "runs/" + r.id, nil
}

// HasOutput rejects missing folders and links before handing an existing path
// back to an agent. Individual result files are checked again on import.
func (r RunDir) HasOutput() bool {
	dir, err := r.path()
	if err != nil {
		return false
	}
	root, err := open(r.project)
	if err != nil {
		return false
	}
	defer root.Close()
	name := path.Join(dir, "output")
	if safefile.NoLinks(root.Root, name) != nil {
		return false
	}
	info, err := root.Lstat(name)
	return err == nil && info.IsDir()
}

// PromptFile is where an agent can read what it was sent.
func (r RunDir) PromptFile() string { return filepath.Join(r.project, "runs", r.id, "prompt.md") }

// Prompt returns the prompt saved by NewRun.
func (r RunDir) Prompt() ([]byte, error) {
	file, err := r.open("prompt.md", os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

// Log opens the run's log for adding to it.
func (r RunDir) Log() (io.WriteCloser, error) { return r.open("log.txt", os.O_WRONLY|os.O_APPEND) }

func (r RunDir) open(name string, flag int) (*os.File, error) {
	dir, err := r.path()
	if err != nil {
		return nil, err
	}
	f, err := open(r.project)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return safefile.Open(f.Root, path.Join(dir, name), flag)
}

// Each build owns its task files and frozen design.
func buildDir(dir string, build int) string {
	return fmt.Sprintf("%s-%03d", dir, build)
}

// DesignDir is where agents find a design revision.
func (d Disk) DesignDir(p project.Project, revision int) string {
	return filepath.Join(d.ProjectDir(p), designDir(revision))
}

// TaskFile is where agents find a task's document.
func (d Disk) TaskFile(p project.Project, build int, path string) string {
	return filepath.Join(d.ProjectDir(p), buildDir(tasksDir, build), path)
}
