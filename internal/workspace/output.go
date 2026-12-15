package workspace

import (
	"path"

	"github.com/pliu/projectbuilder/internal/safefile"
)

// OutputFiles keeps the exact contents read during validation for import.
// One turn uses it sequentially. Callers treat the returned bytes as read-only.
type OutputFiles struct {
	run       RunDir
	documents map[string][]byte
}

func (r RunDir) Files() OutputFiles {
	return OutputFiles{run: r, documents: make(map[string][]byte)}
}

func (o OutputFiles) Read(name string) ([]byte, error) {
	if name == "result.json" {
		return o.read(name)
	}
	return o.document(name)
}

func (o OutputFiles) document(name string) ([]byte, error) {
	if err := safefile.CheckDocumentName(name); err != nil {
		return nil, err
	}
	if b, ok := o.documents[name]; ok {
		return b, nil
	}
	b, err := o.read(name)
	if err == nil {
		o.documents[name] = b
	}
	return b, err
}

func (o OutputFiles) read(name string) ([]byte, error) {
	dir, err := o.run.path()
	if err != nil {
		return nil, err
	}
	root, err := safefile.OpenDir(o.run.project)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return safefile.Read(root, path.Join(dir, "output", name))
}
