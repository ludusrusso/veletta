package project

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	list, err := managedProjects()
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
		id, namespace string
		port          int
		ok            bool
	}{
		{"fy", "fy", 11351, true}, {"kannon", "kannon", 11451, true},
		{"duplicate", "fy", 11352, false}, {"another", "another", 11451, false},
		{"sample", "", 11500, true},
	} {
		file := filepath.Join(dir, "profile.json")
		profile := fmt.Sprintf(`{"id":%q,"cluster":"veletta","namespace":%q,"tiltPort":%d,"readyResources":["api"]}`, tc.id, tc.namespace, tc.port)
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
	profile := []byte("id: sample\ntiltPort: 11351\nreadyResources: [api]\n")
	path := filepath.Join(dir, "veletta.yaml")
	if err := os.WriteFile(path, profile, 0600); err != nil {
		t.Fatal(err)
	}
	if err := register(dir, ""); err != nil {
		t.Fatal(err)
	}
	list, err := managedProjects()
	if err != nil || len(list) != 1 || list[0].Root != dir || list[0].Namespace != "sample" || list[0].Cluster != "veletta" {
		t.Fatalf("registered checkouts: %v, %v", list, err)
	}
	for _, invalid := range []string{"routes: {api.fy.localhost: 3000}\n", "links: {site: https://othersample.localhost}\n", "tiltHostname: custom.sample.localhost\n", "readyResource: [api]\n", "---\nid: another\n"} {
		if err := os.WriteFile(path, append(profile, invalid...), 0600); err != nil {
			t.Fatal(err)
		}
		if err := register(dir, ""); err == nil {
			t.Fatalf("accepted invalid YAML: %s", invalid)
		}
	}
}

func TestLifecycleCommandsAreReserved(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Tiltfile"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []Project{
		{ID: "demo", Root: root, Cluster: "demo", TiltPort: 18000},
		{ID: "demo", Root: root, Cluster: "veletta", Namespace: "demo", TiltPort: 18000, ReadyResources: []string{"api"}},
	} {
		for _, name := range []string{"start", "stop", "status", "terminate"} {
			profile.Commands = map[string][]string{name: {"external"}}
			if err := validate(profile); err == nil || !strings.Contains(err.Error(), "cannot be overridden") {
				t.Fatalf("profile %s with command %s: %v", profile.Cluster, name, err)
			}
		}
	}
}

func TestLegacyRegistrationIsInactiveUntilReplaced(t *testing.T) {
	t.Setenv("SATL_HOME", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Tiltfile"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	legacy := Project{ID: "old", Root: root, Cluster: "old-cluster", TiltPort: 18000, Commands: map[string][]string{
		"start": {"touch", "started"}, "smoke": {"touch", "tested"},
	}}
	current := Project{ID: "native", Root: root, Cluster: "current", TiltPort: 18001}
	if err := saveProjects([]Project{legacy, current}); err != nil {
		t.Fatal(err)
	}
	list, err := managedProjects()
	if err != nil || len(list) != 1 || list[0].ID != current.ID {
		t.Fatalf("active list: %+v (%v)", list, err)
	}
	for _, args := range [][]string{{"start"}, {"smoke"}, {"route", "app", "18002"}} {
		if err := Execute(append([]string{"old"}, args...)); err == nil || !strings.Contains(err.Error(), "retired") {
			t.Fatalf("legacy %v: %v", args, err)
		}
	}
	for _, name := range []string{"started", "tested"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("legacy command ran: %s", name)
		}
	}
	profile := filepath.Join(root, "veletta.yaml")
	for _, port := range []int{18001, 18003} {
		data := fmt.Sprintf("id: old\ncluster: replacement\ntiltPort: %d\ncommands: {smoke: [touch, native-tested]}\n", port)
		if err := os.WriteFile(profile, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		err := register(root, "")
		if (err != nil) != (port == 18001) {
			t.Fatalf("replace with port %d: %v", port, err)
		}
	}
	if err := Execute([]string{"old", "smoke"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "native-tested")); err != nil {
		t.Fatal(err)
	}
}
