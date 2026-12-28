package main

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/scan"
	"github.com/gor3a/disk-scan/internal/serve"
	"github.com/gor3a/disk-scan/internal/toolchains"
)

func (e *cliEnv) runToolchains(args []string) int {
	fs := e.newFlagSet("dscan toolchains", "dscan toolchains [flags]")
	var mode modeFlags
	mode.register(fs)
	var scope scopeFlags
	scope.register(fs)
	var names stringList
	fs.Var(&names, "toolchain", "only toolchains whose name contains this, e.g. nvm (repeatable)")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return usageExit(err)
	}
	if why := scope.conflict(); why != "" {
		return e.usageError(fs, "%s", why)
	}
	if len(pos) > 0 {
		return e.usageError(fs, "unexpected argument %q", pos[0])
	}
	excludes, warning, warnings, err := e.excludes(fs, scope, e.home, mode.yes)
	if err != nil {
		fmt.Fprintln(e.stderr, "dscan:", printable(err.Error()))
		return exitError
	}
	res := e.scanToolchains(names, excludes)
	res.warning, res.warnings = warning, warnings
	return e.finish(res, mode)
}

// scanToolchains lists installed toolchain versions. names (when non-empty)
// keeps only toolchains whose name contains one of them, ignoring case. The
// toolchain scan takes no excludes, so they are applied here, with the matcher
// the desktop app uses: a version inside an excluded folder, or holding one, is
// left out.
func (e *cliEnv) scanToolchains(names, excludes []string) scanResult {
	var vs []toolchains.Version
	installed, matched := false, false
	ex := scan.NewExcludes(excludes)
	toolchains.ScanAll(e.goos, e.home, func(v toolchains.Version) {
		installed = true
		if len(names) > 0 && !matchesAny(v.Toolchain, names) {
			return
		}
		matched = true
		if ex.IsExcluded(v.Path) || ex.CoversExcluded(v.Path) {
			return
		}
		vs = append(vs, v)
	}, nil)
	sort.Slice(vs, func(i, j int) bool {
		if vs[i].Toolchain != vs[j].Toolchain {
			return vs[i].Toolchain < vs[j].Toolchain
		}
		return toolchains.CompareVersions(vs[i].Version, vs[j].Version) > 0 // newest first
	})

	res := scanResult{command: "toolchains", tab: "toolchains", disk: e.disk(e.home), text: toolchainsText}
	for _, v := range vs {
		it, dto := serve.ToolchainItem(v)
		kept := protect([]rules.Item{it}, excludes)
		if len(kept) == 0 {
			continue
		}
		it = kept[0]
		dto.Tier, dto.Selectable = it.Tier.String(), it.Selectable()
		res.rows = append(res.rows, row{item: it, dto: dto, label: v.Toolchain + " " + v.Version})
		if it.Tier == rules.Review {
			res.reclaimable += it.Bytes
		}
	}
	if installed && !matched {
		res.text = func(w io.Writer, _ scanResult) {
			fmt.Fprintln(w, printable("No toolchain matches --toolchain "+strings.Join(names, " or --toolchain ")+"."))
		}
	}
	if len(res.rows) > 0 {
		res.yesNote = "Toolchain versions are REVIEW items and --yes only cleans SAFE items, so nothing was cleaned.\n" +
			"Run `dscan toolchains` in a terminal to choose the versions to remove."
	}
	return res
}

func matchesAny(name string, needles []string) bool {
	name = strings.ToLower(name)
	for _, n := range needles {
		if strings.Contains(name, strings.ToLower(n)) {
			return true
		}
	}
	return false
}

func toolchainsText(w io.Writer, s scanResult) {
	if len(s.rows) == 0 {
		fmt.Fprintln(w, "No toolchains found.")
		return
	}
	type group struct {
		kept, all int
		reclaim   int64
	}
	groups := map[string]*group{}
	for _, r := range s.rows {
		g := groups[r.dto.Kind]
		if g == nil {
			g = &group{}
			groups[r.dto.Kind] = g
		}
		g.all++
		if r.dto.Tier == "KEEP" {
			g.kept++
		} else {
			g.reclaim += r.dto.Bytes
		}
	}
	last := ""
	for i, r := range s.rows {
		if i == 0 || r.dto.Kind != last {
			last = r.dto.Kind
			g := groups[last]
			fmt.Fprintln(w, printable(fmt.Sprintf("%s  keeping %d of %d · %s reclaimable", last, g.kept, g.all, humized(g.reclaim))))
		}
		line := fmt.Sprintf("  %-6s %-22s %9s", r.dto.Tier, r.dto.Label, humized(r.dto.Bytes))
		if r.item.Selectable() && r.item.EffectiveMethod() == rules.Command { // iOS runtimes
			line += "  removed with simctl, permanent"
		}
		fmt.Fprintln(w, printable(line))
	}
	fmt.Fprintf(w, "\n%s in %s · %s reclaimable\n", count(len(s.rows), "version"), count(len(groups), "toolchain"), humized(s.reclaimable))
}
