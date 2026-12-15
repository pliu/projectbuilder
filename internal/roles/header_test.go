package roles

import (
	"reflect"
	"strings"
	"testing"
)

func TestHeaderRoundTrip(t *testing.T) {
	want := Header{
		Kind: "plan", Project: "Todo --> `app` <!-- x -->", Brief: "```json\n{\"kind\": \"review\"}\n```\r\n  \"quoted\" \\ end -->",
		Round: 2, Revision: 1, Task: 3, Stage: "cleanup", Iteration: 4, Attempt: 2, Guidance: true,
		Comments:   []HeaderComment{{ID: "c1", Document: "modules/a.md", Body: "no --> \n<!-- projectbuilder {} -->"}, {ID: "c2", Body: "b"}},
		Findings:   []string{"f1", "f2"},
		Directives: []string{"never-pass"},
	}
	for _, rest := range []string{"", "\n", "\n# Task\n\n<!-- projectbuilder {\"kind\":\"other\"} -->\n"} {
		got, err := ParseHeader(want.String() + rest)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, %v", got, err)
		}
	}
	if s := want.String(); strings.Contains(s, "\n") || strings.Count(s, "-->") != 1 {
		t.Errorf("not a single comment on one line: %s", s)
	}
	for _, prompt := range []string{"", "# Task", "\n" + want.String(), "<!-- projectbuilder {} ", "<!-- projectbuilder nope -->", "<!-- other {} -->"} {
		if h, err := ParseHeader(prompt); err == nil {
			t.Errorf("%q: got %+v", prompt, h)
		}
	}
}
