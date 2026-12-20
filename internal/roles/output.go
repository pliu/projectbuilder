package roles

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"maps"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

// OutputError lists everything that is wrong with a turn's output, in words that
// the agent can act on.
type OutputError struct{ Problems []string }

const outputErrorIntro = "The output could not be used:\n\n"

func (e *OutputError) Error() string {
	var b strings.Builder
	b.WriteString(outputErrorIntro)
	for _, p := range e.Problems {
		b.WriteString("- " + markdown.OneLine(p) + "\n")
	}
	return b.String()
}

// outputProblems returns the list in a saved OutputError, or nothing for other
// errors.
func outputProblems(saved string) string {
	if list, ok := strings.CutPrefix(saved, outputErrorIntro); ok {
		return list
	}
	return ""
}

// ReadOutput validates the result and documents supplied by one agent turn.
// The caller completes Implemented with the checkpoint. An OutputError describes
// a problem the agent can correct.
func ReadOutput(a project.Action, s project.Snapshot, read func(string) ([]byte, error)) (project.Result, error) {
	o := &output{read: read}
	var result project.Result
	switch a.Kind {
	case project.EvaluateProduct:
		result = o.productReview()
	case project.InspectProduct, project.RankProposals, project.CheckScope, project.EvaluateCandidate:
		result = o.improvement(a.Kind, s.Project.Improvement.Current())
	case project.RunPlanner:
		result = o.plan(s)
	case project.DoBreakdown:
		result = o.breakdown()
	case project.DoImplement, project.DoReview:
		t, err := currentTask(a, s)
		if err != nil {
			return nil, err
		}
		if a.Kind == project.DoImplement {
			result = o.implement(s.FindingsToAddress(t))
		} else {
			result = o.review(t)
		}
	default:
		return nil, fmt.Errorf("%s has no output", a.Kind)
	}
	if len(o.problems) > 0 {
		return nil, &OutputError{Problems: o.problems}
	}
	return result, nil
}

// output collects the problems in one output directory.
type output struct {
	read     func(string) ([]byte, error)
	problems []string
}

func (o *output) problem(format string, args ...any) {
	o.problems = append(o.problems, fmt.Sprintf(format, args...))
}

// require reports a problem if a text is missing or blank, and returns it trimmed.
func (o *output) require(value, what string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		o.problem("%s must be a text that is not empty", what)
	}
	return value
}

// load reads result.json into v. If it returns false, there is nothing else to
// check.
func (o *output) load(v any) bool {
	b, err := o.read("result.json")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		o.problem("result.json does not exist in the output folder")
		return false
	case err != nil:
		o.problem("result.json can't be read: %v", err)
		return false
	case len(bytes.TrimSpace(b)) == 0:
		o.problem("result.json is empty")
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	content, err := o.parse(d)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = errors.New("it ends too early")
	}
	if err != nil {
		o.problem("result.json is not valid: %v", err)
		return false
	}
	if _, err := d.Token(); err != io.EOF {
		o.problem("result.json must contain nothing but one JSON object")
		return false
	}
	if _, ok := content.(map[string]any); !ok {
		o.problem("result.json must contain a JSON object")
		return false
	}
	before := len(o.problems)
	o.checkTypes(content, reflect.TypeOf(v), "")
	// Values of the wrong type are left out, so that the rest is still checked.
	if err := json.Unmarshal(b, v); err != nil && len(o.problems) == before {
		o.problem("result.json can't be used: %v", err)
	}
	return true
}

// parse reads the next JSON value. Unlike the standard functions, it reports
// repeated fields, since there is no telling which one is meant.
func (o *output) parse(d *json.Decoder) (any, error) {
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('['):
		list := []any{}
		for d.More() {
			v, err := o.parse(d)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err := d.Token()
		return list, err
	case json.Delim('{'):
		object, seen := map[string]any{}, map[string]bool{}
		for d.More() {
			token, err := d.Token()
			if err != nil {
				return nil, err
			}
			key := token.(string) // the decoder accepts nothing else here
			// Names that differ only in case are the same to the decoder.
			folded := strings.ToLower(strings.ToUpper(key))
			if seen[folded] {
				o.problem("the field %q appears twice in one object in result.json", key)
			}
			seen[folded] = true
			if object[key], err = o.parse(d); err != nil {
				return nil, err
			}
		}
		_, err := d.Token()
		return object, err
	default:
		return token, nil
	}
}

