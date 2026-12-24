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

// importLegacy converts the old file into item-less clean records, once, so an
// upgrade does not reset the all-time total. Removing the file is the claim:
// if two processes race, only the one whose Remove succeeds imports.
func (s *Store) importLegacy() {
	path := filepath.Join(s.dir, legacyFile)
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var raw []json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return // not a history array: leave it alone
	}
	var recs []Clean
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
		recs = append(recs, Clean{At: e.At, Source: "desktop", Tab: e.Tab, Freed: e.Freed, Trashed: e.Trashed, Count: e.Items})
	}
	_ = update(s, cleansFile, func(cur []Clean) []Clean {
		if os.Remove(path) != nil {
			return cur
		}
		cur = append(cur, recs...)
		sort.SliceStable(cur, func(i, j int) bool { return cur[i].At < cur[j].At })
		return cur
	})
}
