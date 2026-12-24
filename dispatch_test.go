package main

import "testing"

func TestIsServeMode(t *testing.T) {
	if !isServeMode([]string{"dscan", "serve"}) {
		t.Fatal("serve should be detected")
	}
	if isServeMode([]string{"dscan"}) {
		t.Fatal("no subcommand is not serve")
	}
	if isServeMode([]string{"dscan", "--yes"}) {
		t.Fatal("flags are not serve")
	}
}

func TestIsHistoryMode(t *testing.T) {
	if !isHistoryMode([]string{"dscan", "history"}) || !isHistoryMode([]string{"dscan", "history", "--clear"}) {
		t.Fatal("history should be detected")
	}
	if isHistoryMode([]string{"dscan"}) || isHistoryMode([]string{"dscan", "--yes"}) {
		t.Fatal("no subcommand / flags are not history")
	}
}
