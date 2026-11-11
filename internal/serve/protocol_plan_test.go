package serve

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEventPlanStageJSON(t *testing.T) {
	procs, err := json.Marshal(Event{
		Event: "cleanPlan", Tab: "projects", PlanID: "p", Stage: "procs",
		Procs:    []procInfo{{PID: 7, Name: "node", FD: "cwd", ItemID: "/r/a/node_modules"}},
		TimedOut: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"stage":"procs"`,
		`"procs":[{"pid":7,"name":"node","fd":"cwd","itemId":"/r/a/node_modules"}]`,
		`"timedOut":true`,
	} {
		if !strings.Contains(string(procs), want) {
			t.Errorf("procs stage JSON %s missing %s", procs, want)
		}
	}
	if strings.Contains(string(procs), `"git"`) || strings.Contains(string(procs), `"unavailable"`) {
		t.Errorf("empty fields must be omitted: %s", procs)
	}

	git, err := json.Marshal(Event{
		Event: "cleanPlan", Tab: "projects", PlanID: "p", Stage: "git",
		Git: []gitState{{Project: "/r/a", State: "dirty"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(git), `"git":[{"project":"/r/a","state":"dirty"}]`) {
		t.Errorf("git stage JSON = %s", git)
	}
}
