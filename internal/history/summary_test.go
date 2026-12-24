package history

import (
	"fmt"
	"testing"
	"time"
)

const mib = int64(1 << 20)

func rm(path string, bytes, left int64) CleanItem {
	return CleanItem{Path: path, Label: path, Bytes: bytes, Method: "remove", Left: left}
}

func TestRegrowth(t *testing.T) {
	cleans := []Clean{
		{At: 100, Items: []CleanItem{
			rm("/back", 900*mib, 0),         // comes back: counts
			rm("/residue", 500*mib, 40*mib), // 41 MiB there, 40 were never removed: under 1 MiB of growth
			rm("/tiny", 300*mib, 0),         // 512 KiB back: noise
			rm("/twice", 100*mib, 0),        // superseded by the clean at 300
			{Path: "/trashed", Label: "t", Bytes: 800 * mib, Method: "trash"},
			{Path: "/failed", Label: "f", Bytes: 800 * mib, Method: "remove", Err: "busy"},
		}},
		{At: 300, Items: []CleanItem{rm("/twice", 70*mib, 0)}},
		{At: 900, Items: []CleanItem{rm("/later", 50*mib, 0)}}, // cleaned after the snapshot
	}
	scans := []Scan{
		{At: 50, Kind: "cleanup", Items: []ScanItem{{Path: "/back", Label: "back", Bytes: 999 * mib}}}, // not the newest
		{At: 500, Kind: "cleanup", Items: []ScanItem{
			{Path: "/back", Label: "back", Bytes: 200 * mib},
			{Path: "/residue", Label: "residue", Bytes: 41*mib - 1},
			{Path: "/tiny", Label: "tiny", Bytes: mib / 2},
			{Path: "/twice", Label: "twice", Bytes: 30 * mib},
			{Path: "/trashed", Label: "t", Bytes: 800 * mib},
			{Path: "/failed", Label: "f", Bytes: 800 * mib},
			{Path: "/later", Label: "later", Bytes: 60 * mib},
			{Path: "/never-cleaned", Label: "n", Bytes: 700 * mib},
			{Path: "/both", Label: "both", Bytes: 10 * mib},
		}},
		{At: 400, Kind: "projects", Items: []ScanItem{
			{Path: "/proj/node_modules", Label: "proj", Bytes: 80 * mib},
			{Path: "/both", Label: "both", Bytes: 10 * mib},
		}},
	}
	cleans = append(cleans, Clean{At: 200, Items: []CleanItem{rm("/proj/node_modules", 90*mib, 0), rm("/both", 20*mib, 0)}})

	got := Regrowth(cleans, scans)

	want := []struct {
		path, kind     string
		bytes, at, was int64
	}{
		{"/back", "cleanup", 200 * mib, 100, 900 * mib},
		{"/proj/node_modules", "projects", 80 * mib, 200, 90 * mib},
		{"/twice", "cleanup", 30 * mib, 300, 70 * mib},
		{"/both", "cleanup", 10 * mib, 200, 20 * mib}, // seen in two kinds, counted once (newest snapshot)
	}
	if len(got.Items) != len(want) {
		t.Fatalf("want %d rows, got %+v", len(want), got.Items)
	}
	var sum int64
	for i, w := range want {
		g := got.Items[i]
		if g.Path != w.path || g.Kind != w.kind || g.Bytes != w.bytes || g.CleanedAt != w.at || g.CleanedBytes != w.was {
			t.Errorf("row %d: want %+v, got %+v", i, w, g)
		}
		sum += w.bytes
	}
	if got.Bytes != sum || got.AsOf != 500 {
		t.Errorf("total=%d (want %d) asOf=%d (want 500)", got.Bytes, sum, got.AsOf)
	}
}

func TestRegrowthWithNothing(t *testing.T) {
	if got := Regrowth(nil, nil); got.Bytes != 0 || len(got.Items) != 0 || got.AsOf != 0 {
		t.Fatalf("empty history has no regrowth: %+v", got)
	}
}

