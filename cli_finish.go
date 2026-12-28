package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/serve"
)

// row is one scanned item in the three forms a command needs.
type row struct {
	item  rules.Item    // what clean.Run acts on
	dto   serve.ItemDTO // what --json prints (the sidecar's wire shape)
	label string        // what the checklist and messages show
}

// scanResult is a finished scan, ready for any output mode.
type scanResult struct {
	command     string // scan | projects | toolchains
	tab         string // the history tab a clean is recorded under
	root        string // projects: the folder searched
	disk        *engine.Disk
	rows        []row
	reclaimable int64
	text        func(w io.Writer, s scanResult) // the plain-text listing
	warning     string                          // shown in the checklist, e.g. unreadable settings
	warnings    []string                        // for --json: every reason an exclude may not hold
	snap        *history.Scan                   // history snapshot to store; nil stores none
	yesNote     string                          // extra line --yes prints after its summary
	withRisks   bool                            // projects: run the git/process check before cleaning
	// guard, set for projects under --yes, gives the reason (JSON and words) to
	// leave a row alone, or "".
	guard func(row) (string, string)
}

func (e *cliEnv) disk(path string) *engine.Disk {
	d, err := engine.DiskUsage(path)
	if err != nil {
		return nil
	}
	return &d
}

// scanCatalog is the Clean up scan: catalog caches plus the largest items.
func (e *cliEnv) scanCatalog(system bool, excludes []string) scanResult {
	items := protect(engine.ScanAll(e.goos, e.home, system, nil, nil, excludes), excludes)
	res := scanResult{command: "scan", tab: "cleanup", disk: e.disk(e.home), text: catalogText}
	for _, it := range items {
		res.rows = append(res.rows, row{item: it, dto: serve.ToDTO(it), label: it.Label})
	}
	for _, it := range engine.AutoSafeSelection(items) {
		res.reclaimable += it.Bytes
	}
	return res
}

func catalogText(w io.Writer, s scanResult) {
	if len(s.rows) == 0 {
		fmt.Fprintln(w, "Nothing found.")
		return
	}
	for _, r := range s.rows {
		line := fmt.Sprintf("%-6s %9s  %s", r.dto.Tier, humized(r.dto.Bytes), r.label)
		if r.dto.Path != "" && r.dto.Path != r.label {
			line += "  " + r.dto.Path
		}
		if why := r.item.Reason(); why != "" {
			line += "  (" + why + ")"
		}
		// A file name may hold escape sequences or newlines.
		fmt.Fprintln(w, printable(line))
	}
	fmt.Fprintf(w, "\n%s · %s reclaimable (SAFE)\n", count(len(s.rows), "item"), humized(s.reclaimable))
}

// count renders "1 item" / "3 items".
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// report is the single JSON document `--json` prints. Items use the sidecar's
// wire shape (serve.ItemDTO), so the CLI and the desktop protocol describe an
// item identically.
type report struct {
	Schema      int             `json:"schema"`  // 1; bumped only on a breaking change
	Command     string          `json:"command"` // scan | projects | toolchains
	Root        string          `json:"root,omitempty"`
	Disk        *engine.Disk    `json:"disk,omitempty"`
	Items       []serve.ItemDTO `json:"items"`
	Reclaimable int64           `json:"reclaimable"`
	Clean       *cleanReport    `json:"clean,omitempty"`    // present only with --yes
	Warnings    []string        `json:"warnings,omitempty"` // excluded folders that may not be honoured
}

// cleanReport is what `--yes` did (or, with --dry-run, would do).
type cleanReport struct {
	DryRun  bool         `json:"dryRun"`
	Freed   int64        `json:"freed"`   // bytes really hard-deleted (planned, with --dry-run)
	Trashed int64        `json:"trashed"` // bytes moved to the Trash (always 0 with --yes)
	Cleaned []string     `json:"cleaned"` // item ids
	Skipped []skipped    `json:"skipped"`
	Errors  []cleanError `json:"errors"`
	// projects only, when an artifact was eligible
	Warnings *warnings `json:"warnings,omitempty"`
}

