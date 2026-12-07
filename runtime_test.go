package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeCommandUsesPrivateKubeconfig(t *testing.T) {
	t.Setenv("SATL_HOME", t.TempDir())
	t.Setenv("KUBECONFIG", "some-other-cluster")
	root := t.TempDir()
	p := Project{ID: "test", Root: root, Commands: map[string][]string{"where": {"sh", "-c", "printf %s \"$KUBECONFIG\" > cluster"}}}
	r, err := runtimeFor(p)
	if err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(r.dir, "kubeconfig")
	if err = os.WriteFile(private, []byte("apiVersion: v1"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, want string }{{"native", private}, {"adapter", "some-other-cluster"}} {
		if test.name == "adapter" {
			p.Commands["start"] = []string{"true"}
		}
		if err := runProject(p, "where", nil); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(root, "cluster"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != test.want {
			t.Fatalf("%s command saw %s, expected %s", test.name, got, test.want)
		}
	}
}
