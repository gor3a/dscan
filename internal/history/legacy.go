package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
)

// legacyFile is the counter the desktop app kept before history moved into the
// engine: a JSON array of {at, freed, trashed, items, tab}, items being a count.
const legacyFile = "history.json"

// importLegacy converts the old file into item-less clean records, so an
// upgrade does not reset the all-time total. The old file is removed only after
// the records are safely written. A failed import is retried on the next Open,
// and records already stored are not added again.
func (s *Store) importLegacy() {
	path := filepath.Join(s.dir, legacyFile)
	if _, err := os.Stat(path); err != nil {
		return // the usual case: nothing to import, nothing to lock
	}
	// One lock from reading the old file to removing it, so a second process
	// finds it gone. update cannot be used here: it takes the lock itself. Only
	// one attempt: Open runs before cleans, so a busy lock leaves the import to
	// the next Open.
	unlock, err := s.lock(0)
	if err != nil {
		return
	}
	defer unlock()
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var raw []json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return // not a history array: leave it alone
	}
	dst := filepath.Join(s.dir, cleansFile)
	cur, err := readLines[Clean](dst)
	if err != nil {
		return
	}
	type key struct {
		at, freed, trashed int64
		count              int
		source, tab        string
	}
	keyOf := func(c Clean) key { return key{c.At, c.Freed, c.Trashed, c.Count, c.Source, c.Tab} }
	stored := map[key]bool{}
	for _, c := range cur {
		stored[keyOf(c)] = true
	}
	for _, r := range raw {
		var e struct {
			At      int64  `json:"at"`
			Freed   int64  `json:"freed"`
			Trashed int64  `json:"trashed"`
			Items   int    `json:"items"`
			Tab     string `json:"tab"`
		}
		if json.Unmarshal(r, &e) != nil || e.At <= 0 {
			continue
		}
		c := Clean{At: e.At, Source: "desktop", Tab: e.Tab, Freed: e.Freed, Trashed: e.Trashed, Count: e.Items}
		if !stored[keyOf(c)] {
			cur = append(cur, c)
		}
	}
	sort.SliceStable(cur, func(i, j int) bool { return cur[i].At < cur[j].At })
	if writeLines(dst, cur) != nil {
		return // keep history.json for the next Open
	}
	_ = os.Remove(path)
}
