package hosting

import (
	"errors"
	"testing"
)

func TestRejectMismatchedPRBase(t *testing.T) {
	f := newFake(t)
	f.addPR("me/x", pr.Head, false)
	f.prs[0]["base"] = map[string]any{"ref": "other"}
	u, err := f.OpenPR(t.Context(), repo, pr)
	if !errors.Is(err, ErrRejected) || u != "" || f.created != 0 {
		t.Errorf("reused PR to other instead of %s: %s", pr.Base, u)
	}
}
