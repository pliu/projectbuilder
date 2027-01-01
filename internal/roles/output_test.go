package roles

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

func doc(sections ...string) string {
	return "# Title\n\n## " + strings.Join(sections, "\n\ntext\n\n## ") + "\n"
}

var (
	overview = doc("Modules", "Interactions", "Behavior")
	module   = doc("Responsibility", "Interface", "Interactions", "Behavior")
	taskDoc  = doc("Goal", "Context", "Scope", "Expected behavior", "Acceptance criteria", "Verification")
)

func read(t *testing.T, in Input, files map[string]string) (project.Result, []string) {
	t.Helper()
	r, err := ReadOutput(in.Action, in.Snapshot, func(name string) ([]byte, error) {
		data, ok := files[name]
		if !ok {
			return nil, os.ErrNotExist
		}
		if len(data) > safefile.MaxSize {
			return nil, errors.New("larger than 1 MB")
		}
		return []byte(data), nil
	})
	if err == nil {
		return r, nil
	}
	oe, ok := errors.AsType[*OutputError](err)
	if !ok {
		t.Fatal(err)
	}
	if r != nil || outputProblems(err.Error()) == "" {
		t.Errorf("result %v, error %v", r, err)
	}
	return nil, oe.Problems
}

// expect checks that there is one problem for each of the given texts, in order.
func expect(t *testing.T, name string, problems []string, want ...string) {
	t.Helper()
	if !slices.EqualFunc(problems, want, strings.Contains) {
		t.Errorf("%s: got problems %q, want %q", name, problems, want)
	}
}

func TestOptionalBaselineChecks(t *testing.T) {
	in := planning()
	in.Action.Kind = project.InspectProduct
	in.Snapshot.Project.Work = &project.Work{Stage: project.WorkInspect, Batches: []project.Batch{{Base: "abc", Settings: discover}}}
	for _, raw := range []string{
		`{"proposals":[],"summary":"none"}`,
		`{"proposals":[],"summary":"partial","checks":[{},{"command":"test","toolchain":"v1","status":"maybe","detail":"ok"}]}`,
		`{"proposals":[],"summary":"verbose","checks":[{"command":"test","toolchain":"v1","status":"pass","detail":"` + strings.Repeat("x", 601) + `"}]}`,
	} {
		r, problems := read(t, in, map[string]string{"result.json": raw})
		if len(problems) != 0 || len(r.(project.WorkResult).Checks) != 0 {
			t.Fatalf("unexpected checks or errors: %+v %v", r, problems)
		}
	}
	check := `{"command":" test ","toolchain":"v1","status":"blocked","detail":"missing dependency"}`
	raw := `{"proposals":[],"summary":"ok","checks":[` + strings.Repeat(check+",", project.MaxBaselineChecks) + check + `]}`
	r, problems := read(t, in, map[string]string{"result.json": raw})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	checks := r.(project.WorkResult).Checks
	if len(checks) != project.MaxBaselineChecks || checks[0].Command != "test" || checks[0].Status != "blocked" {
		t.Fatal(checks)
	}
}

func TestResultFile(t *testing.T) {
	first := onTask(project.DoReview, project.StageCorrectness, 1)
	_, problems := read(t, first, nil)
	expect(t, "missing", problems, "result.json does not exist")
	for name, c := range map[string]struct{ json, problem string }{
		"empty":       {" \n", "result.json is empty"},
		"cut off":     {`{"summary": "x"`, "ends too early"},
		"prose":       {"Here it is: {}", "not valid"},
		"two objects": {"{} {}", "nothing but one JSON object"},
		"prose after": {"{} done", "nothing but one JSON object"},
		"a list":      {"[]", "must contain a JSON object"},
		"null":        {"null", "must contain a JSON object"},
		"too large":   {strings.Repeat(" ", safefile.MaxSize+1), "larger than 1 MB"},
	} {
		_, problems := read(t, first, map[string]string{"result.json": c.json})
		if len(problems) == 0 || !strings.Contains(problems[0], c.problem) {
			t.Errorf("%s: got %q, want %q", name, problems, c.problem)
		}
	}

}

