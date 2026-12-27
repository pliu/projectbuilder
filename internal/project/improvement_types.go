package project

type ImprovementStage string

const (
	ImprovementFeedback ImprovementStage = "feedback"
	ImprovementSetup    ImprovementStage = "setup"
	ImprovementInspect  ImprovementStage = "inspect"
	ImprovementSelect   ImprovementStage = "select"
	ImprovementPrepare  ImprovementStage = "prepare"
	ImprovementBuild    ImprovementStage = "build"
	ImprovementScope    ImprovementStage = "scope"
	ImprovementMeasure  ImprovementStage = "measure"
	ImprovementEvaluate ImprovementStage = "evaluate"
	ImprovementDecision ImprovementStage = "decision"
	ImprovementPromote  ImprovementStage = "promote"
	ImprovementFinished ImprovementStage = "finished"
)

type BatchDecision string

const (
	BatchAccepted  BatchDecision = "accepted"
	BatchRejected  BatchDecision = "rejected"
	BatchDiscarded BatchDecision = "discarded"
	BatchNoChange  BatchDecision = "no_change"
)

type Verdict string

const (
	VerdictPass         Verdict = "pass"
	VerdictFail         Verdict = "fail"
	VerdictInconclusive Verdict = "inconclusive"
)

type ImprovementSettings struct {
	Mission   string `json:"mission"`
	Scope     string `json:"scope"`
	Delegated bool   `json:"delegated"`
	Check     string `json:"check"`
}

type Selection struct {
	Proposal string `json:"proposal"`
	Text     string `json:"text"`
}

type BatchItem struct {
	Proposal  string `json:"proposal"`
	Brief     string `json:"brief"`
	Status    string `json:"status"`
	FirstTask int    `json:"first_task"`
	LastTask  int    `json:"last_task"`
	// Removed is set if the owner asked to drop the item after it was built.
	Removed bool `json:"removed"`
}

type Improve struct {
	Items     []Selection          `json:"items,omitempty"`
	Version   int                  `json:"version"`
	Operation ImprovementOperation `json:"operation"`
	Settings  ImprovementSettings  `json:"settings"`
	Proposal  string               `json:"proposal"`
	Text      string               `json:"text"`
}

type Proposal struct {
	SuggestedBy  []string `json:"suggested_by"` // the agents whose inspection found it
	Dependencies []string `json:"dependencies"`
	Priority     string   `json:"priority"`
	Rationale    string   `json:"rationale"`
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Evidence     string   `json:"evidence"`
	Benefit      string   `json:"benefit"`
	Effort       string   `json:"effort"`
	Criteria     []string `json:"criteria"`
	Status       string   `json:"status"`
	Reason       string   `json:"reason"`
}

type Measurement struct {
	Exit         int    `json:"exit"`
	Log          string `json:"log"`
	Milliseconds int64  `json:"milliseconds"`
	Screenshot   string `json:"screenshot"`
}

// BaselineCheck is an agent's observation about Batch.Base. Only planning
// roles use these reports. Acceptance always uses fresh measurements.
type BaselineCheck struct {
	Command   string `json:"command"`
	Toolchain string `json:"toolchain"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
}

// Inspection is the planner's inspection of the product, which the reviewer's own
// inspection then checks and merges.
type Inspection struct {
	Summary   string     `json:"summary"`
	Proposals []Proposal `json:"proposals"`
}

type Batch struct {
	Items        []BatchItem `json:"items"`
	Repairs      int         `json:"repairs"`
	Feedback     []string    `json:"feedback"`
	RevisionBase string      `json:"revision_base,omitempty"`
	Verify       string      `json:"verify"`

	Session   string              `json:"session"`
	Number    int                 `json:"number"`
	Settings  ImprovementSettings `json:"settings"`
	Base      string              `json:"base"`
	Checks    []BaselineCheck     `json:"checks,omitempty"`
	Build     int                 `json:"build"`
	Candidate string              `json:"candidate"`
	Critique  string              `json:"critique"`
	// Inspection is nil until the first of the two inspections is done.
	Inspection *Inspection `json:"inspection,omitempty"`
	Proposals  []Proposal  `json:"proposals"`

	Brief      string       `json:"brief"`
	Before     *Measurement `json:"before"`
	After      *Measurement `json:"after"`
	Diff       string       `json:"diff"`
	Verdict    Verdict      `json:"verdict"`
	Evaluation string       `json:"evaluation"`

	Evidence []string      `json:"evidence"`
	Decision BatchDecision `json:"decision"`
	Reason   string        `json:"reason"`
}

type Improvement struct {
	// Operation is a sync or publication in progress. The session keeps its stage.
	Operation  ImprovementOperation `json:"operation"`
	SyncTarget string               `json:"sync_target,omitempty"`

	Stage   ImprovementStage `json:"stage"`
	Batches []Batch          `json:"batches"`

	Unpublished []int `json:"unpublished"`
}
