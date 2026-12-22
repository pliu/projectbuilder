package project

import "time"

type ImprovementStage string

const (
	ImprovementSetup    ImprovementStage = "setup"
	ImprovementInspect  ImprovementStage = "inspect"
	ImprovementRank     ImprovementStage = "rank"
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

type CycleDecision string

const (
	CycleUndecided CycleDecision = ""
	CycleAccepted  CycleDecision = "accepted"
	CycleRejected  CycleDecision = "rejected"
	CycleDiscarded CycleDecision = "discarded"
	CycleNoChange  CycleDecision = "no_change"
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
	Strategy  string `json:"strategy"`
	Automatic bool   `json:"automatic"`
	MaxCycles int    `json:"max_cycles"`
	Minutes   int    `json:"minutes"` // zero means no session deadline
	Check     string `json:"check"`
}

type Improve struct {
	Minutes   int                  `json:"minutes,omitempty"`
	Version   int                  `json:"version"`
	Operation ImprovementOperation `json:"operation"`
	Settings  ImprovementSettings  `json:"settings"`
	Proposal  string               `json:"proposal"`
	Text      string               `json:"text"`
}

type Proposal struct {
	Priority string   `json:"priority"`
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Evidence string   `json:"evidence"`
	Benefit  string   `json:"benefit"`
	Effort   string   `json:"effort"`
	Criteria []string `json:"criteria"`
	Status   string   `json:"status"`
	Reason   string   `json:"reason"`
}

type Measurement struct {
	Exit         int    `json:"exit"`
	Log          string `json:"log"`
	Milliseconds int64  `json:"milliseconds"`
	Screenshot   string `json:"screenshot"`
}

// BaselineCheck is an agent's observation about Cycle.Base. Only planning
// roles use these reports. Acceptance always uses fresh measurements.
type BaselineCheck struct {
	Command   string `json:"command"`
	Toolchain string `json:"toolchain"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
}

type Cycle struct {
	BacklogAge int                 `json:"backlog_age"`
	Session    string              `json:"session"`
	Number     int                 `json:"number"`
	Settings   ImprovementSettings `json:"settings"`
	Base       string              `json:"base"`
	Checks     []BaselineCheck     `json:"checks,omitempty"`
	Build      int                 `json:"build"`
	Candidate  string              `json:"candidate"`
	Critique   string              `json:"critique"`
	Ranking    string              `json:"ranking"`
	Proposals  []Proposal          `json:"proposals"`
	Selected   string              `json:"selected"`
	Brief      string              `json:"brief"`
	Before     *Measurement        `json:"before"`
	After      *Measurement        `json:"after"`
	Diff       string              `json:"diff"`
	Verdict    Verdict             `json:"verdict"`
	Evaluation string              `json:"evaluation"`
	Rerun      *Measurement        `json:"rerun,omitempty"`
	Evidence   []string            `json:"evidence"`
	Decision   CycleDecision       `json:"decision"`
	Reason     string              `json:"reason"`
}

type Improvement struct {
	BlockedBy   ImprovementLimit `json:"blocked_by,omitempty"`
	Adjustments int              `json:"adjustments"`
	Stage       ImprovementStage `json:"stage"`
	Cycles      []Cycle          `json:"cycles"`
	Deadline    time.Time        `json:"deadline"`
	StopAfter   bool             `json:"stop_after"`
	NextMission string           `json:"next_mission"`
	StopReason  string           `json:"stop_reason"`
	Unpublished []int            `json:"unpublished"`
}
