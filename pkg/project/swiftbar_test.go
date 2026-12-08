package project

import (
	"bytes"
	"net"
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

func TestSwiftBarActiveProjectWithUnavailableRoutes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SATL_HOME", dir)
	t.Setenv("PATH", dir)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for file, body := range map[string]string{
		"Tiltfile": "",
		"tilt":     "#!/bin/sh\ncase $2 in tiltfile) echo \"$PWD/Tiltfile\";; session) echo 42;; esac\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	p := Project{ID: "demo", Root: dir, Namespace: "demo", TiltPort: listener.Addr().(*net.TCPAddr).Port,
		Links: map[string]string{"Tilt UI": "https://tilt.demo.localhost:443/", "Site": "https://demo.localhost"}}
	if err := saveProjects([]Project{p}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := writeSwiftBar(&out); err != nil {
		t.Fatal(err)
	}
	menu := out.String()
	if !strings.HasPrefix(menu, "1 |") || strings.Count(menu, "https://tilt.demo.localhost") != 1 || !strings.Contains(menu, "--Tilt UI |") || !strings.Contains(menu, "--Route non disponibili") {
		t.Fatal(menu)
	}
	delete(p.Links, "Tilt UI")
	if err := saveProjects([]Project{p}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := writeSwiftBar(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--tilt.demo.localhost | href=https://tilt.demo.localhost") {
		t.Fatal(out.String())
	}
}
