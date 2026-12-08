package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSwiftBarCount(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SATL_HOME", dir)
	for _, tc := range []struct{ registry, count string }{{"[]", "0"}, {"{", "?"}} {
		if err := os.WriteFile(filepath.Join(dir, "projects.json"), []byte(tc.registry), 0600); err != nil {
			t.Fatal(err)
		}
		args := []string{"service", "swiftbar"}
		cmd := newRootCommand(args)
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(out.String(), tc.count+" |") || !strings.Contains(out.String(), "\n---\nApri dashboard | href=http://127.0.0.1:17640/\n") {
			t.Fatalf("unexpected menu: %q", out.String())
		}
	}
}
