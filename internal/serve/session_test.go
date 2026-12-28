package serve

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuf is a goroutine-safe output sink: Run emits from several goroutines
// while the test reads.
type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// session runs Run on a pipe so a test can send a request, wait for its
// effects, and only then send the next one. Scans are asynchronous, so writing
// scan and clean back to back races.
type session struct {
	t    *testing.T
	pw   *io.PipeWriter
	out  *syncBuf
	done chan error
}

// fakeOpts injects no-op git/process stages so tests never run real git or
// lsof unless they ask to.
func fakeOpts() serveOpts {
	return serveOpts{
		budget:  5 * time.Second,
		gitFn:   func(context.Context, []string) []gitState { return nil },
		procsFn: func(context.Context, []planItem) ([]procInfo, bool) { return nil, false },
	}
}

func newSession(t *testing.T, goos, home string) *session {
	t.Helper()
	return newSessionOpts(t, goos, home, fakeOpts())
}

func newSessionOpts(t *testing.T, goos, home string, opts serveOpts) *session {
	t.Helper()
	pr, pw := io.Pipe()
	s := &session{t: t, pw: pw, out: &syncBuf{}, done: make(chan error, 1)}
	go func() { s.done <- run(pr, s.out, goos, home, opts) }()
	return s
}

func (s *session) send(line string) {
	s.t.Helper()
	if _, err := io.WriteString(s.pw, line+"\n"); err != nil {
		s.t.Fatal(err)
	}
}

// waitCount blocks until at least n events named name have been emitted.
func (s *session) waitCount(name string, n int) {
	s.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c := 0
		for _, e := range decodeEvents(s.t, s.out.String()) {
			if e.Event == name {
				c++
			}
		}
		if c >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.t.Fatalf("timed out waiting for %d %q event(s)", n, name)
}

// finish closes the input, waits for Run to drain, and returns every event.
func (s *session) finish() []Event {
	s.t.Helper()
	_ = s.pw.Close()
	if err := <-s.done; err != nil {
		s.t.Fatal(err)
	}
	return decodeEvents(s.t, s.out.String())
}

func mkfile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}
