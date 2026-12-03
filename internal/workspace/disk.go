package workspace

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/pliu/projectbuilder/internal/project"
)

// Disk is a Workspace on the local disk.
type Disk struct {
	dir string // holds one folder per project
}

var _ Workspace = Disk{}

// NewDisk returns a workspace that keeps projects in a data directory.
func NewDisk(dataDir string) Disk { return Disk{dir: filepath.Join(dataDir, "projects")} }

func (d Disk) projectDir(p project.Project) string { return filepath.Join(d.dir, p.DirName) }

// Create implements Workspace.
func (d Disk) Create(p project.Project) error {
	dir := d.projectDir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, dir := range []string{"design", "tasks", "runs"} {
		if err := f.noLinks(dir); err != nil {
			return err
		}
		if err := f.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// RepoDir implements Workspace.
func (d Disk) RepoDir(p project.Project) string { return filepath.Join(d.projectDir(p), "repo") }

// RunDir implements Workspace.
func (d Disk) RunDir(p project.Project, runID string) RunDir {
	return RunDir{project: d.projectDir(p), id: runID}
}

// NewRun implements Workspace.
func (d Disk) NewRun(p project.Project, runID, prompt string) (RunDir, error) {
	run := d.RunDir(p, runID)
	dir, err := run.path()
	if err != nil {
		return run, err
	}
	f, err := open(run.project)
	if err != nil {
		return run, err
	}
	defer f.Close()
	if err := f.noLinks(dir); err != nil {
		return run, err
	}
	for _, dir := range []string{dir, path.Join(dir, "output")} {
		if err := f.Mkdir(dir, 0o755); err != nil {
			return run, err
		}
	}
	if err := f.WriteFile(path.Join(dir, "log.txt"), nil, 0o644); err != nil {
		return run, err
	}
	return run, f.WriteFile(path.Join(dir, "prompt.md"), []byte(prompt), 0o644)
}

// OpenLog implements Workspace.
func (d Disk) OpenLog(p project.Project, runID string) (io.ReadSeekCloser, error) {
	return d.RunDir(p, runID).open("log.txt", os.O_RDONLY)
}

// ImportDesign implements Workspace.
func (d Disk) ImportDesign(p project.Project, run RunDir, revision int, files []string) error {
	return d.importFrom(p, run, files, designDir(revision))
}

// ImportTasks implements Workspace.
func (d Disk) ImportTasks(p project.Project, run RunDir, files []string) error {
	return d.importFrom(p, run, files, "tasks")
}

func (d Disk) importFrom(p project.Project, run RunDir, files []string, to string) error {
	dir, err := run.path()
	if err != nil {
		return err
	}
	if run.project != d.projectDir(p) {
		return fmt.Errorf("run %s belongs to another project", run.id)
	}
	f, err := open(run.project)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.copyDocuments(path.Join(dir, "output"), files, to)
}

// PublishDesign implements Workspace.
func (d Disk) PublishDesign(p project.Project, revision int) error {
	f, err := open(d.projectDir(p))
	if err != nil {
		return err
	}
	defer f.Close()
	from := designDir(revision)
	var files []string
	err = fs.WalkDir(f.FS(), from, func(name string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			files = append(files, strings.TrimPrefix(name, from+"/"))
		}
		return err
	})
	if err != nil {
		return err
	}
	return f.copyDocuments(from, files, path.Join("repo", p.DocsDir()))
}

// ReadDesign implements Workspace.
func (d Disk) ReadDesign(p project.Project, revision int, name string) ([]byte, error) {
	return d.read(p, designDir(revision), name)
}

// ReadTask implements Workspace.
func (d Disk) ReadTask(p project.Project, name string) ([]byte, error) {
	return d.read(p, "tasks", name)
}

func (d Disk) read(p project.Project, dir, name string) ([]byte, error) {
	f, err := open(d.projectDir(p))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.document(dir, name)
}

// copyDocuments replaces a folder with the named documents from another one.
// Everything is read and checked first.
func (f folder) copyDocuments(from string, files []string, to string) error {
	if len(files) == 0 {
		return fmt.Errorf("%w: there are no documents", ErrInvalidFile)
	}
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
		contents[i], err = f.document(from, name)
		if err != nil && !errors.Is(err, ErrInvalidFile) {
			err = fmt.Errorf("%w: %w", ErrInvalidFile, err) // missing or unreadable
		}
		problems = append(problems, err)
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}
	// Build the folder elsewhere and swap it in when it is complete.
	staging := "staging-" + project.NewID()
	if err := f.Mkdir(staging, 0o755); err != nil {
		return err
	}
	remove := true
	defer func() {
		if remove {
			f.RemoveAll(staging) // if this fails, it is in nobody's way
		}
	}()
	built, old := path.Join(staging, "new"), path.Join(staging, "old")
	for i, name := range files {
		target := path.Join(built, name)
		if err := f.MkdirAll(path.Dir(target), 0o755); err != nil {
			return err
		}
		file, err := f.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: the disk treats %q and another name as the same file", ErrInvalidFile, name)
		}
		if err != nil {
			return err
		}
		_, err = file.Write(contents[i])
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
	if err := f.noLinks(to); err != nil {
		return err
	}
	if err := f.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	if err := f.Rename(to, old); errors.Is(err, fs.ErrNotExist) {
		return f.Rename(built, to)
	} else if err != nil {
		return err
	}
	if err := f.Rename(built, to); err != nil {
		if f.Rename(old, to) != nil {
			remove = false
			return fmt.Errorf("%w; the previous files are now in %s", err, old)
		}
		return err
	}
	return nil
}