// checkTypes reports every value in result.json that does not fit the Go type it
// is meant for.
func (o *output) checkTypes(v any, t reflect.Type, where string) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if v == nil {
		return // the same as a missing value
	}
	want := ""
	switch t.Kind() {
	case reflect.String:
		if _, ok := v.(string); !ok {
			want = "a string"
		}
	case reflect.Int:
		n, _ := v.(json.Number)
		if _, err := strconv.Atoi(n.String()); err != nil {
			want = "a whole number"
		}
	case reflect.Slice:
		list, ok := v.([]any)
		if !ok {
			want = "a list"
		}
		for i, item := range list {
			o.checkTypes(item, t.Elem(), fmt.Sprintf("%s[%d]", where, i))
		}
	case reflect.Struct:
		object, ok := v.(map[string]any)
		if !ok {
			want = "an object"
		}
		for _, key := range slices.Sorted(maps.Keys(object)) {
			for f := range t.Fields() {
				name := cmp.Or(f.Tag.Get("json"), f.Name)
				if strings.EqualFold(name, key) {
					o.checkTypes(object[key], f.Type, strings.TrimPrefix(where+"."+key, "."))
				}
			}
		}
	}
	if want != "" {
		o.problem("%q in result.json must be %s", where, want)
	}
}

type documentJSON struct{ File, Title string }

type responseJSON struct {
	CommentID string `json:"comment_id"`
	FindingID string `json:"finding_id"`
	Action    project.ResponseAction
	Note      string
}

func (o *output) plan(s project.Snapshot) project.Result {
	var r struct {
		Kind      string
		Questions []struct {
			Text, Why string
			Options   []string
		}
		Summary   string
		Documents []documentJSON
		Responses []responseJSON
	}
	if !o.load(&r) {
		return nil
	}
	switch r.Kind {
	case "questions":
		if len(r.Questions) == 0 {
			o.problem(`"questions" needs at least one question; write a design if there is nothing to ask`)
		}
		var out project.QuestionsAsked
		for i, q := range r.Questions {
			asked := project.Question{Text: o.require(q.Text, fmt.Sprintf(`the "text" of question %d`, i+1)), Why: strings.TrimSpace(q.Why)}
			for _, option := range q.Options {
				if option = strings.TrimSpace(option); option != "" {
					asked.Options = append(asked.Options, option)
				}
			}
			out.Questions = append(out.Questions, asked)
		}
		return out
	case "design":
		out := project.DesignWritten{Summary: o.require(r.Summary, `"summary"`)}
		out.Documents = o.documents(r.Documents, `"documents"`, designSections)
		if !slices.ContainsFunc(out.Documents, func(d project.Document) bool { return d.Path == "overview.md" }) {
			o.problem(`"documents" must list overview.md`)
		}
		if !slices.ContainsFunc(out.Documents, func(d project.Document) bool { return isModule(d.Path) }) {
			o.problem(`"documents" must list at least one modules/<name>.md`)
		}
		var comments []string
		if s.Revision != nil && s.Revision.Number > s.Previous().Revision {
			for _, c := range s.Revision.Comments {
				comments = append(comments, c.ID)
			}
		}
		out.Responses = o.responses(r.Responses, "comment", comments, project.ResponseChanged, project.ResponseNotChanged)
		return out
	default:
		o.problem(`"kind" must be "questions" or "design", not %q`, r.Kind)
		return nil
	}
}

func isModule(file string) bool { return path.Dir(file) == "modules" }

func designSections(file string) []string {
	switch {
	case file == "overview.md":
		return []string{"Modules", "Interactions", "Behavior"}
	case isModule(file):
		return []string{"Responsibility", "Interface", "Interactions", "Behavior"}
	default:
		return nil // an additional document
	}
}

func (o *output) breakdown() project.Result {
	var r struct{ Tasks []documentJSON }
	if !o.load(&r) {
		return nil
	}
	if len(r.Tasks) == 0 {
		o.problem(`"tasks" must list at least one task`)
	}
	return project.TasksWritten{Tasks: o.documents(r.Tasks, `"tasks"`, func(string) []string {
		return []string{"Goal", "Context", "Scope", "Expected behavior", "Acceptance criteria", "Verification"}
	})}
}