type skipped struct {
	ID     string `json:"id"`
	Reason string `json:"reason"` // review | keep | command | in-use | tracked | not-a-project | recent
}

type cleanError struct {
	ID      string `json:"id"`
	Message string `json:"message"`
}

// autoSkipReason says why --yes leaves an item alone, or "" when it cleans it.
// It must agree with engine.AutoSafeSelection, which stays the single
// definition of the unattended set (a test pins the two together).
func autoSkipReason(it rules.Item) string {
	switch {
	case it.Tier == rules.Keep:
		return "keep"
	case it.Tier == rules.Review:
		return "review"
	case it.Path == "" || it.EffectiveMethod() != rules.Remove:
		return "command"
	}
	return ""
}

// finish turns a scan into the requested outcome:
//
//	--yes          clean the SAFE items without asking, then report
//	--json         print the report and stop
//	a terminal     open the checklist; clean what the user confirms
//	anything else  print the plain-text listing
//
// History is opened and written last, whatever the outcome: storing takes the
// history lock, and a stuck holder must delay neither a clean nor its result.
func (e *cliEnv) finish(s scanResult, m modeFlags) int {
	var ran cleanRun // stays empty when nothing was cleaned
	code := exitOK
	switch {
	case m.yes:
		ran, code = e.autoClean(s, m)
	case m.json:
		code = e.writeJSON(s, nil)
	case e.tty && len(s.rows) > 0:
		ran, code = e.interactive(s, m)
	default:
		s.text(e.stdout, s)
	}
	e.record(s, ran)
	return code
}

// cleanRun is a finished clean, as history needs it.
type cleanRun struct {
	res clean.Result
	dry bool
	at  time.Time // when it finished
}

// record stores the scan's snapshot and the clean. It does not open the store
// when there is nothing to put in it.
func (e *cliEnv) record(s scanResult, ran cleanRun) {
	// A checklist left open for a day must not displace newer scans.
	snap := s.snap != nil && e.now().Unix()-s.snap.At < 86400
	if !snap && (ran.dry || len(ran.res.Actions) == 0) {
		return
	}
	hist := e.openHist()
	if snap {
		_ = hist.RecordScan(*s.snap)
	}
	recordClean(hist, ran.res, "cli", s.tab, ran.dry, ran.at)
}

func (e *cliEnv) writeJSON(s scanResult, cr *cleanReport) int {
	doc := report{
		Schema: 1, Command: s.command, Root: s.root, Disk: s.disk,
		Items: make([]serve.ItemDTO, 0, len(s.rows)), Reclaimable: s.reclaimable, Clean: cr, Warnings: s.warnings,
	}
	for _, r := range s.rows {
		doc.Items = append(doc.Items, r.dto)
	}
	enc := json.NewEncoder(e.stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		fmt.Fprintln(e.stderr, "error:", err)
		return exitError
	}
	if cr != nil && len(cr.Errors) > 0 {
		return exitError
	}
	return exitOK
}

