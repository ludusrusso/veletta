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

func TestSharedProfilesRequireUniqueNamespaceAndPort(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SATL_HOME", filepath.Join(dir, "state"))
	if err := os.WriteFile(filepath.Join(dir, "Tiltfile"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		namespace string
		port      int
		ok        bool
	}{
		{"fy", 11351, true}, {"kannon", 11451, true}, {"fy", 11352, false}, {"another", 11451, false}, {"", 11500, false},
	} {
		file := filepath.Join(dir, "profile.json")
		profile := fmt.Sprintf(`{"id":"proto-%d","cluster":"satl","namespace":%q,"tiltPort":%d,"readyResources":["api"]}`, i, tc.namespace, tc.port)
		if err := os.WriteFile(file, []byte(profile), 0600); err != nil {
			t.Fatal(err)
		}
		if err := register(file, dir); (err == nil) != tc.ok {
			t.Fatalf("case %d: %v", i, err)
		}
	}
}

func TestRegisterYAMLCheckout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SATL_HOME", filepath.Join(dir, "state"))
	if err := os.WriteFile(filepath.Join(dir, "Tiltfile"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	profile := []byte("id: sample\nnamespace: fy\ncluster: satl\ntiltPort: 11351\nreadyResources: [api]\n")
	path := filepath.Join(dir, "satl.yaml")
	if err := os.WriteFile(path, profile, 0600); err != nil {
		t.Fatal(err)
	}
	if err := register(dir, ""); err != nil {
		t.Fatal(err)
	}
	list, err := projects()
	if err != nil || len(list) != 1 || list[0].Root != dir {
		t.Fatalf("registered checkouts: %v, %v", list, err)
	}
	for _, invalid := range []string{"routes: {api.fy.localhost: 3000}\n", "readyResource: [api]\n", "---\nid: another\n"} {
		if err := os.WriteFile(path, append(profile, invalid...), 0600); err != nil {
			t.Fatal(err)
		}
		if err := register(dir, ""); err == nil {
			t.Fatalf("accepted invalid YAML: %s", invalid)
		}
	}
}