func (o *output) implement(findings []project.Finding) project.Result {
	var r struct {
		Kind, Summary, Reason string
		Responses             []responseJSON
	}
	if !o.load(&r) {
		return nil
	}
	switch r.Kind {
	case "done":
		var ids []string
		for _, f := range findings {
			ids = append(ids, f.ID)
		}
		return project.Implemented{
			Summary:   o.require(r.Summary, `"summary"`),
			Responses: o.responses(r.Responses, "finding", ids, project.ResponseFixed, project.ResponseDisputed),
		}
	case "blocked":
		return project.Failed{Kind: project.FailureFatal, Message: "The implementer is blocked: " + o.require(r.Reason, `"reason"`)}
	default:
		o.problem(`"kind" must be "done" or "blocked", not %q`, r.Kind)
		return nil
	}
}

func (o *output) review(t project.Task) project.Result {
	var r struct {
		Summary  string
		Findings *[]struct {
			Kind        project.FindingKind
			Title, Body string
			File        string
			Line        int
		}
	}
	if !o.load(&r) {
		return nil
	}
	out := project.Reviewed{Summary: o.require(r.Summary, `"summary"`)}
	if r.Findings == nil {
		o.problem(`"findings" is missing; write an empty list if there is nothing to report`)
		return nil
	}
	for i, f := range *r.Findings {
		n := i + 1
		kind, valid := t.FindingKind(f.Kind)
		if !valid {
			if f.Kind == project.KindDefect {
				o.problem(`finding %d can't be a "defect", because nothing has been cleaned up yet`, n)
			} else {
				o.problem(`the "kind" of finding %d must be "cleanup" or "defect", not %q`, n, f.Kind)
			}
		}
		if f.Line < 0 {
			o.problem(`the "line" of finding %d can't be negative`, n)
		}
		out.Findings = append(out.Findings, project.Finding{
			Kind: kind, File: strings.TrimSpace(f.File), Line: f.Line,
			Title: markdown.OneLine(o.require(f.Title, fmt.Sprintf(`the "title" of finding %d`, n))),
			Body:  o.require(f.Body, fmt.Sprintf(`the "body" of finding %d`, n)),
		})
	}
	return out
}

// documents checks the files in a list. The function names the sections that a
// file must have.
func (o *output) documents(list []documentJSON, field string, sections func(file string) []string) []project.Document {
	var out []project.Document
	seen := map[string]bool{}
	for i, d := range list {
		d.Title = markdown.OneLine(o.require(d.Title, fmt.Sprintf(`the "title" of entry %d in %s`, i+1, field)))
		out = append(out, project.Document{Path: d.File, Title: d.Title})
		if key := strings.ToLower(d.File); seen[key] {
			o.problem("%s lists %q twice", field, d.File)
			continue
		} else {
			seen[key] = true
		}
		if err := safefile.CheckDocumentName(d.File); err != nil {
			o.problem("%s: %v. Choose a file in the output folder", field, err)
			continue
		}
		// Disks and git can change how other characters are encoded.
		if strings.ContainsFunc(d.File, func(r rune) bool { return r < ' ' || r > '~' }) {
			o.problem("%s: the file name %q must contain only ASCII characters; titles can have others", field, d.File)
			continue
		}
		b, err := o.read(d.File)
		if errors.Is(err, fs.ErrNotExist) {
			o.problem("%s lists %q, but that file does not exist in the output folder", field, d.File)
			continue
		}
		if err != nil {
			o.problem("%q can't be read: %v", d.File, err)
			continue
		}
		found := headings(b)
		for _, section := range sections(d.File) {
			if !found[strings.ToLower(section)] {
				o.problem("%q has no section %q", d.File, section)
			}
		}
	}
	return out
}

