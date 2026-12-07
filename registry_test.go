package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestConcurrentRegistrations(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SATL_HOME", filepath.Join(dir, "state"))
	if err := os.WriteFile(filepath.Join(dir, "Tiltfile"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 10 {
		id := fmt.Sprintf("demo-%d", i)
		profile := filepath.Join(dir, id+".json")
		data := fmt.Sprintf(`{"id":%q,"cluster":%q,"tiltPort":%d}`, id, id, 18000+i)
		if err := os.WriteFile(profile, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := register(profile, ""); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	list, err := projects()
	if err != nil || len(list) != 10 {
		t.Fatalf("registry: %d projects, error %v", len(list), err)
	}
	if err := register(filepath.Join(dir, "demo-1.json"), ""); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
}
