// Package history is dscan's memory: a log of every clean and a thinned series
// of scan snapshots, kept as JSON Lines files in dscan's data directory and
// shared by the desktop sidecar, the CLI and the scheduled job. History is
// best-effort and never affects a clean: a nil *Store is valid and does
// nothing.
package history

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"syscall"
	"time"
)

const (
	cleansFile = "cleans.jsonl"
	scansFile  = "scans.jsonl"
	lockFile   = "history.lock"

	maxItems     = 500 // items kept per record, largest first
	detailCleans = 100 // newest clean records that keep their item list
	trendDays    = 730 // snapshots older than this are dropped
	daySecs      = 86400
)

// lockWait is how long a write waits for another dscan process before giving
// up: a stopped holder must not hang a scan, the sidecar or the scheduled job. A
// variable so tests can shorten it.
var lockWait = 10 * time.Second

const lockPoll = 5 * time.Millisecond

var errLocked = errors.New("history is locked by another dscan process")

// CleanItem is what happened to one item in a clean.
type CleanItem struct {
	Path   string `json:"path,omitempty"`
	Label  string `json:"label"`
	Bytes  int64  `json:"bytes"`
	Tier   string `json:"tier,omitempty"`   // SAFE | REVIEW
	Method string `json:"method,omitempty"` // remove | trash | command
	Left   int64  `json:"left,omitempty"`   // bytes still at Path after a successful remove
	Err    string `json:"err,omitempty"`    // set when the item failed
}

// Clean is one clean operation.
type Clean struct {
	At      int64       `json:"at"`     // unix seconds
	Source  string      `json:"source"` // desktop | cli | scheduled
	Tab     string      `json:"tab"`    // cleanup | projects | toolchains | map | apps
	Freed   int64       `json:"freed"`
	Trashed int64       `json:"trashed"`
	Count   int         `json:"count"` // items attempted; survives when Items is dropped
	Items   []CleanItem `json:"items,omitempty"`
}

// ScanItem is one regenerable item seen by a scan.
type ScanItem struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	Bytes int64  `json:"bytes"`
}

// Scan is the snapshot of one completed scan.
type Scan struct {
	At          int64      `json:"at"`
	Source      string     `json:"source"`
	Kind        string     `json:"kind"` // cleanup | projects
	Root        string     `json:"root,omitempty"`
	Free        int64      `json:"free"`
	Total       int64      `json:"total"`
	Reclaimable int64      `json:"reclaimable"`
	Count       int        `json:"count"`
	Items       []ScanItem `json:"items,omitempty"`
}

// Store reads and writes the history files under one directory.
type Store struct{ dir string }

// DefaultDir is dscan's data directory: os.UserConfigDir()/dscan, which is also
// the desktop app's Electron userData directory. It returns "" when history is
// switched off (DSCAN_NO_HISTORY) or no config directory can be resolved.
func DefaultDir() string {
	if os.Getenv("DSCAN_NO_HISTORY") != "" {
		return ""
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "dscan")
}

// Open returns a store for dir, or nil (history off) when dir is empty. It
// also imports the desktop app's pre-engine history.json if one is there.
func Open(dir string) *Store {
	if dir == "" {
		return nil
	}
	s := &Store{dir: dir}
	s.importLegacy()
	return s
}

// RecordClean adds a clean record and applies the clean retention rule.
func (s *Store) RecordClean(c Clean) error {
	if s == nil {
		return nil
	}
	c.Items = slices.Clone(c.Items) // the caller keeps its own order
	sort.SliceStable(c.Items, func(i, j int) bool { return c.Items[i].Bytes > c.Items[j].Bytes })
	if len(c.Items) > maxItems {
		c.Items = c.Items[:maxItems]
	}
	return update(s, cleansFile, func(recs []Clean) []Clean {
		recs = append(recs, c)
		sort.SliceStable(recs, func(i, j int) bool { return recs[i].At < recs[j].At })
		for i := 0; i < len(recs)-detailCleans; i++ {
			recs[i].Items = nil // totals are kept forever, detail only for the newest
		}
		return recs
	})
}

