package project

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestUseSelectsWorktreeForCommandsAndPreservesOtherRepositories(t *testing.T) {
	t.Setenv("SATL_HOME", t.TempDir())
	t.Setenv("SATL_REPO_API_SERVER", "/stale")
	root := t.TempDir()
	path := filepath.Join(root, "dirty checkout")
	for _, dir := range []string{root, path} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	p := Project{ID: "demo", TiltPort: port, Root: root, Repositories: map[string]Repository{
		"api-server": {Path: ".", Marker: "go.mod", Resources: []string{"api", "worker"}},
		"www":        {Path: "www", Resources: []string{"web"}},
	}, Commands: map[string][]string{"probe": {"sh", "-c", `printf '%s\n%s' "$SATL_REPO_API_SERVER" "$SATL_REPO_WWW" > resolved`}}}
	// Migrate the JSON-compatible YAML written by older project checkouts.
	if err := os.WriteFile(filepath.Join(root, repositoryFile), []byte(`{"repositories":{"www":"/other/www"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ target, expected string }{{path, path}, {"--default", root}} {
		if err := runProject(p, "use", []string{"api-server", tc.target}); err != nil {
			t.Fatal(err)
		}
		if err := runProject(p, "use", []string{"api-server", t.TempDir()}); err == nil {
			t.Fatal("accepted wrong checkout")
		}
		if err := runProject(p, "probe", nil); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(root, "resolved"))
		if err != nil || string(got) != tc.expected+"\n/other/www" {
			t.Fatalf("paths %q, err %v", got, err)
		}
	}
	s, err := p.selections()
	if err != nil || len(s.Repositories) != 1 {
		t.Fatalf("overrides after reset: %+v (%v)", s, err)
	}
}

func TestUsePreservesMalformedOverrides(t *testing.T) {
	t.Setenv("SATL_HOME", t.TempDir())
	root := t.TempDir()
	name := filepath.Join(root, repositoryFile)
	p := Project{ID: "demo", Root: root, Repositories: map[string]Repository{"api": {Path: ".", Resources: []string{"api"}}}}
	for _, invalid := range []string{"repositories: [", "repository: {}", "repositories: {}\n---\nwrong: true", "repositories: {stale: /tmp}"} {
		if err := os.WriteFile(name, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if err := runProject(p, "use", []string{"api", root}); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
		got, err := os.ReadFile(name)
		if string(got) != invalid || err != nil {
			t.Fatalf("damaged overrides: %q, %v", got, err)
		}
	}
}