// autoClean is --yes: clean engine.AutoSafeSelection of the scan, nothing else.
// For projects it first drops every artifact a running process is using, since
// nobody is there to read a warning.
func (e *cliEnv) autoClean(s scanResult, m modeFlags) (cleanRun, int) {
	cr := &cleanReport{DryRun: m.dryRun, Cleaned: []string{}, Skipped: []skipped{}, Errors: []cleanError{}}
	var sel []row
	var held []rules.Item // left by a guard or in use: counted as skipped
	for _, r := range s.rows {
		if reason := autoSkipReason(r.item); reason != "" {
			cr.Skipped = append(cr.Skipped, skipped{ID: r.dto.ID, Reason: reason})
			continue
		}
		if s.guard != nil {
			if reason, why := s.guard(r); reason != "" {
				cr.Skipped = append(cr.Skipped, skipped{ID: r.dto.ID, Reason: reason})
				held = append(held, r.item)
				fmt.Fprintln(e.stderr, printable(fmt.Sprintf("dscan: skipped %s: %s", r.item.Path, why)))
				continue
			}
		}
		sel = append(sel, r)
	}

	var risks serve.Risks
	labelOf := map[string]string{}
	if s.withRisks && len(sel) > 0 {
		risks = e.checkRisks(context.Background(), sel)
		cr.Warnings = toWarnings(risks)
		inUse := map[string]bool{}
		for _, p := range risks.Procs {
			inUse[p.ItemID] = true
		}
		kept := sel[:0]
		for _, r := range sel {
			labelOf[r.dto.ID] = r.item.Path
			if inUse[r.dto.ID] {
				cr.Skipped = append(cr.Skipped, skipped{ID: r.dto.ID, Reason: "in-use"})
				held = append(held, r.item)
				continue
			}
			kept = append(kept, r)
		}
		sel = kept
	}

	items := make([]rules.Item, 0, len(sel))
	idOf := map[string]string{} // every selected item has a path
	for _, r := range sel {
		items = append(items, r.item)
		idOf[r.item.Path] = r.dto.ID
	}
	res, changed := e.cleanItems(s, items, m.dryRun)
	for _, it := range changed {
		cr.Errors = append(cr.Errors, cleanError{ID: idOf[it.Path], Message: changedMessage(it)})
	}
	ran := cleanRun{res: res, dry: m.dryRun, at: e.now()}
	res = flagSurvivors(res, m.dryRun)
	for _, a := range res.Actions {
		id := idOf[a.Item.Path]
		if a.Err != nil {
			cr.Errors = append(cr.Errors, cleanError{ID: id, Message: a.Err.Error()})
			continue
		}
		cr.Cleaned = append(cr.Cleaned, id)
	}
	// Only removes run here, so nothing is trashed. Not counted: what was
	// already gone or what the OS refused to delete.
	cr.Freed = res.FreedBytesOrPlanned(m.dryRun)

	if m.json {
		printSummary(io.Discard, e.stderr, res, m.dryRun) // the failures only
		return ran, e.writeJSON(s, cr)
	}
	if m.dryRun && s.command == "projects" {
		for _, a := range res.Actions { // in the order of the rows, as --json
			kind := filepath.Base(a.Item.Path)
			fmt.Fprintln(e.stdout, printable(fmt.Sprintf("  %9s  %-16s  %s", humized(a.Item.Bytes), kind, a.Item.Path)))
		}
	}
	summary := res
	summary.Skipped = append(slices.Clip(summary.Skipped), held...)
	printSummary(e.stdout, e.stderr, summary, m.dryRun)
	if s.yesNote != "" {
		fmt.Fprintln(e.stdout, s.yesNote)
	}
	for _, line := range riskLines(risks, labelOf) {
		fmt.Fprintln(e.stdout, "  ! "+line)
	}
	if n := countReason(cr.Skipped, "in-use"); n > 0 {
		fmt.Fprintf(e.stdout, "Skipped %s in use by running programs.\n", count(n, "artifact"))
	}
	if len(cr.Errors) > 0 {
		return ran, exitError
	}
	return ran, exitOK
}

// cleanItems is clean.Run, except that a project artifact which is no longer
// the folder the scan found is left alone, reported on stderr and returned in
// changed. Each one is checked right before its own delete: the scan may be
// minutes old, and the delete goes by path.
func (e *cliEnv) cleanItems(s scanResult, items []rules.Item, dry bool) (res clean.Result, changed []rules.Item) {
	opt := clean.Options{DryRun: dry}
	if s.command != "projects" { // a catalog path may well pass through a link
		return clean.Run(items, opt), nil
	}
	for _, it := range items {
		if changedSinceScan(it.Path) {
			changed = append(changed, it)
			fmt.Fprintln(e.stderr, printable(fmt.Sprintf("  ! %s: %s", it.Label, changedMessage(it))))
			continue
		}
		one := clean.Run([]rules.Item{it}, opt)
		res.Actions = append(res.Actions, one.Actions...)
		res.Skipped = append(res.Skipped, one.Skipped...)
		res.FreedBytes += one.FreedBytes
	}
	return res, changed
}