func TestRepeatedFields(t *testing.T) {
	first := onTask(project.DoReview, project.StageCorrectness, 1)
	_, problems := read(t, first, map[string]string{"result.json": `{"summary":"S","findings":[{"title":"T","title":"U","body":"B"}],"Findings":[]}`})
	expect(t, "repeated", problems, `"title" appears twice`, `"Findings" appears twice`)
	_, problems = read(t, first, map[string]string{"result.json": `{"summary":"S","\u017fummary":"T"}`})
	expect(t, "with another problem", problems, "appears twice", `"findings" is missing`)
}

func TestWrongTypes(t *testing.T) {
	// All are reported, together with other problems.
	_, problems := read(t, breakdown(), map[string]string{"result.json": `{"tasks":[{"file":"a.md","title":3},{"file":["b.md"],"title":"B"},"c.md",{"file":"d.md","title":"D"}]}`})
	expect(t, "breakdown", problems, `"tasks[0].title" in result.json must be a string`, `"tasks[1].file" in result.json must be a string`, `"tasks[2]" in result.json must be an object`,
		"entry 1", `"a.md", but that file does not exist`, `"" must be`, "entry 3", `"" twice`, `"d.md", but that file`)
	review := onTask(project.DoReview, project.StageCorrectness, 1)
	_, problems = read(t, review, map[string]string{"result.json": `{"summary":"S","findings":[{"title":"T","body":"B","line":"12"},{"title":"T","body":"B","line":1.5},{"title":"T","body":"B","line":null}]}`})
	expect(t, "lines", problems, `"findings[0].line" in result.json must be a whole number`, `"findings[1].line"`)
	_, problems = read(t, review, map[string]string{"result.json": `{"summary":"S","findings":"none"}`})
	expect(t, "list", problems, `"findings" in result.json must be a list`)
	_, problems = read(t, withFindings(onTask(project.DoImplement, project.StageCorrectness, 2)), map[string]string{
		"result.json": `{"kind":"done","summary":"S","responses":[{"finding_id":1,"action":"fixed"},{"finding_id":"f2","action":"fixed"}]}`})
	expect(t, "tagged field", problems, `"responses[0].finding_id"`, `"", which does not exist`, `"f1" has no response`)
}

func TestRequiredSections(t *testing.T) {
	sections := map[string][]string{
		"overview.md":  {"Modules", "Interactions", "Behavior"},
		"modules/a.md": {"Responsibility", "Interface", "Interactions", "Behavior"},
		"task.md":      {"Goal", "Context", "Scope", "Expected behavior", "Acceptance criteria", "Verification"},
	}
	for file, all := range sections {
		for i, section := range all {
			in, files := planning(), map[string]string{
				"result.json": `{"kind":"design","summary":"S","documents":[{"file":"overview.md","title":"O"},{"file":"modules/a.md","title":"A"}]}`,
				"overview.md": overview, "modules/a.md": module,
			}
			if file == "task.md" {
				in, files = breakdown(), map[string]string{"result.json": `{"tasks":[{"file":"task.md","title":"T"}]}`}
			}
			files[file] = doc(slices.Delete(slices.Clone(all), i, i+1)...)
			_, problems := read(t, in, files)
			expect(t, file+" without "+section, problems, fmt.Sprintf("%q has no section %q", file, section))
		}
	}
}

