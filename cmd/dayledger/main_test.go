package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestMain lets the test binary stand in for the program.
func TestMain(m *testing.M) {
	if os.Getenv("DAYLEDGER_TEST_MAIN") != "" {
		main()
	}
	os.Exit(m.Run())
}

func TestClosedPipeExitsOne(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()
	defer func() { _ = writer.Close() }()
	dir := t.TempDir()
	command := exec.Command(os.Args[0], "--dir", filepath.Join(dir, "data"), "add", "x")
	command.Env = append(os.Environ(), "DAYLEDGER_TEST_MAIN=1", "TZ=UTC", "XDG_STATE_HOME="+dir)
	command.Stdout = writer
	err = command.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Errorf("a closed pipe gives %v, want exit status 1", err)
	}
}