func TestSummarize(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	at := func(y int, m time.Month, d int) int64 { return time.Date(y, m, d, 9, 0, 0, 0, time.UTC).Unix() }
	var cleans []Clean
	cleans = append(cleans, Clean{At: at(2025, 10, 1), Freed: 1000, Count: 3})                                               // before the 12-month window
	cleans = append(cleans, Clean{At: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Unix(), Freed: 50, Trashed: 5, Count: 1}) // first second of November
	cleans = append(cleans, Clean{At: at(2026, 10, 31), Freed: 7, Count: 1})
	big := Clean{At: at(2026, 11, 10), Freed: 600, Count: 40}
	for i := 0; i < 40; i++ {
		big.Items = append(big.Items, CleanItem{Path: "/p", Label: "p", Bytes: int64(40 - i), Method: "remove"})
	}
	cleans = append(cleans, big)
	for i := 0; i < 40; i++ { // more than the wire cap, all in December 2025
		cleans = append(cleans, Clean{At: at(2025, 12, 1) + int64(i), Freed: 1, Count: 1})
	}
	scans := []Scan{
		{At: 10, Kind: "cleanup", Free: 100, Total: 500, Reclaimable: 9},
		{At: 20, Kind: "projects", Free: 1, Total: 500, Reclaimable: 1},
		{At: 30, Kind: "cleanup", Free: 150, Total: 500, Reclaimable: 4},
		{At: 40, Kind: "cleanup"}, // no disk info: skipped
	}

	sum := Summarize(cleans, scans, now)

	if sum.Freed != 1000+50+7+600+40 || sum.Trashed != 5 || sum.Cleans != 44 || sum.Since != at(2025, 10, 1) {
		t.Fatalf("all-time totals wrong: %+v", sum)
	}
	if len(sum.Months) != 12 {
		t.Fatalf("want 12 month buckets, got %d", len(sum.Months))
	}
	if first := time.Unix(sum.Months[0].Start, 0).UTC(); first.Year() != 2025 || first.Month() != time.December || first.Day() != 1 {
		t.Errorf("window should start on 2025-12-01, got %v", first)
	}
	nov, oct, dec := sum.Months[11], sum.Months[10], sum.Months[0]
	if nov.Freed != 650 || nov.Trashed != 5 || nov.Cleans != 2 {
		t.Errorf("November bucket (boundary clean belongs here): %+v", nov)
	}
	if oct.Freed != 7 || oct.Cleans != 1 {
		t.Errorf("October bucket: %+v", oct)
	}
	if dec.Cleans != 40 {
		t.Errorf("December 2025 bucket: %+v", dec)
	}
	if len(sum.Recent) != 30 || sum.Recent[0].At != at(2026, 11, 10) {
		t.Fatalf("recent is newest first and capped at 30: n=%d first=%d", len(sum.Recent), sum.Recent[0].At)
	}
	if n := len(sum.Recent[0].Items); n != 20 || sum.Recent[0].Count != 40 {
		t.Errorf("recent items are capped at 20, count stays: n=%d count=%d", n, sum.Recent[0].Count)
	}
	if len(cleans[3].Items) != 40 || cleans[0].At != at(2025, 10, 1) {
		t.Errorf("Summarize must not modify its input: items=%d first=%d", len(cleans[3].Items), cleans[0].At)
	}
	if len(sum.Disk) != 2 || sum.Disk[0].Free != 100 || sum.Disk[1].Free != 150 || sum.Disk[1].Reclaimable != 4 {
		t.Errorf("disk points come from cleanup snapshots with disk info, oldest first: %+v", sum.Disk)
	}
}

func TestRegrowthFresherSnapshotDecides(t *testing.T) {
	cleans := []Clean{{At: 100, Items: []CleanItem{rm("/both", 90*mib, 0)}}}
	scans := []Scan{
		{At: 200, Kind: "projects", Items: []ScanItem{{Path: "/both", Label: "both", Bytes: 80 * mib}}},
		{At: 300, Kind: "cleanup", Items: []ScanItem{{Path: "/both", Label: "both", Bytes: mib / 2}}},
	}
	if got := Regrowth(cleans, scans); got.Bytes != 0 || len(got.Items) != 0 {
		t.Fatalf("the older, larger size must not be reported: %+v", got)
	}
}

func TestRegrowthBoundaries(t *testing.T) {
	cleans := []Clean{
		{At: 100, Items: []CleanItem{rm("/exact", 9*mib, 0), rm("/exact-left", 9*mib, 3*mib)}},
		{At: 200, Items: []CleanItem{rm("/same-second", 9*mib, 0)}},
	}
	scans := []Scan{{At: 200, Kind: "cleanup", Items: []ScanItem{
		{Path: "/exact", Label: "e", Bytes: mib},
		{Path: "/exact-left", Label: "l", Bytes: 4 * mib},
		{Path: "/same-second", Label: "s", Bytes: 5 * mib},
	}}}
	got := Regrowth(cleans, scans)
	if len(got.Items) != 2 || got.Items[0].Path != "/exact" || got.Items[1].Path != "/exact-left" || got.Bytes != 2*mib {
		t.Fatalf("exactly 1 MiB counts, a clean at the snapshot's time is not older: %+v", got)
	}
}

