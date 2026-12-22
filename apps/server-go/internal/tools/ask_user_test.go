package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateAskUserArgs(t *testing.T) {
	valid := json.RawMessage(`{
		"questions": [{
			"id": "q1",
			"header": "Database",
			"question": "Which database should we use?",
			"multiSelect": false,
			"options": [
				{"label": "SQLite (Recommended)", "description": "Simple, embedded, no setup"},
				{"label": "Postgres", "description": "Needs a server, scales to many users"}
			]
		}]
	}`)
	qs, err := ValidateAskUserArgs(valid)
	if err != nil {
		t.Fatalf("valid args failed: %v", err)
	}
	if len(qs) != 1 || qs[0].ID != "q1" || qs[0].Header != "Database" || len(qs[0].Options) != 2 || qs[0].MultiSelect {
		t.Fatalf("unexpected parsed questions: %+v", qs)
	}
	if got := RecommendedOptionLabel(qs[0].Options); got != "SQLite (Recommended)" {
		t.Fatalf("RecommendedOptionLabel = %q", got)
	}

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty questions", `{"questions":[]}`, "1 to 4"},
		{"too many questions", `{"questions":[
			{"id":"1","header":"A","question":"q","multiSelect":false,"options":[{"label":"a","description":"d"},{"label":"b","description":"d"}]},
			{"id":"2","header":"A","question":"q","multiSelect":false,"options":[{"label":"a","description":"d"},{"label":"b","description":"d"}]},
			{"id":"3","header":"A","question":"q","multiSelect":false,"options":[{"label":"a","description":"d"},{"label":"b","description":"d"}]},
			{"id":"4","header":"A","question":"q","multiSelect":false,"options":[{"label":"a","description":"d"},{"label":"b","description":"d"}]},
			{"id":"5","header":"A","question":"q","multiSelect":false,"options":[{"label":"a","description":"d"},{"label":"b","description":"d"}]}
		]}`, "1 to 4"},
		{"duplicate question id", `{"questions":[
			{"id":"q1","header":"A","question":"q1","multiSelect":false,"options":[{"label":"a","description":"d"},{"label":"b","description":"d"}]},
			{"id":"q1","header":"B","question":"q2","multiSelect":false,"options":[{"label":"a","description":"d"},{"label":"b","description":"d"}]}
		]}`, "duplicate question id"},
		{"header too long", `{"questions":[{"id":"q1","header":"ThisHeaderIsWayTooLong","question":"q","multiSelect":false,"options":[{"label":"a","description":"d"},{"label":"b","description":"d"}]}]}`, "header"},
		{"too few options", `{"questions":[{"id":"q1","header":"A","question":"q","multiSelect":false,"options":[{"label":"a","description":"d"}]}]}`, "2 to 4"},
		{"duplicate labels", `{"questions":[{"id":"q1","header":"A","question":"q","multiSelect":false,"options":[{"label":"Same","description":"d1"},{"label":"Same","description":"d2"}]}]}`, "duplicate option label"},
		{"unknown field", `{"questions":[],"extra":true}`, "unknown field"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateAskUserArgs(json.RawMessage(tc.raw))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}

	reg := NewRegistry()
	res := reg.Execute(context.Background(), "ask_user", t.TempDir(), json.RawMessage(`{"questions":[]}`))
	if res.OK || !strings.Contains(res.Output, "1 to 4") {
		t.Fatalf("Execute validation = %+v", res)
	}
}
