package project

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"
)

// The parent project lock is held by runProjectAction. Serialize namespace
// allocation and gateway changes with platform setup as well.
func forkProject(parent Project, name string) error {
	if parent.Parent != "" {
		return fmt.Errorf("%s is already a fork of %s", parent.ID, parent.Parent)
	}
	if parent.Namespace == "" || parent.Cluster != "veletta" {
		return errors.New("fork requires a shared Veletta namespace")
	}
	if !labelPattern.MatchString(name) || len(name) > 59 || name == parent.ID {
		return fmt.Errorf("invalid fork name %q", name)
	}
	err := withLock("platform", func() error {
		return withLock("registry", func() error {
			return registerFork(parent, name)
		})
	})
	if err != nil {
		return err
	}
	if err = runProjectAction(name, "start", nil); err != nil {
		return fmt.Errorf("fork %s is registered; retry with vlt %s start: %w", name, name, err)
	}
	return nil
}

func registerFork(parent Project, name string) error {
	projects, err := registeredProjects()
	if err != nil {
		return err
	}
	for _, p := range projects {
		if p.ID == name {
			return fmt.Errorf("project %q already exists", name)
		}
	}
	root, err := stateDir()
	if err != nil {
		return err
	}
	forks := filepath.Join(root, "forks")
	if err = os.MkdirAll(forks, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(forks, name+"-")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	if err = os.WriteFile(filepath.Join(dir, "Tiltfile"), []byte("allow_k8s_contexts('kind-veletta')\nk8s_yaml('stack.yaml')\n"), 0600); err != nil {
		return err
	}
	p := Project{ID: name, Parent: parent.ID, Namespace: name, Cluster: "veletta", Root: dir, Links: map[string]string{}, ReadyResources: []string{"uncategorized"}}
	for k, v := range parent.Links {
		p.Links[k] = strings.Replace(v, parent.ID+".localhost", name+".localhost", 1)
	}
	for {
		listener, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return e
		}
		p.TiltPort = listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		used := false
		for _, other := range projects {
			if other.TiltPort == p.TiltPort {
				used = true
				break
			}
		}
		if !used {
			break
		}
	}
	if parent.ForkPrepare != "" {
		selected, err := parent.selections()
		if err != nil {
			return err
		}
		p.Repositories = map[string]Repository{}
		for name, repo := range parent.Repositories {
			repo.Path, err = parent.checkout(name, selected)
			if err != nil {
				return err
			}
			p.Repositories[name] = repo
		}
	}
	if err = validate(p); err != nil {
		return err
	}
	rt, err := runtimeFor(parent)
	if err != nil {
		return err
	}
	pid, err := rt.tiltPID()
	if err != nil {
		return err
	}
	if pid != 0 {
		marker, e := os.ReadFile(filepath.Join(rt.dir, "tilt.pid"))
		if e != nil || string(marker) != strconv.Itoa(pid) {
			return errors.New("parent Tilt ownership mismatch")
		}
	}
	if err = runForkScript(root, "create", parent.ID, name, dir, strconv.Itoa(pid)); err != nil {
		return err
	}
	ready, err := os.ReadFile(filepath.Join(dir, "resources"))
	if err == nil {
		p.ReadyResources = strings.Fields(string(ready))
		err = prepareForkCheckout(parent, p)
	}
	if err == nil {
		err = saveProjects(append(projects, p))
	}
	if err != nil {
		return errors.Join(err, runForkScript(root, "discard", parent.ID, name))
	}
	keep = true
	fmt.Printf("Created %s from %s in %s\n", name, parent.ID, dir)
	return nil
}

func prepareForkCheckout(parent, child Project) error {
	data, err := yaml.Marshal(child)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(child.Root, "veletta.yaml"), data, 0600); err != nil {
		return err
	}
	if parent.ForkPrepare == "" {
		return nil
	}
	rt, err := runtimeFor(child)
	if err != nil {
		return err
	}
	return rt.tool(filepath.Join(parent.Root, parent.ForkPrepare), parent.Root, child.ID)
}

func runForkScript(root string, args ...string) error {
	script, err := platformAssets.ReadFile("prototype/platform/fork.py")
	if err != nil {
		return err
	}
	manifest, err := platformAssets.ReadFile("prototype/platform/project.yaml")
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", append([]string{"-c", string(script), filepath.Join(root, "platform"), string(manifest)}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func removeFork(p Project) error {
	root, err := stateDir()
	if err != nil {
		return err
	}
	return withLock("platform", func() error {
		if err := runForkScript(root, "discard", p.Parent, p.ID); err != nil {
			return err
		}
		return withLock("registry", func() error {
			list, err := registeredProjects()
			if err != nil {
				return err
			}
			i, err := projectIndex(list, p.ID)
			if err != nil {
				return err
			}
			return saveProjects(append(list[:i], list[i+1:]...))
		})
	})
}