func TestSummarizeCapsRegrowthAndDisk(t *testing.T) {
	clean := Clean{At: 1}
	snap := Scan{At: 200, Kind: "cleanup", Total: 500}
	var want int64
	for i := 0; i <= wireRegrown; i++ {
		path, size := fmt.Sprintf("/p%02d", i), int64(i+1)*mib // /p00 is the smallest
		clean.Items = append(clean.Items, rm(path, size, 0))
		snap.Items = append(snap.Items, ScanItem{Path: path, Label: path, Bytes: size})
		want += size
	}
	var scans []Scan
	for i := 0; i < wireDisk; i++ {
		scans = append(scans, Scan{At: int64(10 + i), Kind: "cleanup", Total: 500})
	}
	scans = append(scans, snap) // 91 points; snap is the newest, as only that one keeps items

	sum := Summarize([]Clean{clean}, scans, time.Unix(1000, 0).UTC())

	rows := sum.Regrowth.Items
	if len(rows) != 50 || rows[0].Path != "/p50" || rows[49].Path != "/p01" {
		t.Fatalf("want the 50 largest rows, got %d: %+v", len(rows), rows)
	}
	if sum.Regrowth.Bytes != want {
		t.Errorf("total covers all rows: got %d want %d", sum.Regrowth.Bytes, want)
	}
	if len(sum.Disk) != 90 || sum.Disk[0].At != 11 || sum.Disk[89].At != 200 {
		t.Errorf("want the newest 90 disk points, got %d: %+v", len(sum.Disk), sum.Disk)
	}
}

func TestSummarizeEqualTimesNewestAppendedFirst(t *testing.T) {
	cleans := []Clean{{At: 5, Freed: 1}, {At: 5, Freed: 2}, {At: 4, Freed: 3}, {At: 5, Freed: 4}}
	got := Summarize(cleans, nil, time.Unix(1000, 0).UTC()).Recent
	for i, want := range []int64{4, 2, 1, 3} {
		if got[i].Freed != want {
			t.Fatalf("row %d: want %d, got %+v", i, want, got)
		}
	}
	if cleans[0].Freed != 1 || cleans[3].Freed != 4 {
		t.Errorf("Summarize must not reorder its input: %+v", cleans)
	}
}

func TestSummarizeMonthsFollowNowsZone(t *testing.T) {
	zone := time.FixedZone("UTC+3", 3*3600)
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, zone)
	// 22:00 UTC on 31 October is already 1 November in this zone.
	cleans := []Clean{{At: time.Date(2026, 10, 31, 22, 0, 0, 0, time.UTC).Unix(), Freed: 7}}
	got := Summarize(cleans, nil, now).Months
	if got[11].Freed != 7 || got[10].Freed != 0 {
		t.Fatalf("clean belongs to November: oct=%+v nov=%+v", got[10], got[11])
	}
}

func TestRegrowthCountsNestedFoldersOnce(t *testing.T) {
	cleans := []Clean{{At: 100, Items: []CleanItem{
		rm("/h/.gradle", 900*mib, 0), rm("/h/.gradle/caches", 800*mib, 0), rm("/h/.gradle-x", 9*mib, 0),
	}}}
	snap := func(at int64, kind string, items ...ScanItem) Scan { return Scan{At: at, Kind: kind, Items: items} }
	caches := ScanItem{Path: "/h/.gradle/caches", Label: "Gradle caches", Bytes: 500 * mib}
	whole := ScanItem{Path: "/h/.gradle", Label: ".gradle", Bytes: 510 * mib}
	sibling := ScanItem{Path: "/h/.gradle-x", Label: "x", Bytes: 5 * mib} // a shared prefix is not nesting

	got := Regrowth(cleans, []Scan{snap(300, "cleanup", caches), snap(200, "projects", whole, sibling)})
	if len(got.Items) != 2 || got.Items[0].Path != caches.Path || got.Items[1].Path != sibling.Path || got.Bytes != 505*mib {
		t.Errorf("ancestor after descendant: want the fresher row and the sibling, got %+v", got)
	}
	got = Regrowth(cleans, []Scan{snap(200, "cleanup", caches), snap(300, "projects", whole)})
	if len(got.Items) != 1 || got.Items[0].Path != whole.Path || got.Bytes != 510*mib {
		t.Errorf("descendant after ancestor: want the fresher row only, got %+v", got)
	}
}

func TestRegrowthHidesWhatWasTrashedSince(t *testing.T) {
	trashed := func(at int64, err string) Clean {
		return Clean{At: at, Items: []CleanItem{{Path: "/a", Label: "a", Bytes: 9 * mib, Method: "trash", Err: err}}}
	}
	removed := Clean{At: 1, Items: []CleanItem{rm("/a", 9*mib, 0)}}
	scans := []Scan{{At: 5, Kind: "cleanup", Items: []ScanItem{{Path: "/a", Label: "a", Bytes: 9 * mib}}}}
	for _, c := range []struct {
		name   string
		cleans []Clean
		rows   int
	}{
		{"trashed after the snapshot", []Clean{removed, trashed(6, "")}, 0},
		{"trashed in the same second", []Clean{removed, trashed(5, "")}, 0},
		{"trashed before the snapshot", []Clean{removed, trashed(4, "")}, 1},
		{"failed trash", []Clean{removed, trashed(6, "busy")}, 1},
		{"a trash alone starts nothing", []Clean{trashed(2, "")}, 0},
	} {
		if got := Regrowth(c.cleans, scans); len(got.Items) != c.rows {
			t.Errorf("%s: want %d rows, got %+v", c.name, c.rows, got)
		}
	}
}
