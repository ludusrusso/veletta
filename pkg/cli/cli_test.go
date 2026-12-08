package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ludusrusso/veletta/pkg/project"
)

func TestCLIHelpAndCompletion(t *testing.T) {
	t.Setenv("SATL_HOME", t.TempDir())
	demo := project.Project{
		ID:       "demo",
		Root:     t.TempDir(),
		Commands: map[string][]string{"smoke": {"/bin/false"}},
	}
	if err := saveProjects([]project.Project{demo}); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name string
		args []string
		want []string
	}{
		{"root", []string{"--help"}, []string{"completion", "demo", "register", "service"}},
		{"project", []string{"demo", "--help"}, []string{"smoke", "status", "terminate", "use"}},
		{"action", []string{"help", "demo", "smoke"}, []string{"vlt demo smoke [ARGS...]"}},
		{"service", []string{"service", "--help"}, []string{"install", "status", "uninstall"}},
		{"shell", []string{"completion", "bash", "--help"}, []string{"Generate the autocompletion script for the bash shell"}},
		{"project completion", []string{"__complete", "de"}, []string{"demo"}},
		{"action completion", []string{"__complete", "demo", "sm"}, []string{"smoke"}},
		{"list json", []string{"list", "--json"}, []string{`"id":"demo"`}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			root := newRootCommand(test.args)
			root.SetOut(&out)
			root.SetErr(&out)
			root.SetArgs(test.args)
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			for _, want := range test.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output does not contain %q:\n%s", want, out.String())
				}
			}
		})
	}
}

func TestCLIForwardsProfileArgumentsAndExitError(t *testing.T) {
	t.Setenv("SATL_HOME", t.TempDir())
	root := t.TempDir()
	path := filepath.Join(root, "args")
	demo := project.Project{
		ID:   "demo",
		Root: root,
		Commands: map[string][]string{
			"smoke": {"/bin/sh", "-c", `printf '%s\n' "$@" > "$0"; exit 37`, path},
		},
	}
	llm := demo
	llm.ID = "llm"
	completion := demo
	completion.ID = "completion"
	completion.Commands = map[string][]string{"bash": demo.Commands["smoke"]}
	if err := saveProjects([]project.Project{demo, llm, completion}); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct{ command, args []string }{
		{[]string{"demo", "smoke"}, []string{"--help"}},
		{[]string{"demo", "smoke"}, []string{"--flag", "value with spaces", "-v", "--", "--help", ""}},
		{[]string{"llm", "smoke"}, []string{"--help"}},
		{[]string{"completion", "bash"}, []string{"--help"}},
	} {
		err := Execute(append(test.command, test.args...))
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 37 {
			t.Fatalf("profile command returned %v, want exit error with code 37", err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.Join(test.args, "\n") + "\n"; string(got) != want {
			t.Fatalf("profile received %q, want %q", got, want)
		}
	}
}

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

func saveProjects(projects []project.Project) error {
	data, err := json.Marshal(projects)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(os.Getenv("SATL_HOME"), "projects.json"), data, 0600)
}