// RecordScan adds a snapshot and applies the snapshot retention rule.
func (s *Store) RecordScan(sc Scan) error {
	if s == nil {
		return nil
	}
	sc.Items = slices.Clone(sc.Items)
	sort.SliceStable(sc.Items, func(i, j int) bool { return sc.Items[i].Bytes > sc.Items[j].Bytes })
	if len(sc.Items) > maxItems {
		sc.Items = sc.Items[:maxItems]
	}
	return update(s, scansFile, func(recs []Scan) []Scan {
		return thin(append(recs, sc), sc.At)
	})
}

// thin keeps, per kind, the last snapshot of each UTC day for trendDays, and
// leaves the item list only on the newest snapshot of each kind. now is the time
// of the snapshot being added; anything more than a day later was stamped by a
// wrong clock and would stay "newest", hiding all regrowth, so it is dropped.
func thin(recs []Scan, now int64) []Scan {
	recs = slices.DeleteFunc(recs, func(r Scan) bool { return r.At > now+daySecs })
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].At < recs[j].At })
	type dayKey struct {
		kind string
		day  int64
	}
	lastOfDay := map[dayKey]int{}
	newest := map[string]int{}
	for i, r := range recs {
		lastOfDay[dayKey{r.Kind, r.At / daySecs}] = i
		newest[r.Kind] = i
	}
	out := recs[:0]
	for i, r := range recs {
		if lastOfDay[dayKey{r.Kind, r.At / daySecs}] != i || r.At < now-trendDays*daySecs {
			continue
		}
		if newest[r.Kind] != i {
			r.Items = nil
		}
		out = append(out, r)
	}
	return out
}

// Load returns every record, oldest first. It takes no lock: writers replace
// the files with an atomic rename, so a reader sees the old file or the new.
func (s *Store) Load() ([]Clean, []Scan) {
	if s == nil {
		return nil, nil
	}
	// Best-effort: a file that cannot be read shows as what was read of it.
	cleans, _ := readLines[Clean](filepath.Join(s.dir, cleansFile))
	scans, _ := readLines[Scan](filepath.Join(s.dir, scansFile))
	return cleans, scans
}

// Clear forgets everything. It removes only the history files, the desktop
// app's old log if it was never imported, and temp files an interrupted write
// left behind.
func (s *Store) Clear() error {
	if s == nil {
		return nil
	}
	unlock, err := s.lock(lockWait)
	if err != nil {
		return err
	}
	defer unlock()
	for _, name := range []string{cleansFile, scansFile, legacyFile} {
		if err := os.Remove(filepath.Join(s.dir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, name := range []string{cleansFile, scansFile} {
		if err := s.sweep(name); err != nil {
			return err
		}
	}
	return nil
}

// sweep removes the temp files that killed writes of name left behind. Call it
// under the lock, or it could take a live writer's file.
func (s *Store) sweep(name string) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if ok, _ := filepath.Match(name+".*.tmp", e.Name()); !ok {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, e.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// update rewrites one file under the lock: read every record, let fn change
// the list, write a temp file and rename it over the original. Nothing is
// written when the lock stays busy or the file cannot be read.
func update[T any](s *Store, name string, fn func([]T) []T) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	unlock, err := s.lock(lockWait)
	if err != nil {
		return err
	}
	defer unlock()
	_ = s.sweep(name) // leftovers only waste space
	path := filepath.Join(s.dir, name)
	recs, err := readLines[T](path)
	if err != nil {
		return err
	}
	return writeLines(path, fn(recs))
}

// lock takes an exclusive advisory lock shared by every dscan process, trying
// for at most wait (0 = once), and returns errLocked when it stays busy. If
// locking is not possible at all (missing directory, a filesystem without
// flock) the caller proceeds unlocked: losing a history line never affects user
// data.
func (s *Store) lock(wait time.Duration) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(s.dir, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}, nil
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return func() {}, nil
		}
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, errLocked
		}
		time.Sleep(lockPoll)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// readLines decodes one record per line, skipping blank and damaged lines. A
// missing file is empty; any other failure to open or read is returned.
func readLines[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []T
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var v T
			if json.Unmarshal(line, &v) == nil {
				out = append(out, v)
			}
		}
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

// writeLines replaces path atomically through a uniquely named temp file.
func writeLines[T any](path string, recs []T) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	for _, r := range recs {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
