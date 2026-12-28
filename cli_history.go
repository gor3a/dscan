package main

import (
	"encoding/json"
	"fmt"

	"github.com/gor3a/disk-scan/internal/history"
)

// historyReport is the JSON document `dscan history --json` prints.
type historyReport struct {
	Schema  int              `json:"schema"`  // 1; bumped only on a breaking change
	Command string           `json:"command"` // history
	History *history.Summary `json:"history"` // null when history is off
}

// runHistoryCommand implements `dscan history [--json | --clear]`. It takes
// exactly these spellings instead of a flag set: --clear deletes, so an argument
// that is not understood is refused, never skipped. The store is opened only
// once the arguments are accepted.
func (e *cliEnv) runHistoryCommand(args []string) int {
	refuse := func(format string, a ...any) int {
		fmt.Fprintf(e.stderr, "dscan: "+format+"\nusage: dscan history [--json | --clear]\n", a...)
		return exitUsage
	}
	asJSON, wipe := false, false
	for _, a := range args {
		switch {
		case a == "--json" && !asJSON:
			asJSON = true
		case a == "--clear" && !wipe:
			wipe = true
		default:
			return refuse("unexpected argument %q", a)
		}
	}
	if asJSON && wipe {
		return refuse("--json and --clear are mutually exclusive")
	}
	hist := e.openHist()
	if !asJSON {
		if err := runHistory(e.stdout, hist, wipe, e.now()); err != nil {
			fmt.Fprintln(e.stderr, "dscan:", printable(err.Error())) // holds a path
			return exitError
		}
		return exitOK
	}
	doc := historyReport{Schema: 1, Command: "history"}
	if hist != nil {
		cleans, scans := hist.Load()
		sum := history.Summarize(cleans, scans, e.now())
		doc.History = &sum
	}
	enc := json.NewEncoder(e.stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		fmt.Fprintln(e.stderr, "error:", err)
		return exitError
	}
	return exitOK
}
