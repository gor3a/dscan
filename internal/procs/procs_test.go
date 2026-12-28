package procs

import "testing"

func TestParse(t *testing.T) {
	out := []byte("/usr/bin/Xcode\ncom.docker.backend\n/System/Library/Frameworks/bar\n")
	p := parse(out)
	if !p["xcode"] || !p["com.docker.backend"] || !p["bar"] {
		t.Fatalf("parse = %v", p)
	}
}

func TestMatches(t *testing.T) {
	running := map[string]bool{"com.docker.backend": true, "xcode": true}
	if !Matches("docker", running) {
		t.Error("docker should match com.docker.backend")
	}
	if !Matches("Xcode", running) {
		t.Error("Xcode should match (case-insensitive)")
	}
	if Matches("node", running) {
		t.Error("node should not match")
	}
}