func TestQuestions(t *testing.T) {
	r, problems := read(t, planning(), map[string]string{"result.json": `{"kind":"questions","questions":[{"text":" Who? ","why":"w","options":["A"," ","B"]},{"text":"When?"}]}`})
	expect(t, "valid", problems)
	want := project.QuestionsAsked{Questions: []project.Question{{Text: "Who?", Why: "w", Options: []string{"A", "B"}}, {Text: "When?"}}}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("got %+v", r)
	}
	_, problems = read(t, planning(), map[string]string{"result.json": `{"kind":"questions","questions":[]}`})
	expect(t, "none", problems, "at least one question")
	_, problems = read(t, planning(), map[string]string{"result.json": `{"kind":"questions","questions":[{"text":" "},{"why":"x"}]}`})
	expect(t, "no text", problems, "question 1", "question 2")
	_, problems = read(t, planning(), map[string]string{"result.json": `{"kind":"other"}`})
	expect(t, "kind", problems, `"kind" must be "questions" or "design"`)
}

func TestDesign(t *testing.T) {
	const listed = `"documents":[{"file":"overview.md","title":"Overview"},{"file":"modules/a.md","title":"A"}]`
	files := func(json string) map[string]string {
		return map[string]string{"result.json": json, "overview.md": overview, "modules/a.md": module, "extra.md": "free form"}
	}
	r, problems := read(t, planning(), files(`{"kind":"design","summary":"S",`+listed+`}`))
	expect(t, "valid", problems)
	docs := []project.Document{{Path: "overview.md", Title: "Overview"}, {Path: "modules/a.md", Title: "A"}}
	if !reflect.DeepEqual(r, project.DesignWritten{Summary: "S", Documents: docs}) {
		t.Errorf("got %+v", r)
	}
	for name, c := range map[string]struct {
		json string
		want []string
	}{
		"additional document": {`{"kind":"design","summary":"S","documents":[{"file":"overview.md","title":"O"},{"file":"modules/a.md","title":"A"},{"file":"extra.md","title":"E"}]}`, nil},
		"no summary":          {`{"kind":"design",` + listed + `}`, []string{`"summary"`}},
		"no documents":        {`{"kind":"design","summary":"S"}`, []string{"overview.md", "modules/<name>.md"}},
		"no overview":         {`{"kind":"design","summary":"S","documents":[{"file":"modules/a.md","title":"A"}]}`, []string{"must list overview.md"}},
		"no module":           {`{"kind":"design","summary":"S","documents":[{"file":"overview.md","title":"O"}]}`, []string{"modules/<name>.md"}},
		"many problems": {`{"kind":"design","documents":[{"file":"overview.md"},{"file":"modules/b.md","title":"B"},{"file":"OVERVIEW.md","title":"O"},{"file":"../x.md","title":"X"},{"file":"x.txt","title":"X"}]}`,
			[]string{`"summary"`, `"title" of entry 1`, `"modules/b.md", but that file does not exist`, `"OVERVIEW.md" twice`, `"../x.md" must be`, `"x.txt" must be`}},
		"accent in a name": {`{"kind":"design","summary":"S","documents":[{"file":"overview.md","title":"É"},{"file":"modules/a.md","title":"A"},{"file":"modules/é.md","title":"E"}]}`, []string{`"modules/é.md" must contain only ASCII`}},
		"nested module":    {`{"kind":"design","summary":"S","documents":[{"file":"overview.md","title":"O"},{"file":"modules/a/b.md","title":"A"}]}`, []string{"does not exist", "modules/<name>.md"}},
		"git's folder":     {`{"kind":"design","summary":"S","documents":[{"file":"overview.md","title":"O"},{"file":"modules/a.md","title":"A"},{"file":"extra/.GIT/x.md","title":"X"}]}`, []string{`Git reserves .git in "extra/.GIT/x.md"`}},
		"unnamed module":   {`{"kind":"design","summary":"S","documents":[{"file":"overview.md","title":"O"},{"file":"modules/.md","title":"A"}]}`, []string{`"modules/.md" must be`}},
		"unknown response": {`{"kind":"design","summary":"S",` + listed + `,"responses":[{"comment_id":"c9","action":"changed","note":"n"}]}`, []string{`"c9", which does not exist`}},
	} {
		_, problems := read(t, planning(), files(c.json))
		expect(t, name, problems, c.want...)
	}
	bad := files(`{"kind":"design","summary":"S",` + listed + `}`)
	bad["overview.md"], bad["modules/a.md"] = "", doc("Responsibility", "Behavior")
	_, problems = read(t, planning(), bad)
	expect(t, "sections", problems, `"Modules"`, `"Interactions"`, `"Behavior"`, `"Interface"`, `"Interactions"`)
}

