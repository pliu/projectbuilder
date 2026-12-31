package hosting

import (
	"errors"
	"net/http"
	"testing"
)

func TestReconcileFollowup(t *testing.T) {
	f := newFake(t)
	f.addPR("me/x", pr.Head, false)
	f.prs[0]["body"] = "My notes\nFirst build"
	f.prs[0]["title"] = "Edited by hand"
	next := pr
	next.PreviousTitle, next.PreviousBody = "First title", "First build"
	next.Draft, next.Body = true, "Follow-up with unresolved defects"
	for range 2 {
		if _, err := f.OpenPR(t.Context(), repo, next); err != nil {
			t.Fatal(err)
		}
		if got := f.prs[0]; got["draft"] != true || got["body"] != "My notes\n"+next.Body || got["title"] != "Edited by hand" {
			t.Fatal(got)
		}
	}
	if len(f.requests) != 6 {
		t.Fatal(f.requests)
	}
	next.Draft = false
	if _, err := f.OpenPR(t.Context(), repo, next); err != nil || f.prs[0]["draft"] != true {
		t.Fatal(err, f.prs)
	}
}

func TestTargetPreflightAndRetarget(t *testing.T) {
	f := newFake(t)
	f.addPR("me/x", pr.Head, false)
	if err := f.CheckTarget(t.Context(), repo, pr.Head, pr.Base); err != nil {
		t.Fatal(err)
	}
	f.prs[0]["base"] = map[string]any{"ref": "other"}
	if err := f.CheckTarget(t.Context(), repo, pr.Head, pr.Base); !errors.Is(err, ErrRejected) {
		t.Fatal(err)
	}
	if u, err := f.OpenPR(t.Context(), repo, pr); !errors.Is(err, ErrRejected) || u != "" || f.created != 0 {
		t.Fatalf("reused or opened %q: %v", u, err)
	}
}

func TestReportDraftFailure(t *testing.T) {
	f := newFake(t)
	f.addPR("me/x", pr.Head, false)
	f.handlers["POST /graphql"] = answer(http.StatusOK, map[string]any{"errors": []any{map[string]string{"message": "refused"}}})
	next := pr
	next.Draft = true
	if _, err := f.OpenPR(t.Context(), repo, next); !errors.Is(err, ErrRejected) {
		t.Fatal(err)
	}
}

func TestSummaryReplacement(t *testing.T) {
	for _, tc := range []struct{ previous, body, old, want string }{
		{"summary\ndefects", "summary", "note\nsummary\ndefects", "note\nsummary"},
		{"summary", "summary\ndefects", "note\nsummary", "note\nsummary\ndefects"},
		{"summary", "updated", "new summary by hand", "updated\n\n---\n\nnew summary by hand"},
		{"summary", "updated", "manual summary\nsummary\nmore", "manual summary\nupdated\nmore"},
		{"summary\ndefects", "updated", "summary\r\ndefects\r\nnote", "updated\nnote"},
		{"summary\n", "updated\n", "summary\nnote", "updated\nnote"},
	} {
		p := PullRequest{PreviousBody: tc.previous, Body: tc.body}
		got := p.updatedBody(tc.old)
		if got != tc.want || p.updatedBody(got) != got {
			t.Errorf("update %q => %q => %q, want %q", tc.old, got, p.updatedBody(got), tc.want)
		}
	}
}

func TestExistingPRWithoutDraftSupport(t *testing.T) {
	f := newFake(t)
	f.addPR("me/x", pr.Head, false)
	f.handlers["POST /graphql"] = answer(http.StatusOK, map[string]any{"errors": []any{map[string]string{"message": "Draft pull requests are not supported in this repository"}}})
	next := pr
	next.Draft, next.Body, next.PreviousBody = true, "Open defects", pr.Body
	if _, err := f.OpenPR(t.Context(), repo, next); err != nil || f.prs[0]["body"] != next.Body {
		t.Fatal(err, f.prs)
	}
}

// A delivery can update the pull request and fail before that is recorded. The owner may then
// publish the build together with later ones.
func TestAttemptedSummaryIsReplaced(t *testing.T) {
	p := PullRequest{PreviousBody: "first", AttemptedBodies: []string{"second\nthird", "second"}, Body: "second\nthird\nfourth"}
	for old, want := range map[string]string{
		"second\nnote": p.Body + "\nnote", "second\nthird\nnote": p.Body + "\nnote", "first\nnote": p.Body + "\nnote", "": p.Body,
	} {
		if got := p.updatedBody(old); got != want || p.updatedBody(got) != got {
			t.Errorf("update %q => %q => %q", old, got, p.updatedBody(got))
		}
	}
}
