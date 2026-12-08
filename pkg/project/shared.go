package project

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

//go:embed platform
var platformAssets embed.FS

func SetupPlatform(namespaces ...string) error {
	return withLock("platform", func() error {
		dir, err := os.MkdirTemp("", "satl-setup-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		assets, err := fs.Sub(platformAssets, "platform")
		if err != nil {
			return err
		}
		if err = os.CopyFS(dir, assets); err != nil {
			return err
		}
		if len(namespaces) == 0 {
			projects, err := List()
			if err != nil {
				return err
			}
			for _, p := range projects {
				if p.Namespace != "" && p.Parent == "" && p.Cluster == "veletta" {
					namespaces = append(namespaces, p.Namespace)
				}
			}
		}
		cmd := exec.Command("bash", append([]string{filepath.Join(dir, "setup.sh")}, namespaces...)...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	})
}

func (r *projectRuntime) platformFile(name string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(r.dir)), "platform", name)
}

func (r *projectRuntime) shared(action string, args []string) error {
	if len(args) > 0 && !(action == "status" && slices.Equal(args, []string{"--json"})) && !(action == "terminate" && slices.Equal(args, []string{"--yes"})) {
		return fmt.Errorf("unsupported arguments to %s: %v", action, args)
	}
	pid, err := r.Tilt().PID()
	if err != nil {
		return err
	}
	if action == "status" {
		return r.sharedStatus(pid, len(args) > 0)
	}
	if pid != 0 {
		if err := r.Tilt().RequireOwner(r.dir, pid); err != nil {
			return err
		}
	}
	admin := []string{"kubectl", "--kubeconfig", r.platformFile("kubeconfig"), "--context", "kind-" + r.Cluster}
	lookup := func() (string, error) {
		path := `jsonpath={.metadata.name}/{.metadata.labels.satl\.local/project}`
		if r.Parent != "" {
			path += `/{.metadata.labels.veletta\.local/parent}`
		}
		c := r.cmd(append(slices.Clone(admin), "get", "namespace", r.Namespace, "--ignore-not-found", "-o", path)...)

		c.Stderr = os.Stderr
		out, err := c.Output()
		return string(out), err
	}
	owner, err := lookup()
	if err != nil {
		return fmt.Errorf("cannot inspect shared cluster (run vlt setup): %w", err)
	}
	if owner == "" && action == "start" {
		if r.Parent != "" {
			return errors.New("fork namespace is missing; terminate the fork and create a fresh copy")
		}
		if err = SetupPlatform(r.Namespace); err != nil {
			return err
		}
		owner, err = lookup()
		if err != nil {
			return err
		}
	}
	if owner == "" && pid == 0 && action != "start" {
		return r.aliases().Release()
	}
	expected := r.Namespace + "/" + r.Namespace
	if r.Parent != "" {
		expected += "/" + r.Parent
	}
	if owner != expected {
		return fmt.Errorf("missing or unmanaged namespace %q", r.Namespace)
	}
	if action == "start" {
		if pid == 0 {
			if err = r.resumeWorkloads(); err != nil {
				return err
			}
			if prepare := r.Commands["prepare"]; len(prepare) > 0 {
				if err = r.profileCommand(prepare...); err != nil {
					return err
				}
			}
			if err = r.startTilt(); err != nil {
				return err
			}
		}
		resources := make([]string, 0, len(r.ReadyResources))
		for _, name := range r.ReadyResources {
			resources = append(resources, "uiresource/"+name)
		}
		wait := []string{"tilt", "wait", "--port", strconv.Itoa(r.TiltPort), "--for=create", "--for=condition=Ready", "--timeout=15m"}
		if err = r.tool(append(wait, resources...)...); err != nil {
			return err
		}
		return r.syncSharedRoutes()
	}
	if err = r.Tilt().Stop(r.dir, pid); err != nil {
		return err
	}

	if action == "terminate" {
		err = r.tool(append(admin, "delete", "namespace", r.Namespace)...)
		if err == nil {
			err = r.clearReplicas()
		}
	} else {
		err = r.pauseWorkloads()
	}
	if err != nil {
		return err
	}
	return r.aliases().Release()
}

func (r *projectRuntime) sharedStatus(pid int, asJSON bool) error {
	state := "stopped"
	var pending []string
	if pid != 0 {
		resources, err := r.tiltResources(context.Background())
		if err != nil {
			return err
		}
		ready := map[string]bool{}
		for _, res := range resources {
			ready[res.Metadata.Name] = res.ready()
		}
		state = "ready"
		for _, name := range r.ReadyResources {
			if !ready[name] {
				pending = append(pending, name)
				state = "not-ready"
			}
		}
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"project": r.ID, "namespace": r.Namespace, "state": state, "tiltPID": pid, "pending": pending})
	}
	fmt.Println(state, strings.Join(pending, ", "))
	return nil
}

type workload struct {
	Kind     string
	Metadata struct{ Name, UID string }
	Spec     struct{ Replicas int }
}

func (r *projectRuntime) kubectl(args ...string) *exec.Cmd {
	return r.cmd(append([]string{"kubectl", "--context", "kind-" + r.Cluster, "-n", r.Namespace}, args...)...)
}

func (r *projectRuntime) clearReplicas() error {
	err := os.Remove(filepath.Join(r.dir, "replicas.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (r *projectRuntime) pauseWorkloads() error {
	path := filepath.Join(r.dir, "replicas.json")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		data, err := r.kubectl("get", "deployments,statefulsets", "-o", "json").Output()
		if err != nil {
			return err
		}
		var snapshot struct{ Items []workload }
		if err = json.Unmarshal(data, &snapshot); err != nil {
			return err
		}
		data, err = json.Marshal(snapshot.Items)
		if err != nil {
			return err
		}
		if err = os.WriteFile(path+".tmp", data, 0600); err != nil {
			return err
		}
		if err = os.Rename(path+".tmp", path); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	cmd := r.kubectl("scale", "deployments,statefulsets", "--all", "--replicas=0")
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (r *projectRuntime) resumeWorkloads() error {
	data, err := os.ReadFile(filepath.Join(r.dir, "replicas.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved []workload
	if err = json.Unmarshal(data, &saved); err != nil {
		return err
	}
	for _, w := range saved {
		resource := w.Kind + "/" + w.Metadata.Name
		uid, err := r.kubectl("get", resource, "--ignore-not-found", "-o", "jsonpath={.metadata.uid}").Output()
		if err != nil {
			return err
		}
		if string(uid) != w.Metadata.UID {
			continue
		}
		cmd := r.kubectl("scale", resource, fmt.Sprintf("--replicas=%d", w.Spec.Replicas))
		cmd.Stderr = os.Stderr
		if err = cmd.Run(); err != nil {
			return err
		}
	}
	return r.clearReplicas()
}

type tiltResource struct {
	Metadata struct{ Name string }
	Status   struct {
		Conditions []struct{ Type, Status string }
	}
}

func (res tiltResource) ready() bool {
	for _, c := range res.Status.Conditions {
		if c.Type == "Ready" {
			return c.Status == "True"
		}
	}
	return false
}

func (r *projectRuntime) tiltResources(ctx context.Context) ([]tiltResource, error) {
	out, err := r.cmdContext(ctx, "tilt", "get", "uiresources", "--port", strconv.Itoa(r.TiltPort), "-o", "json").Output()
	if err != nil {
		return nil, err
	}
	var list struct{ Items []tiltResource }
	err = json.Unmarshal(out, &list)
	return list.Items, err
}
