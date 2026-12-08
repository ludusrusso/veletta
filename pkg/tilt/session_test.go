package tilt

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestStopRefusesProcessWithDifferentOwnerMarker(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if err := os.WriteFile(filepath.Join(dir, "tilt.pid"), []byte("0"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (Session{}).Stop(dir, cmd.Process.Pid); err == nil {
		t.Fatal("stopped a process with a mismatched ownership marker")
	}
}
