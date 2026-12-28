// Package engine wires the scan → rules passes into a single ordered item list,
// shared by the TUI and the JSON serve mode. No terminal dependency.
package engine

import (
	"sort"
	"syscall"

	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/scan"
)

// ScanAll runs the catalog pass then the heuristic pass, de-duped and sorted.
// onItem (may be nil) is called for each item as it is discovered, so a UI can
// stream rows in. Catalog items stream as they are measured; heuristic (top-N)
// items stream after. cancel (may be nil) aborts the scan early, returning
// whatever was collected so far.
func ScanAll(goos, home string, system bool, onItem func(rules.Item), cancel <-chan struct{}, excludes []string) []rules.Item {
	var items []rules.Item
	covered := map[string]bool{}
	running := procSnapshot()
	ex := scan.NewExcludes(excludes)
	var skipped []string // catalog paths withheld because of an exclude
	for _, e := range rules.Catalog(goos, home) {
		if canceled(cancel) {
			break
		}
		if e.Method == rules.Command {
			it := rules.Item{
				Label: e.Label, Category: e.Category, Tier: e.Tier,
				Method: rules.Command, Command: e.Command, Source: rules.CatalogSource,
			}
			items = append(items, it)
			if onItem != nil {
				onItem(it)
			}
			continue
		}
		path := e.Expand(home)
		if ex.IsExcluded(path) || ex.CoversExcluded(path) {
			skipped = append(skipped, path)
			continue
		}
		if isDescendant(path, covered) {
			continue
		}
		size, _ := scan.DirSizeCancel(path, cancel)
		if size == 0 {
			continue
		}
		covered[path] = true
		tier, label := guardedTier(e, running)
		it := rules.Item{
			Path: path, Label: label, Bytes: size,
			Category: e.Category, Tier: tier, Method: e.Method, Source: rules.CatalogSource,
			GuardProcess: e.GuardProcess,
		}
		items = append(items, it)
		if onItem != nil {
			onItem(it)
		}
	}
	if !canceled(cancel) {
		heur := scan.TopNLargestCancel(home, 20, covered, cancel, excludes)
		// A skipped cache may live elsewhere behind a link, so that no exclude
		// is physically in the folder holding it. That folder must still not be
		// offered as a whole.
		hidden := scan.NewExcludes(skipped)
		for i := range heur {
			if hidden.CoversExcluded(heur[i].Path) {
				heur[i].Tier = rules.Keep
			}
		}
		for _, it := range heur {
			if onItem != nil {
				onItem(it)
			}
		}
		items = append(items, heur...)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Tier != items[j].Tier {
			return items[i].Tier < items[j].Tier
		}
		return items[i].Bytes > items[j].Bytes
	})
	return items
}

// canceled reports whether cancel has been closed (nil is never ready).
func canceled(cancel <-chan struct{}) bool {
	select {
	case <-cancel:
		return true
	default:
		return false
	}
}

// AutoSafeSelection picks regenerable SAFE path items (no REVIEW/KEEP, no
// tool-commands) — the set `--yes` and the GUI's default selection clean.
func AutoSafeSelection(items []rules.Item) []rules.Item {
	var out []rules.Item
	for _, it := range items {
		if it.Tier == rules.Safe && it.Path != "" && it.EffectiveMethod() == rules.Remove {
			out = append(out, it)
		}
	}
	return out
}

// Disk reports capacity for the filesystem holding a path.
type Disk struct {
	Used  int64 `json:"used"`
	Free  int64 `json:"free"`
	Total int64 `json:"total"`
}

// DiskUsage stats the filesystem at path. Works on darwin and linux (both
// expose Bsize/Blocks/Bavail on Statfs_t).
func DiskUsage(path string) (Disk, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Disk{}, err
	}
	bs := int64(st.Bsize)
	total := int64(st.Blocks) * bs
	free := int64(st.Bavail) * bs
	return Disk{Used: total - free, Free: free, Total: total}, nil
}