func changedMessage(it rules.Item) string { return it.Path + ": changed since the scan" }

// changedSinceScan reports a path that now leads somewhere else than when the
// scan found it (its folder holds no symlink then, see canonicalRoot) or is no
// longer a folder itself. A path that is gone has not changed: there is nothing
// to delete.
func changedSinceScan(path string) bool {
	parent := filepath.Dir(path)
	real, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	if real != parent {
		return true
	}
	info, err := os.Lstat(path)
	return err == nil && !info.IsDir()
}

// flagSurvivors returns res as the user should see it: clean.Run lets what the
// system forbids to delete stay without reporting it, so a removal that left
// something behind gets an error and only counts what really went. Survivors
// that hold no bytes (~/Library/Logs, an empty subfolder) are a success.
// res stays as it was: history measures what is left on its own.
func flagSurvivors(res clean.Result, dry bool) clean.Result {
	if dry {
		return res
	}
	res.Actions = slices.Clone(res.Actions)
	for i, a := range res.Actions {
		if a.Method != rules.Remove || a.Item.Path == "" {
			continue
		}
		if errors.Is(a.Err, clean.ErrRunning) {
			continue // refused before anything was touched
		}
		if a.Err != nil {
			res.Actions[i].Err = fmt.Errorf("stopped part-way, some of it may already be deleted: %w", a.Err)
			continue
		}
		left, err := sizeLeft(a.Item.Path)
		switch {
		case err != nil:
			left = a.Item.Bytes // unknown: claim nothing
		case left == 0:
			continue
		}
		left = min(left, a.Item.Bytes)
		why := "still there after the delete (permission denied, in use or recreated)"
		if left < a.Item.Bytes && !a.Gone {
			why = fmt.Sprintf("partly removed, %s left", humized(left))
		}
		res.Actions[i].Err = fmt.Errorf("%s: %s", a.Item.Path, why)
		if !a.Gone { // what was already gone was never counted
			res.FreedBytes -= left
		}
	}
	return res
}

// sizeLeft is the size of what is still at path, 0 when nothing is. Unlike
// scan.DirSize it fails when it cannot see everything.
func sizeLeft(path string) (int64, error) {
	var total int64
	err := filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			var info fs.FileInfo
			if info, err = d.Info(); err == nil {
				total += info.Size()
			}
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil // gone meanwhile
		}
		return err
	})
	return total, err
}

// interactive opens the checklist over the scan with nothing pre-selected and
// cleans what the user confirms. For projects the confirm screen first shows
// the git/process warnings for the chosen artifacts.
func (e *cliEnv) interactive(s scanResult, m modeFlags) (cleanRun, int) {
	items := make([]rules.Item, 0, len(s.rows))
	byPath := map[string]row{}
	for _, r := range s.rows {
		it := r.item
		it.Label = r.label
		items = append(items, it)
		byPath[r.item.Path] = r
	}
	var risk func(context.Context, []rules.Item) []string
	if s.withRisks {
		risk = func(ctx context.Context, sel []rules.Item) []string {
			rows := make([]row, 0, len(sel))
			labelOf := map[string]string{}
			for _, it := range sel {
				r := byPath[it.Path]
				rows = append(rows, r)
				labelOf[r.dto.ID] = r.label
			}
			return riskLines(e.checkRisks(ctx, rows), labelOf)
		}
	}
	sel, confirmed, err := e.pick(checklist{items: items, risk: risk, warning: s.warning})
	if err != nil {
		fmt.Fprintln(e.stderr, "error:", err)
		return cleanRun{}, exitError
	}
	if !confirmed {
		return cleanRun{}, exitOK
	}
	res, changed := e.cleanItems(s, sel, m.dryRun)
	ran := cleanRun{res: res, dry: m.dryRun, at: e.now()}
	res = flagSurvivors(res, m.dryRun)
	printSummary(e.stdout, e.stderr, res, m.dryRun)
	if len(changed) > 0 {
		return ran, exitError
	}
	for _, a := range res.Actions {
		if a.Err != nil {
			return ran, exitError
		}
	}
	return ran, exitOK
}