func designDir(revision int) string { return fmt.Sprintf("design/rev-%03d", revision) }

// folder is a project's folder. Paths are relative to it and use slashes.
//
// Its checks for links are separate from the operations they protect, so nothing
// may be changing the folder meanwhile: turns end before their files are used.
// Whatever happens, os.Root keeps operations inside the folder.
type folder struct{ *os.Root }

// open gives access to a project's folder and nothing outside it.
func open(dir string) (folder, error) {
	if info, err := os.Lstat(dir); err != nil {
		return folder{}, err
	} else if !info.IsDir() {
		return folder{}, fmt.Errorf("%s is not a folder", dir)
	}
	root, err := os.OpenRoot(dir)
	return folder{root}, err
}

// document reads one Markdown file below dir.
func (f folder) document(dir, name string) ([]byte, error) {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") || path.Ext(name) != ".md" {
		return nil, fmt.Errorf("%w: %q is not a relative path to a .md file", ErrInvalidFile, name)
	}
	file, err := f.openRegular(path.Join(dir, name), os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, MaxFileSize+1))
	if err == nil && len(b) > MaxFileSize {
		return nil, fmt.Errorf("%w: %q is larger than 1 MB", ErrInvalidFile, name)
	}
	return b, err
}

// openRegular opens an existing file that is neither a link nor a device.
func (f folder) openRegular(name string, flag int) (*os.File, error) {
	if err := f.noLinks(name); err != nil {
		return nil, err
	}
	// Without O_NONBLOCK, opening a named pipe would wait for its other end.
	file, err := f.OpenFile(name, flag|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ENOTDIR) {
		err = fmt.Errorf("%q: %w", name, fs.ErrNotExist)
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: %q is not a regular file", ErrInvalidFile, name)
	}
	if err == nil && info.Sys().(*syscall.Stat_t).Nlink > 1 {
		err = fmt.Errorf("%w: %q is a hard link", ErrInvalidFile, name)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// noLinks checks that no part of a path is a symbolic link. Links that leave the
// folder are blocked anyway; others would change a different part of the project
// than the path says. The end of the path need not exist.
func (f folder) noLinks(name string) error {
	for i := range len(name) + 1 {
		if i < len(name) && name[i] != '/' {
			continue
		}
		info, err := f.Lstat(name[:i])
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q is a link", ErrInvalidFile, name[:i])
		}
	}
	return nil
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
	return f.openRegular(path.Join(dir, name), flag)
}
