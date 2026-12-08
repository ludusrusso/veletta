package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestSetupBuildsGatewayForRegisteredRootsAndExistingForks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SATL_HOME", home)
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(home, "platform")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(state, "node-id"), "node")
	write(filepath.Join(state, "kubeconfig"), "config")
	write(filepath.Join(state, "metrics-server-v0.9.1.yaml"), "")
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	write(filepath.Join(home, "kind"), "#!/bin/sh\necho veletta\n")
	write(filepath.Join(home, "docker"), "#!/bin/sh\ncase $1 in inspect) echo node;; port) echo 127.0.0.1:1234;; esac\n")
	write(filepath.Join(home, "shasum"), "#!/bin/sh\ncat >/dev/null\n")
	write(filepath.Join(home, "kubectl"), `#!/bin/sh
shift 4
case "$*" in
  *cluster.server*) echo https://127.0.0.1:1234 ;;
  "get namespaces "*) printf %s "$EXISTING_NAMESPACES" ;;
  "apply -f -" ) cat >/dev/null ;;
  "apply -f "*/gateway.yaml) cp "$3" "$SATL_HOME/rendered.yaml" ;;
  *satl-tilt-token*) echo dG9rZW4= ;;
esac
`)
	t.Setenv("EXISTING_NAMESPACES", "")
	if err := SetupPlatform(); err != nil {
		t.Fatal(err)
	}
	rendered := filepath.Join(home, "rendered.yaml")
	if _, err := os.Stat(rendered); !os.IsNotExist(err) {
		t.Fatalf("empty setup rendered a gateway: %v", err)
	}
	root := Project{ID: "shop", Namespace: "shop", Cluster: "veletta"}
	fork := Project{ID: "shop-2", Namespace: "shop-2", Cluster: "veletta", Parent: "shop"}
	if err := saveProjects([]Project{root, fork, {ID: "dedicated", Cluster: "local"}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXISTING_NAMESPACES", "shop-2\nshop\n")
	if err := SetupPlatform(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(rendered)
	if err != nil {
		t.Fatal(err)
	}
	var gateway struct {
		Spec struct {
			Listeners []struct {
				Name, Hostname string
				AllowedRoutes  struct {
					Namespaces struct {
						Selector struct {
							MatchLabels map[string]string `yaml:"matchLabels"`
						}
					}
				} `yaml:"allowedRoutes"`
			}
		}
	}
	if err := yaml.Unmarshal(data, &gateway); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"shop": "shop.localhost", "shop-sub": "*.shop.localhost", "shop-2": "shop-2.localhost", "shop-2-sub": "*.shop-2.localhost"}
	for _, l := range gateway.Spec.Listeners {
		if want[l.Name] != l.Hostname || l.AllowedRoutes.Namespaces.Selector.MatchLabels["kubernetes.io/metadata.name"] != strings.TrimSuffix(l.Name, "-sub") {
			t.Fatalf("unexpected listener: %+v", l)
		}
		delete(want, l.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing listeners: %v", want)
	}
	if _, err := os.Stat(filepath.Join(state, "shop.kubeconfig")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, "shop-2.kubeconfig")); !os.IsNotExist(err) {
		t.Fatalf("setup rewrote fork credentials: %v", err)
	}
}