func TestDesignResponses(t *testing.T) {
	for name, c := range map[string]struct {
		responses string
		want      []string
	}{
		"valid":      {`{"comment_id":"c2","action":"not_changed","note":"n2"},{"comment_id":"c1","action":"changed","note":" n1 "}`, nil},
		"missing":    {`{"comment_id":"c1","action":"changed","note":"n"}`, []string{`"c2" has no response`}},
		"no note":    {`{"comment_id":"c1","action":"changed"},{"comment_id":"c2","action":"not_changed","note":" "}`, []string{`"c1" needs a "note"`, `"c2" needs a "note"`}},
		"bad action": {`{"comment_id":"c1","action":"fixed","note":"n"},{"comment_id":"c2","note":"n"}`, []string{`"changed" or "not_changed", not "fixed"`, `not ""`}},
		"twice":      {`{"comment_id":"c1","action":"changed","note":"n"},{"comment_id":"c1","action":"changed","note":"n"},{"comment_id":"c2","action":"changed","note":"n"}`, []string{`"c1" has more than one`}},
		"wrong id":   {`{"finding_id":"c1","action":"changed","note":"n"},{"comment_id":"c2","action":"changed","note":"n"}`, []string{`"", which does not exist`, `"c1" has no response`}},
	} {
		r, problems := read(t, afterFeedback(), map[string]string{
			"result.json": `{"kind":"design","summary":"S","documents":[{"file":"overview.md","title":"O"},{"file":"modules/a.md","title":"A"}],"responses":[` + c.responses + `]}`,
			"overview.md": overview, "modules/a.md": module,
		})
		expect(t, name, problems, c.want...)
		if name == "valid" && !reflect.DeepEqual(r.(project.DesignWritten).Responses, []project.Response{
			{ID: "c2", Action: project.ResponseNotChanged, Note: "n2"}, {ID: "c1", Action: project.ResponseChanged, Note: "n1"},
		}) {
			t.Errorf("got %+v", r)
		}
	}
	// Questions are possible after feedback too, without responses.
	_, problems := read(t, afterFeedback(), map[string]string{"result.json": `{"kind":"questions","questions":[{"text":"Q"}]}`})
	expect(t, "questions", problems)
}

func TestBreakdown(t *testing.T) {
	r, problems := read(t, breakdown(), map[string]string{"result.json": `{"tasks":[{"file":"002.md","title":"B"},{"file":"001.md","title":"A"}]}`, "001.md": taskDoc, "002.md": taskDoc})
	expect(t, "valid", problems)
	if !reflect.DeepEqual(r, project.TasksWritten{Tasks: []project.Document{{Path: "002.md", Title: "B"}, {Path: "001.md", Title: "A"}}}) {
		t.Errorf("got %+v", r)
	}
	_, problems = read(t, breakdown(), map[string]string{"result.json": `{"tasks":[]}`})
	expect(t, "none", problems, "at least one task")
	_, problems = read(t, breakdown(), map[string]string{"result.json": `{"tasks":[{"file":"1.md","title":"A"},{"file":"1.md","title":"B"}]}`, "1.md": doc("Goal", "Context", "Scope")})
	expect(t, "sections and duplicates", problems, `"Expected behavior"`, `"Acceptance criteria"`, `"Verification"`, "twice")
}

