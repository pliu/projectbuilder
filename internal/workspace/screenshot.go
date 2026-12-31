package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"io/fs"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

// ImportScreenshot validates the check output before assigning a permanent name.
func (d Disk) ImportScreenshot(p project.Project, dir, name string) (string, error) {
	src, err := safefile.OpenDir(dir)
	if err != nil {
		return "", err
	}
	defer src.Close()
	data, err := safefile.Read(src, name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > 8192 || cfg.Height > 8192 {
		return "", fmt.Errorf("%w: the screenshot must be a PNG up to 8192 pixels per side", ErrInvalidFile)
	}
	dst, err := safefile.OpenDir(d.ProjectDir(p))
	if err != nil {
		return "", err
	}
	defer dst.Close()
	saved := "check-" + project.NewID() + ".png"
	return saved, safefile.Create(dst, saved, data)
}

// ReadScreenshot serves only files referenced by this project's measurements.
func (d Disk) ReadScreenshot(p project.Project, name string) ([]byte, error) {
	if name == "" {
		return nil, fs.ErrNotExist
	}
	for _, c := range p.Work.Batches {
		if (c.Before != nil && c.Before.Screenshot == name) || (c.After != nil && c.After.Screenshot == name) {
			root, err := safefile.OpenDir(d.ProjectDir(p))
			if err != nil {
				return nil, err
			}
			defer root.Close()
			return safefile.Read(root, name)
		}
	}
	return nil, fs.ErrNotExist
}
