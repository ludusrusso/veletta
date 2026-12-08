package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForkCannotBeForkedOrReplaced(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SATL_HOME", dir)
	p := Project{ID: "shop-2", Parent: "shop", Namespace: "shop-2", Cluster: "veletta", Root: dir, TiltPort: 11234, ReadyResources: []string{"db"}}
	if err := saveProjects([]Project{p}); err != nil {
		t.Fatal(err)
	}
	if err := RunAction("shop-2", "fork", []string{"shop-3"}); err == nil || !strings.Contains(err.Error(), "already a fork") {
		t.Fatalf("nested fork: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Tiltfile"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareForkCheckout(Project{}, p); err != nil {
		t.Fatal(err)
	}
	if err := Register(dir, ""); err == nil || !strings.Contains(err.Error(), "registered fork") {
		t.Fatalf("replace fork: %v", err)
	}
	list, err := registeredProjects()
	if err != nil || len(list) != 1 || list[0].Parent != "shop" {
		t.Fatalf("parent lost: %+v, %v", list, err)
	}
}
