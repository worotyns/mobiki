package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestVersionFlag(t *testing.T) {
	oldVersion := version
	version = "v9.9.9-test"
	t.Cleanup(func() { version = oldVersion })

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	oldStdout := os.Stdout
	os.Stdout = w
	runErr := run([]string{"-version"})
	os.Stdout = oldStdout
	w.Close()

	out, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	if runErr != nil {
		t.Fatalf("run(-version) returned error: %v", runErr)
	}
	got := strings.TrimSpace(string(out))
	want := "mobiki v9.9.9-test"
	if got != want {
		t.Fatalf("version output = %q, want %q", got, want)
	}
}

func TestDefaultVersion(t *testing.T) {
	if version != "dev" {
		t.Fatalf("default version = %q, want %q", version, "dev")
	}
}
