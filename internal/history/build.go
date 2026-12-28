package history

import (
	"time"

	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/scan"
)

// NewClean turns a finished (non-dry-run) clean into a record. A successful
// trash counts as trashed, a successful remove or tool command as freed, a
// failed item as neither, and a path that was already gone is left out. For
// every removed path it also measures what is still there: removal is
// best-effort and can leave OS-protected children, and that residue is neither
// freed now nor regrowth later.
func NewClean(res clean.Result, source, tab string, at time.Time) Clean {
	c := Clean{At: at.Unix(), Source: source, Tab: tab}
	for _, a := range res.Actions {
		if a.Gone {
			continue
		}
		it := CleanItem{
			Path: a.Item.Path, Label: a.Item.Label, Bytes: a.Item.Bytes,
			Tier: a.Item.Tier.String(), Method: methodName(a.Method),
		}
		switch {
		case a.Err != nil:
			it.Err = a.Err.Error()
		case a.Method == rules.Trash:
			c.Trashed += a.Item.Bytes
		default:
			if a.Method == rules.Remove {
				it.Left, _ = scan.DirSize(a.Item.Path)
			}
			c.Freed += max(0, it.Bytes-it.Left)
		}
		c.Items = append(c.Items, it)
	}
	c.Count = len(c.Items)
	return c
}

// NewScan snapshots a completed scan. Only regenerable items are kept (SAFE,
// path-backed, hard-deleted: the same set the app pre-selects), so your own
// files and protected data never end up in the log.
func NewScan(items []rules.Item, source, kind, root string, free, total int64, at time.Time) Scan {
	sc := Scan{At: at.Unix(), Source: source, Kind: kind, Root: root, Free: free, Total: total}
	for _, it := range engine.AutoSafeSelection(items) {
		sc.Reclaimable += it.Bytes
		sc.Count++
		sc.Items = append(sc.Items, ScanItem{Path: it.Path, Label: it.Label, Bytes: it.Bytes})
	}
	return sc
}

func methodName(m rules.CleanMethod) string {
	switch m {
	case rules.Trash:
		return "trash"
	case rules.Command:
		return "command"
	default:
		return "remove"
	}
}