func TestImplement(t *testing.T) {
	first, later := onTask(project.DoImplement, project.StageCorrectness, 1), withFindings(onTask(project.DoImplement, project.StageCorrectness, 2))
	for name, c := range map[string]struct {
		in     Input
		json   string
		result project.Result
		want   []string
	}{
		"first": {first, `{"kind":"done","summary":" S ","responses":[]}`, project.Implemented{Summary: "S"}, nil},
		"later": {later, `{"kind":"done","summary":"S","responses":[{"finding_id":"f1","action":"fixed"},{"finding_id":"f2","action":"disputed","note":"n"}]}`,
			project.Implemented{Summary: "S", Responses: []project.Response{{ID: "f1", Action: project.ResponseFixed}, {ID: "f2", Action: project.ResponseDisputed, Note: "n"}}}, nil},
		"blocked":         {later, `{"kind":"blocked","reason":"No API."}`, project.Failed{Kind: project.FailureFatal, Message: "The implementer is blocked: No API."}, nil},
		"no reason":       {first, `{"kind":"blocked"}`, nil, []string{`"reason"`}},
		"no summary":      {first, `{"kind":"done"}`, nil, []string{`"summary"`}},
		"no kind":         {first, `{"summary":"S"}`, nil, []string{`"kind" must be "done" or "blocked"`}},
		"no response":     {later, `{"kind":"done","summary":"S","responses":[{"finding_id":"f1","action":"fixed"}]}`, nil, []string{`"f2" has no response`}},
		"dispute no note": {later, `{"kind":"done","summary":"S","responses":[{"finding_id":"f1","action":"disputed"},{"finding_id":"f2","action":"fixed"}]}`, nil, []string{`"f1" needs a "note"`}},
		"bad action":      {later, `{"kind":"done","summary":"S","responses":[{"finding_id":"f1","action":"changed"},{"finding_id":"f2","action":"fixed"}]}`, nil, []string{`"fixed" or "disputed"`}},
		"old finding":     {later, `{"kind":"done","summary":"S","responses":[{"finding_id":"old","action":"fixed"},{"finding_id":"f1","action":"fixed"},{"finding_id":"f2","action":"fixed"}]}`, nil, []string{`"old", which does not exist`}},
	} {
		r, problems := read(t, c.in, map[string]string{"result.json": c.json})
		expect(t, name, problems, c.want...)
		if c.want == nil && !reflect.DeepEqual(r, c.result) {
			t.Errorf("%s: got %+v", name, r)
		}
	}
}

func TestReview(t *testing.T) {
	correctness := onTask(project.DoReview, project.StageCorrectness, 1)
	cleanup1, cleanup2 := onBuild(project.DoReview, project.StageCleanup, 1), onBuild(project.DoReview, project.StageCleanup, 2)
	for name, c := range map[string]struct {
		in     Input
		json   string
		result project.Result
		want   []string
	}{
		"approved": {correctness, `{"summary":"S","findings":[]}`, project.Reviewed{Summary: "S"}, nil},
		"findings": {correctness, `{"summary":"S","findings":[{"title":"T\nT","body":"B","file":"a.go","line":3},{"title":"U","body":"C"}]}`, project.Reviewed{Summary: "S", Findings: []project.Finding{
			{Kind: project.KindDefect, Title: "T T", Body: "B", File: "a.go", Line: 3}, {Kind: project.KindDefect, Title: "U", Body: "C"},
		}}, nil},
		"no findings":      {correctness, `{"summary":"S"}`, nil, []string{`"findings" is missing`}},
		"null findings":    {correctness, `{"summary":"S","findings":null}`, nil, []string{`"findings" is missing`}},
		"no summary":       {correctness, `{"findings":[]}`, nil, []string{`"summary"`}},
		"incomplete":       {correctness, `{"summary":"S","findings":[{"title":"T"},{"body":"B","line":-1}]}`, nil, []string{`"body" of finding 1`, `"line" of finding 2`, `"title" of finding 2`}},
		"cleanup":          {cleanup1, `{"summary":"S","findings":[{"kind":"cleanup","title":"T","body":"B"}]}`, project.Reviewed{Summary: "S", Findings: []project.Finding{{Kind: project.KindCleanup, Title: "T", Body: "B"}}}, nil},
		"defect":           {cleanup2, `{"summary":"S","findings":[{"kind":"defect","title":"T","body":"B"}]}`, project.Reviewed{Summary: "S", Findings: []project.Finding{{Kind: project.KindDefect, Title: "T", Body: "B"}}}, nil},
		"no kind":          {cleanup2, `{"summary":"S","findings":[{"title":"T","body":"B"}]}`, nil, []string{`"kind" of finding 1`}},
		"defect too early": {cleanup1, `{"summary":"S","findings":[{"kind":"defect","title":"T","body":"B"}]}`, nil, []string{"nothing has been cleaned up yet"}},
	} {
		r, problems := read(t, c.in, map[string]string{"result.json": c.json})
		expect(t, name, problems, c.want...)
		if c.want == nil && !reflect.DeepEqual(r, c.result) {
			t.Errorf("%s: got %+v", name, r)
		}
	}
}

