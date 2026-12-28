package history

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// holdLock takes the history lock of dir as another dscan process would. The
// returned release may be called more than once.
func holdLock(t *testing.T, dir string) (release func()) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	release = func() { _ = f.Close() } // closing drops the lock
	t.Cleanup(release)
	return release
}

func TestOpenDoesNotWaitForTheLock(t *testing.T) {
	dir := t.TempDir()
	legacy := writeLegacy(t, dir, twoLegacy)
	release := holdLock(t, dir)

	done := make(chan struct{})
	go func() {
		defer close(done)
		Open(dir)
	}()
	waited := false
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		waited = true
	}
	_, statErr := os.Stat(legacy)
	release()
	<-done
	if waited {
		t.Fatal("Open waited for the history lock")
	}
	if statErr != nil {
		t.Fatalf("history.json must stay until it is imported: %v", statErr)
	}
	if cleans, _ := Open(dir).Load(); len(cleans) != 2 {
		t.Fatalf("the next Open must import, got %+v", cleans)
	}
}

func TestWritesGiveUpOnAHeldLock(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	if err := s.RecordClean(Clean{At: 1, Freed: 1, Count: 1}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, cleansFile)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old := lockWait
	lockWait = 50 * time.Millisecond
	t.Cleanup(func() { lockWait = old })
	release := holdLock(t, dir)

	for name, write := range map[string]func() error{
		"RecordClean": func() error { return s.RecordClean(Clean{At: 2, Freed: 2, Count: 1}) },
		"RecordScan":  func() error { return s.RecordScan(Scan{At: 2, Kind: "cleanup"}) },
		"Clear":       s.Clear,
	} {
		errc := make(chan error, 1)
		go func() { errc <- write() }()
		select {
		case err := <-errc:
			if err == nil {
				t.Errorf("%s must report that the lock is busy", name)
			}
		case <-time.After(5 * time.Second):
			release()
			t.Fatalf("%s waited past the limit", name)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("nothing may be written without the lock: %v, %q", err, after)
	}
	if _, err := os.Stat(filepath.Join(dir, scansFile)); !os.IsNotExist(err) {
		t.Errorf("no snapshot may be written without the lock: %v", err)
	}
	release()
	if err := s.RecordClean(Clean{At: 2, Freed: 2, Count: 1}); err != nil {
		t.Fatalf("a free lock works again: %v", err)
	}
}
