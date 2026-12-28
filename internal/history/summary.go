package history

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	regrowMin = 1 << 20 // regrowth smaller than this per item is noise

	wireCleans  = 30 // recent cleans in a summary
	wireItems   = 20 // items per recent clean
	wireRegrown = 50 // regrowth rows
	wireDisk    = 90 // disk points
	wireMonths  = 12
)

// RegrownItem is one cleaned path that has content again.
type RegrownItem struct {
	Path         string `json:"path"`
	Label        string `json:"label"`
	Kind         string `json:"kind"` // which snapshot saw it: cleanup | projects
	CleanedAt    int64  `json:"cleanedAt"`
	CleanedBytes int64  `json:"cleanedBytes"` // its size when it was cleaned
	Bytes        int64  `json:"bytes"`        // how much has grown back
}

// Regrown is everything that grew back, largest first.
type Regrown struct {
	Bytes int64         `json:"bytes"`
	AsOf  int64         `json:"asOf,omitempty"` // time of the newest snapshot used
	Items []RegrownItem `json:"items,omitempty"`
}

// Month is the space freed in one calendar month.
type Month struct {
	Start   int64 `json:"start"`
	Freed   int64 `json:"freed"`
	Trashed int64 `json:"trashed"`
	Cleans  int   `json:"cleans"`
}

// DiskPoint is the disk at the time of one cleanup snapshot.
type DiskPoint struct {
	At          int64 `json:"at"`
	Free        int64 `json:"free"`
	Total       int64 `json:"total"`
	Reclaimable int64 `json:"reclaimable"`
}

// Summary is what the desktop app and `dscan history` present.
type Summary struct {
	Freed    int64       `json:"freed"`
	Trashed  int64       `json:"trashed"`
	Cleans   int         `json:"cleans"`
	Since    int64       `json:"since,omitempty"`
	Months   []Month     `json:"months"`
	Disk     []DiskPoint `json:"disk,omitempty"`
	Recent   []Clean     `json:"recent,omitempty"`
	Regrowth Regrown     `json:"regrowth"`
}

// Regrowth joins the newest snapshot of each kind with the clean records: a
// snapshot item has grown back when its path's most recent successful remove
// is older than the snapshot. What the remove left behind is subtracted.
// Trashed, command and failed items never count, and a row trashed since the
// snapshot is dropped. Of nested paths only the first one counted is kept, so
// the same bytes are not added twice.
func Regrowth(cleans []Clean, scans []Scan) Regrown {
	type cleaned struct{ at, bytes, left int64 }
	last := map[string]cleaned{}
	trashed := map[string]int64{} // latest successful trash per path
	for _, c := range cleans {
		for _, it := range c.Items {
			if it.Method == "trash" && it.Err == "" {
				trashed[it.Path] = max(trashed[it.Path], c.At)
			}
			if it.Path == "" || it.Method != "remove" || it.Err != "" {
				continue
			}
			if prev, ok := last[it.Path]; !ok || c.At >= prev.at {
				last[it.Path] = cleaned{c.At, it.Bytes, it.Left}
			}
		}
	}

	newest := map[string]Scan{}
	for _, sc := range scans {
		if cur, ok := newest[sc.Kind]; !ok || sc.At >= cur.At {
			newest[sc.Kind] = sc
		}
	}
	snaps := make([]Scan, 0, len(newest))
	for _, sc := range newest {
		snaps = append(snaps, sc)
	}
	sort.Slice(snaps, func(i, j int) bool { // newest first, so a path in two kinds uses the fresher size
		if snaps[i].At != snaps[j].At {
			return snaps[i].At > snaps[j].At
		}
		return snaps[i].Kind < snaps[j].Kind
	})

	var out Regrown
	seen := map[string]bool{}
	for _, sc := range snaps {
		if sc.At > out.AsOf {
			out.AsOf = sc.At
		}
		for _, it := range sc.Items {
			c, ok := last[it.Path]
			if !ok || seen[it.Path] || c.at >= sc.At {
				continue
			}
			seen[it.Path] = true // the freshest snapshot decides, even when it is noise
			grown := it.Bytes - c.left
			if grown < regrowMin || trashed[it.Path] >= sc.At {
				continue
			}
			if slices.ContainsFunc(out.Items, func(o RegrownItem) bool { return within(o.Path, it.Path) || within(it.Path, o.Path) }) {
				continue
			}
			out.Bytes += grown
			out.Items = append(out.Items, RegrownItem{
				Path: it.Path, Label: it.Label, Kind: sc.Kind,
				CleanedAt: c.at, CleanedBytes: c.bytes, Bytes: grown,
			})
		}
	}
	sort.Slice(out.Items, func(i, j int) bool {
		if out.Items[i].Bytes != out.Items[j].Bytes {
			return out.Items[i].Bytes > out.Items[j].Bytes
		}
		return out.Items[i].Path < out.Items[j].Path
	})
	return out
}

// within reports whether path lies below dir.
func within(path, dir string) bool {
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

// Summarize reduces the full history to what a view needs. It does not modify
// its arguments. Month boundaries use now's location.
func Summarize(cleans []Clean, scans []Scan, now time.Time) Summary {
	sum := Summary{Months: months(cleans, now), Regrowth: Regrowth(cleans, scans)}
	for _, c := range cleans {
		sum.Freed += c.Freed
		sum.Trashed += c.Trashed
		sum.Cleans++
		if sum.Since == 0 || c.At < sum.Since {
			sum.Since = c.At
		}
	}
	if len(sum.Regrowth.Items) > wireRegrown {
		sum.Regrowth.Items = sum.Regrowth.Items[:wireRegrown] // Bytes stays the full total
	}

	for _, sc := range scans {
		if sc.Kind == "cleanup" && sc.Total > 0 {
			sum.Disk = append(sum.Disk, DiskPoint{At: sc.At, Free: sc.Free, Total: sc.Total, Reclaimable: sc.Reclaimable})
		}
	}
	sort.SliceStable(sum.Disk, func(i, j int) bool { return sum.Disk[i].At < sum.Disk[j].At })
	if len(sum.Disk) > wireDisk {
		sum.Disk = sum.Disk[len(sum.Disk)-wireDisk:]
	}

	recent := append([]Clean(nil), cleans...)
	slices.Reverse(recent) // equal times: the last appended comes first
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].At > recent[j].At })
	if len(recent) > wireCleans {
		recent = recent[:wireCleans]
	}
	for i := range recent {
		if len(recent[i].Items) > wireItems {
			recent[i].Items = recent[i].Items[:wireItems] // stored largest first
		}
	}
	sum.Recent = recent
	return sum
}

// months buckets cleans into the twelve calendar months ending with now's.
func months(cleans []Clean, now time.Time) []Month {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	out := make([]Month, wireMonths)
	for i := range out {
		out[i].Start = first.AddDate(0, i-(wireMonths-1), 0).Unix()
	}
	end := first.AddDate(0, 1, 0).Unix()
	for _, c := range cleans {
		if c.At < out[0].Start || c.At >= end {
			continue
		}
		i := sort.Search(wireMonths, func(k int) bool { return out[k].Start > c.At }) - 1
		out[i].Freed += c.Freed
		out[i].Trashed += c.Trashed
		out[i].Cleans++
	}
	return out
}