func TestHeadings(t *testing.T) {
	if !headings([]byte("Expected\nbehavior\n---"))["expected behavior"] || !headings([]byte("## Expected&#32;behavior"))["expected behavior"] || !headings([]byte("## A \\& <b>B</b>"))["a & b"] {
		t.Error("a heading is not read as it is displayed")
	}
	for text, want := range map[string]bool{
		"# Goal": true, "###### goal": true, "## GOAL ##": true, "  ## **Goal**": true, "## 1. Goal": true, "## 2.3 Goal:": true, "x\r\n## Goal\r\n": true,
		"Goal\n====": true, "## `Goal`": true, "<!--\n# Goal\n-->": false, "> # Goal": false, "```\n```\u00a0\n# Goal\n```": false,
		"Goal": false, "#Goal": false, "    # Goal": false, "## Goals": false, "####### Goal": false,
		"```\n# Goal\n```": false, "~~~md\n```\n# Goal\n~~~": false, "````\n```\n# Goal\n````": false, "```\n# Goal": false,
		"```\nx\n```\n# Goal": true, "```a``` \n# Goal": true, "```\nx\n``` y\n# Goal\n```": false,
	} {
		if headings([]byte(text))["goal"] != want {
			t.Errorf("%q: got %v, want %v", text, !want, want)
		}
	}
}

func TestReadOutputErrors(t *testing.T) {
	in := onTask(project.DoReview, project.StageCorrectness, 1)
	for _, a := range []project.Action{{Kind: project.Deliver}, {Kind: project.DoReview, TaskID: "t3"}} {
		if r, err := ReadOutput(a, in.Snapshot, nil); err == nil || r != nil {
			t.Errorf("%+v: got %v, %v", a, r, err)
		}
	}
}

func TestCorrectionOutput(t *testing.T) {
	impl := onTask(project.DoImplement, project.StageCorrectness, 1)
	for _, bad := range []string{`[{"file":"overview.md","summary":"s"}]`, `[{"file":"a","summary":"s","reason":"r"},{"file":"a","summary":"s","reason":"r"}]`, `"x"`} {
		_, problems := read(t, impl, map[string]string{"result.json": `{"kind":"done","summary":"s","design_corrections":` + bad + `}`})
		if len(problems) == 0 {
			t.Errorf("accepted %s", bad)
		}
	}
	review := onTask(project.ReviewCorrection, project.StageCorrectness, 1)
	for _, bad := range []string{`{"summary":"fine","findings":[]}`, `{"decision":"approved"}`, `{"decision":"maybe","reason":"unsure"}`} {
		_, problems := read(t, review, map[string]string{"result.json": bad})
		if len(problems) == 0 {
			t.Errorf("accepted %s", bad)
		}
	}
}
