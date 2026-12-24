package project

type ImprovementStage string

const (
	ImprovementRollback ImprovementStage = "rollback"
	ImprovementFeedback ImprovementStage = "feedback"
	ImprovementSync     ImprovementStage = "sync"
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
	ImprovementPublish  ImprovementStage = "publish"
	ImprovementFinished ImprovementStage = "finished"
)

// Older sessions can be saved at these stages. ResumeItem moves them on.
const (
	legacyCheckItem    ImprovementStage = "check_item"    // before the item's tasks were created
	legacyEvaluateItem ImprovementStage = "evaluate_item" // after its last task was saved
)

type BatchDecision string

const (
	BatchUndecided BatchDecision = ""
	BatchAccepted  BatchDecision = "accepted"
	BatchRejected  BatchDecision = "rejected"
	BatchDiscarded BatchDecision = "discarded"
	BatchNoChange  BatchDecision = "no_change"
)

type Verdict string

const (
	VerdictPending      Verdict = ""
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
	Proposal   string     `json:"proposal"`
	Brief      string     `json:"brief"`
	Requires   []int      `json:"requires"`
	Status     string     `json:"status"`
	Checkpoint string     `json:"checkpoint"`
	Commit     string     `json:"commit"`
	Summary    string     `json:"summary"`  // why it failed or is blocked
	Evidence   []string   `json:"evidence"` // only in older sessions, which evaluated each item
	FirstTask  int        `json:"first_task"`
	LastTask   int        `json:"last_task"`
	Documents  []Document `json:"documents,omitempty"`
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

type Batch struct {
	Items        []BatchItem `json:"items"`
	Index        int         `json:"index"`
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
	Ranking   string              `json:"ranking,omitempty"` // Saved summaries from the former two-turn assessment.
	Proposals []Proposal          `json:"proposals"`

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
	SyncTarget  string `json:"sync_target,omitempty"`
	SyncedBuild int    `json:"synced_build,omitempty"`
	SyncedSHA   string `json:"synced_sha,omitempty"`

	Stage   ImprovementStage `json:"stage"`
	Batches []Batch          `json:"batches"`

	StopReason  string `json:"stop_reason"`
	Unpublished []int  `json:"unpublished"`
}
