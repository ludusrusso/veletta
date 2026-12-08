package routes

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestReconcileRetainsStaleAliasUntilDiscoveryIsComplete(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "route-old.localhost")
	owned := `{"hostname":"old.localhost","port":8080,"registeredAt":1}`
	if err := os.WriteFile(marker, []byte(owned), 0600); err != nil {
		t.Fatal(err)
	}
	// The live alias was replaced after Veletta recorded its ownership.
	command := func(args ...string) *exec.Cmd {
		if len(args) == 3 && args[1] == "list" {
			return exec.Command("printf", "%s", `{"routes":[{"hostname":"old.localhost","port":8080,"registeredAt":2}]}`)
		}
		t.Fatalf("unexpected alias mutation: %v", args)
		return nil
	}
	publisher := NewPublisher(dir, command)
	incomplete := errors.New("route discovery incomplete")
	if err := publisher.Reconcile(map[string]int{}, incomplete); !errors.Is(err, incomplete) {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal(err)
	}
	if err := publisher.Reconcile(map[string]int{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("stale ownership record: %v", err)
	}
}
