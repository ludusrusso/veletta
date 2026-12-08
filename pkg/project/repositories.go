package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	yaml "go.yaml.in/yaml/v3"
)

type Repository struct {
	Path      string   `json:"path" yaml:"path"`
	Marker    string   `json:"marker,omitempty" yaml:"marker,omitempty"`
	Resources []string `json:"resources" yaml:"resources"`
}

const repositoryFile = "satl-repositories.yaml"

type selections struct {
	Repositories map[string]string `yaml:"repositories"`
}

func validateRepositories(p Project) error {
	for name, repo := range p.Repositories {
		if !labelPattern.MatchString(name) || repo.Path == "" || len(repo.Resources) == 0 {
			return fmt.Errorf("repository %q needs a DNS-label name, a default path and Tilt resources", name)
		}
		if repo.Marker != "" && !filepath.IsLocal(repo.Marker) {
			return fmt.Errorf("repository %s marker must be relative to its checkout", name)
		}
		for _, resource := range repo.Resources {
			if !labelPattern.MatchString(resource) {
				return fmt.Errorf("invalid Tilt resource %q in repository %s", resource, name)
			}
		}
	}
	return nil
}

func (p Project) selections() (selections, error) {
	s := selections{Repositories: map[string]string{}}
	f, err := os.Open(filepath.Join(p.Root, repositoryFile))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err = dec.Decode(&s); err != nil && err != io.EOF {
		return s, fmt.Errorf("%s: %w", f.Name(), err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return s, fmt.Errorf("unexpected data after %s", f.Name())
	}
	if s.Repositories == nil {
		s.Repositories = map[string]string{}
	}
	for name, path := range s.Repositories {
		if _, ok := p.Repositories[name]; !ok || !(filepath.IsAbs(path) || strings.HasPrefix(path, "~/")) {
			return s, fmt.Errorf("invalid repository override %q in %s", name, f.Name())
		}
	}
	return s, nil
}

func (p Project) checkout(name string, s selections) (string, error) {
	path := s.Repositories[name]
	if path == "" {
		path = p.Repositories[name].Path
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, path[2:])
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(p.Root, path)
	}
	return filepath.Clean(path), nil
}

func (r *projectRuntime) profileCommand(argv ...string) error {
	if len(r.Repositories) == 0 {
		return r.tool(argv...)
	}
	s, err := r.selections()
	if err != nil {
		return err
	}
	cmd := r.cmd(argv...)
	env := cmd.Environ()
	for name := range r.Repositories {
		path, err := r.checkout(name, s)
		if err != nil {
			return err
		}
		key := "SATL_REPO_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
		env = append(env, key+"="+path)
	}
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func (r *projectRuntime) use(args []string) error {
	if len(r.Repositories) == 0 {
		return fmt.Errorf("project %s declares no repositories in veletta.yaml", r.ID)
	}
	s, err := r.selections()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		for _, name := range slices.Sorted(maps.Keys(r.Repositories)) {
			path, err := r.checkout(name, s)
			if err != nil {
				return err
			}
			fmt.Printf("%s\t%s\t%s\n", name, path, strings.Join(r.Repositories[name].Resources, ", "))
		}
		return nil
	}
	if len(args) != 2 || args[1] == "" {
		return errors.New("usage: vlt PROJECT use [REPOSITORY PATH | REPOSITORY --default]")
	}
	name, target := args[0], args[1]
	repo, ok := r.Repositories[name]
	if !ok {
		return fmt.Errorf("unknown repository %q (see vlt %s use)", name, r.ID)
	}
	before := s.Repositories[name]
	if target == "--default" {
		delete(s.Repositories, name)
	} else {
		path, err := filepath.Abs(target)
		if err != nil {
			return err
		}
		s.Repositories[name] = path
	}
	path, err := r.checkout(name, s)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("checkout %s must be a directory", path)
	}
	if repo.Marker != "" {
		info, err = os.Stat(filepath.Join(path, repo.Marker))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("expected %s in %s for repository %s", repo.Marker, path, name)
		}
	}
	pid, err := r.Tilt().PID()
	if err != nil {
		return err
	}
	file := filepath.Join(r.Root, repositoryFile)
	if before != s.Repositories[name] {
		if err = s.save(file); err != nil {
			return err
		}
	}
	fmt.Printf("%s → %s\nTilt: %s\n", name, path, strings.Join(repo.Resources, ", "))
	if pid == 0 {
		return nil
	}
	var changed time.Time
	if info, err := os.Stat(file); err == nil {
		changed = info.ModTime().Truncate(time.Microsecond)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := r.waitForCheckout(repo.Resources, changed); err != nil {
		return fmt.Errorf("%s is selected, deployment unconfirmed: %w", path, err)
	}
	return nil
}

func (s selections) save(path string) error {
	data, err := yaml.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".satl-repositories-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// A running Tilt can still report the old deployment as Ready just after rename.
// Observe a successful evaluation of the new file before checking the builds.
func (r *projectRuntime) waitForCheckout(resources []string, changed time.Time) error {
	port := strconv.Itoa(r.TiltPort)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for {
		out, err := exec.CommandContext(ctx, "tilt", "get", "tiltfile", "(Tiltfile)", "--port", port, "-o", "json").CombinedOutput()
		if err != nil {
			return fmt.Errorf("read Tiltfile status: %w: %s", err, strings.TrimSpace(string(out)))
		}
		var obj struct {
			Status struct {
				Terminated *struct {
					StartedAt time.Time
					Error     string
				}
			}
		}
		if err := json.Unmarshal(out, &obj); err != nil {
			return err
		}
		if run := obj.Status.Terminated; run != nil && !run.StartedAt.Before(changed) {
			if run.Error != "" {
				return errors.New(run.Error)
			}
			break
		}
		if ctx.Err() != nil {
			return fmt.Errorf("Tilt did not reload %s within 2m", repositoryFile)
		}
		time.Sleep(250 * time.Millisecond)
	}
	wait := []string{"tilt", "wait", "--port", port, "--for=condition=UpToDate", "--for=condition=Ready", "--timeout=15m"}
	for _, resource := range resources {
		wait = append(wait, "uiresource/"+resource)
	}
	if err := r.tool(wait...); err != nil {
		return err
	}
	if r.Namespace == "" {
		return nil
	}
	for _, resource := range resources {
		if err := r.waitForRollout(resource, port); err != nil {
			return err
		}
	}
	return nil
}

// Tilt can briefly report the old pod as Ready while a newly applied Deployment rolls out.
func (r *projectRuntime) waitForRollout(resource, port string) error {
	data, err := r.cmd("tilt", "get", "kubernetesapply", resource, "--ignore-not-found", "--port", port, "-o", "jsonpath={.status.resultYAML}").Output()
	if err != nil {
		return fmt.Errorf("read applied objects for %s: %w", resource, err)
	}
	objects := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var obj struct {
			Kind     string
			Metadata struct{ Name, Namespace string }
		}
		if err := objects.Decode(&obj); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		switch obj.Kind {
		case "Deployment", "StatefulSet", "DaemonSet":
			if obj.Metadata.Namespace != r.Namespace {
				return fmt.Errorf("%s is outside project namespace", obj.Metadata.Name)
			}
			cmd := r.kubectl("rollout", "status", obj.Kind+"/"+obj.Metadata.Name, "--timeout=15m")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return err
			}
		}
	}
	return nil
}