// responses checks that each id has exactly one response with one of the two
// actions. Only "fixed" needs no note.
func (o *output) responses(list []responseJSON, noun string, ids []string, agree, refuse project.ResponseAction) []project.Response {
	var out []project.Response
	answered := map[string]bool{}
	for _, id := range ids {
		answered[id] = false
	}
	for _, r := range list {
		id := r.CommentID
		if noun == "finding" {
			id = r.FindingID
		}
		r.Note = strings.TrimSpace(r.Note)
		done, known := answered[id]
		switch {
		case done:
			o.problem("%s %q has more than one response", noun, id)
		case !known:
			o.problem("there is a response to %s %q, which does not exist", noun, id)
		case r.Action != agree && r.Action != refuse:
			o.problem(`the "action" for %s %q must be %q or %q, not %q`, noun, id, agree, refuse, r.Action)
		case r.Note == "" && r.Action != project.ResponseFixed:
			o.problem(`the response to %s %q needs a "note"`, noun, id)
		}
		answered[id] = true
		out = append(out, project.Response{ID: id, Action: r.Action, Note: r.Note})
	}
	for _, id := range ids {
		if !answered[id] {
			o.problem("%s %q has no response", noun, id)
		}
	}
	return out
}

var (
	sectionNumber = regexp.MustCompile(`^\d+(\.\d+)*[.):]?\s+`)
	htmlTag       = regexp.MustCompile(`<[^>]*>`)
)

// headings returns the headings of a Markdown text in lower case, without
// numbers and formatting.
func headings(source []byte) map[string]bool {
	found := map[string]bool{}
	md := goldmark.New()
	doc := md.Parser().Parse(text.NewReader(source))
	for block := doc.FirstChild(); block != nil; block = block.NextSibling() {
		if block.Kind() != ast.KindHeading {
			continue
		}
		var b strings.Builder
		_ = md.Renderer().Render(&b, source, block) // a Builder never fails
		title := markdown.OneLine(html.UnescapeString(htmlTag.ReplaceAllString(b.String(), "")))
		title = sectionNumber.ReplaceAllString(title, "")
		found[strings.ToLower(strings.TrimRight(title, ": "))] = true
	}
	return found
}

func (o *output) productReview() project.ProductReview {
	var v struct {
		Verdict, Summary string
		Evidence         []string
	}
	if !o.load(&v) {
		return project.ProductReview{}
	}
	if len(v.Evidence) == 0 || len(v.Evidence) > 20 {
		o.problem("give one to twenty observations")
	}
	size := len(v.Summary)
	for n, x := range v.Evidence {
		size += len(x)
		v.Evidence[n] = o.require(x, "evidence")
	}
	if size > 16000 {
		o.problem("summary and evidence exceed 16000 bytes")
	}
	return project.ProductReview{Verdict: o.verdict(v.Verdict), Summary: o.require(v.Summary, "summary"), Evidence: v.Evidence}
}

func (o *output) verdict(value string) project.Verdict {
	v := project.Verdict(value)
	if v != project.VerdictPass && v != project.VerdictFail && v != project.VerdictInconclusive {
		o.problem("invalid verdict")
	}
	return v
}

func (o *output) improvement(kind project.ActionKind, c *project.Cycle) project.ImprovementResult {
	var v struct {
		Summary, Verdict string
		Proposals        []project.Proposal
		Evidence         []string
	}
	r := project.ImprovementResult{Action: kind}
	if !o.load(&v) {
		return r
	}
	r.Summary = o.require(v.Summary, "summary")
	if len(v.Summary) > 16000 {
		o.problem("summary exceeds 16000 bytes")
	}
	switch kind {
	case project.RankProposals:
		if v.Proposals == nil || len(v.Proposals) > 5 {
			o.problem("supply zero to five proposals")
		}
		for _, p := range v.Proposals {
			o.require(p.Title, "title")
			o.require(p.Evidence, "evidence")
			o.require(p.Benefit, "benefit")
			o.require(p.Effort, "effort")
			if len(p.Criteria) == 0 || len(p.Criteria) > 8 || len(p.Title) > 200 {
				o.problem("each title needs at most 200 bytes and one to eight criteria")
			}
			for _, x := range p.Criteria {
				o.require(x, "criterion")
			}
		}
		r.Proposals = v.Proposals
	case project.CheckScope, project.EvaluateCandidate:
		r.Verdict = o.verdict(v.Verdict)
		if kind == project.EvaluateCandidate {
			if p := c.SelectedProposal(); p == nil || len(v.Evidence) != len(p.Criteria) {
				o.problem("give one observation per criterion")
			}
			for _, x := range v.Evidence {
				o.require(x, "evidence")
			}
			r.Evidence = v.Evidence
		}
	}
	return r
}
