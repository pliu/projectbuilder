package project

import "time"

type ImprovementSettings struct {
	Mission   string  `json:"mission"`
	Scope     string  `json:"scope"`
	Strategy  string  `json:"strategy"`
	Automatic bool    `json:"automatic"`
	MaxCycles int     `json:"max_cycles"`
	Minutes   int     `json:"minutes"`
	Budget    float64 `json:"budget"`
	Check     string  `json:"check"`
}

type Improve struct {
	Version   int                  `json:"version"`
	Operation ImprovementOperation `json:"operation"`
	Settings  ImprovementSettings  `json:"settings"`
	Proposal  string               `json:"proposal"`
	Text      string               `json:"text"`
}

type Proposal struct {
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

type Cycle struct {
	Session   string              `json:"session"`
	Number    int                 `json:"number"`
	Settings  ImprovementSettings `json:"settings"`
	Base      string              `json:"base"`
	Build     int                 `json:"build"`
	Candidate string              `json:"candidate"`
	Critique  string              `json:"critique"`
	Ranking   string              `json:"ranking"`
	Proposals []Proposal          `json:"proposals"`
	Selected  string              `json:"selected"`
	Brief     string              `json:"brief"`
	Before    *Measurement        `json:"before"`
	After     *Measurement        `json:"after"`
	Diff      string              `json:"diff"`
	Verdict   string              `json:"verdict"`
	Evidence  []string            `json:"evidence"`
	Decision  string              `json:"decision"`
	Reason    string              `json:"reason"`
}

type Improvement struct {
	Adjustments int       `json:"adjustments"`
	Stage       string    `json:"stage"`
	Cycles      []Cycle   `json:"cycles"`
	Deadline    time.Time `json:"deadline"`
	StopAfter   bool      `json:"stop_after"`
	NextMission string    `json:"next_mission"`
	StopReason  string    `json:"stop_reason"`
	Unpublished []int     `json:"unpublished"`
}
