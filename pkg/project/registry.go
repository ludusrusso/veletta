package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"syscall"

	yaml "go.yaml.in/yaml/v3"
)

type Project struct {
	ForkPrepare    string                `json:"forkPrepare,omitempty" yaml:"forkPrepare,omitempty"`
	Parent         string                `json:"parent,omitempty" yaml:"-"`
	Repositories   map[string]Repository `json:"repositories,omitempty" yaml:"repositories,omitempty"`
	TiltHostname   string                `json:"tiltHostname,omitempty" yaml:"tiltHostname,omitempty"`
	Namespace      string                `json:"namespace,omitempty" yaml:"namespace,omitempty"`
	ReadyResources []string              `json:"readyResources,omitempty" yaml:"readyResources,omitempty"`
	KindConfig     string                `json:"kindConfig,omitempty" yaml:"kindConfig,omitempty"`
	Links          map[string]string     `json:"links,omitempty" yaml:"links,omitempty"`
	ID             string                `json:"id" yaml:"id"`
	Root           string                `json:"root" yaml:"root"`
	Cluster        string                `json:"cluster" yaml:"cluster"`
	TiltPort       int                   `json:"tiltPort" yaml:"tiltPort"`
	Routes         map[string]int        `json:"routes,omitempty" yaml:"routes,omitempty"`
	Commands       map[string][]string   `json:"commands,omitempty" yaml:"commands,omitempty"`
}

var labelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func StateDir() (string, error) {
	if home := os.Getenv("SATL_HOME"); home != "" {
		return filepath.Abs(home)
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".satl"), err
}

func withLock(name string, fn func() error) error {
	return withLockMode(name, syscall.LOCK_EX, fn)
}

func withLockMode(name string, mode int, fn func() error) error {
	dir, err := StateDir()
	if err != nil {
		return err
	}
	locks := filepath.Join(dir, "locks")
	if err = os.MkdirAll(locks, 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(locks, name+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err = syscall.Flock(int(file.Fd()), mode); err != nil {
		return err
	}
	return fn()
}

var lifecycleCommands = []string{"start", "stop", "terminate", "status"}

func (p Project) lifecycleOverride() string {
	for _, name := range lifecycleCommands {
		if _, ok := p.Commands[name]; ok {
			return name
		}
	}
	return ""
}

// Older registries can contain stacks whose lifecycle belongs to an external CLI.
// Exclude the entire entry so none of its actions can target that unmanaged stack.
func List() ([]Project, error) {
	list, err := registeredProjects()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(p Project) bool { return p.lifecycleOverride() != "" }), nil
}

func registeredProjects() ([]Project, error) {
	dir, err := StateDir()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	if errors.Is(err, os.ErrNotExist) {
		return []Project{}, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Project
	err = json.Unmarshal(data, &list)
	return list, err
}

func saveProjects(list []Project) error {
	dir, err := StateDir()
	if err != nil {
		return err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	f, err := os.CreateTemp(dir, ".projects-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(list); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "projects.json"))
}

func projectIndex(list []Project, id string) (int, error) {
	for i, p := range list {
		if p.ID == id {
			if p.lifecycleOverride() != "" {
				return -1, fmt.Errorf("project %q uses a retired lifecycle override; register a native profile", id)
			}
			return i, nil
		}
	}
	return -1, fmt.Errorf("unknown project %q (see vlt list)", id)
}

func validPort(n int) bool { return n > 0 && n <= 65535 }

func (p Project) TiltHost() string { return "tilt." + p.ID + ".localhost" }

// Keep the generated alias out of the user's saved routes.
func (p Project) nativeRoutes() map[string]int {
	routes := map[string]int{}
	maps.Copy(routes, p.Routes)
	routes[p.TiltHost()] = p.TiltPort
	return routes
}

func validate(p Project) error {
	if p.ForkPrepare != "" && !filepath.IsLocal(p.ForkPrepare) {
		return errors.New("forkPrepare must be a checkout-relative executable")
	}
	if !labelPattern.MatchString(p.ID) || !labelPattern.MatchString(p.Cluster) || !validPort(p.TiltPort) {
		return errors.New("profile needs a DNS-label id, a DNS-label cluster and tiltPort between 1 and 65535")
	}
	if name := p.lifecycleOverride(); name != "" {
		return fmt.Errorf("command %q is managed by Veletta and cannot be overridden", name)
	}
	if p.TiltHostname != "" && p.TiltHostname != p.TiltHost() {
		return fmt.Errorf("Tilt hostname is derived from the project id: %s", p.TiltHost())
	}
	if p.Namespace != "" {
		if len(p.Routes) > 0 {
			return errors.New("shared project routes are discovered from Kubernetes HTTPRoutes")
		}
		if p.Namespace != p.ID {
			return errors.New("shared namespace must match the project id")
		}
		if p.Cluster != "veletta" || !labelPattern.MatchString(p.Namespace) || p.KindConfig != "" || len(p.ReadyResources) == 0 {
			return errors.New("shared profiles require cluster veletta, a namespace and readyResources")
		}
		for _, name := range p.ReadyResources {
			if !labelPattern.MatchString(name) {
				return fmt.Errorf("invalid ready resource %q", name)
			}
		}
	} else if p.Cluster == "satl" || p.Cluster == "veletta" {
		return fmt.Errorf("cluster %s requires a project namespace", p.Cluster)
	}
	switch p.ID {
	case "register", "list", "serve", "help", "service", "setup":
		return fmt.Errorf("reserved project id %q", p.ID)
	}
	info, err := os.Stat(filepath.Join(p.Root, "Tiltfile"))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("Tiltfile must be a regular file")
	}
	for name, raw := range p.Links {
		u, err := url.Parse(raw)
		if err != nil || name == "" || u.Scheme != "https" || !isConcreteHostname(u.Hostname()) || projectListener(p.ID, u.Hostname()) == "" || u.User != nil {
			return fmt.Errorf("invalid local HTTPS link %q", raw)
		}
	}
	for host, port := range p.Routes {
		if projectListener(p.ID, host) == "" || !isConcreteHostname(host) || !validPort(port) || host == p.TiltHost() {
			return fmt.Errorf("invalid HTTPS route %q for project %s", host, p.ID)
		}
	}
	if err := validateRepositories(p); err != nil {
		return err
	}
	for k, cmd := range p.Commands {
		if !labelPattern.MatchString(k) || k == "route" || k == "fork" || (k == "use" && len(p.Repositories) > 0) || len(cmd) == 0 || cmd[0] == "" {
			return fmt.Errorf("invalid command %q", k)
		}
	}
	return nil
}

func Register(path, checkout string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		path = filepath.Join(path, "veletta.yaml")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var p Project
	var dec interface{ Decode(any) error }
	if filepath.Ext(path) == ".json" {
		jsonDecoder := json.NewDecoder(f)
		jsonDecoder.DisallowUnknownFields()
		dec = jsonDecoder
	} else {
		decoder := yaml.NewDecoder(f)
		decoder.KnownFields(true)
		dec = decoder
	}
	if err = dec.Decode(&p); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("unexpected data after project profile")
	}
	if p.Parent != "" {
		return errors.New("parent is assigned by vlt fork")
	}
	if p.Cluster == "" {
		p.Cluster = "veletta"
	}
	if p.Cluster == "veletta" && p.Namespace == "" {
		p.Namespace = p.ID
	}
	if checkout != "" {
		p.Root = checkout
	} else if !filepath.IsAbs(p.Root) {
		p.Root = filepath.Join(filepath.Dir(path), p.Root)
	}
	p.Root, err = filepath.Abs(p.Root)
	if err != nil {
		return err
	}
	if p.KindConfig != "" {
		if !filepath.IsAbs(p.KindConfig) {
			p.KindConfig = filepath.Join(p.Root, p.KindConfig)
		}
		info, err := os.Stat(p.KindConfig)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("kindConfig must be a regular file")
		}
	}
	if err = validate(p); err != nil {
		return err
	}
	return withLock("registry", func() error {
		list, err := registeredProjects()
		if err != nil {
			return err
		}
		replace := -1
		for index, old := range list {
			if old.lifecycleOverride() != "" {
				if old.ID == p.ID {
					replace = index
				}
				continue
			}
			if old.ID == p.ID {
				if old.Parent != "" {
					return fmt.Errorf("project %q is a registered fork", p.ID)
				}
				if p.Namespace != "" && old.Root == p.Root && old.Cluster == p.Cluster && old.Namespace == p.Namespace && old.TiltPort == p.TiltPort {
					replace = index
					continue
				}
				return fmt.Errorf("project %q is already registered", p.ID)
			}
			if (old.Cluster == p.Cluster && (old.Namespace == "" || p.Namespace == "" || old.Namespace == p.Namespace)) || old.TiltPort == p.TiltPort {
				return fmt.Errorf("cluster or Tilt port already registered by %s", old.ID)
			}
			for host := range p.Routes {
				if _, ok := old.Routes[host]; ok {
					return fmt.Errorf("route already registered by %s", old.ID)
				}
			}
		}
		if replace >= 0 {
			list[replace] = p
		} else {
			list = append(list, p)
		}
		return saveProjects(list)
	})
}

func AddRoute(id, label string, port int) error {
	if !labelPattern.MatchString(id) || !labelPattern.MatchString(label) || !validPort(port) {
		return errors.New("provide a DNS label and a port between 1 and 65535")
	}
	return withLock("project-"+id, func() error {
		return withLock("registry", func() error {
			list, err := registeredProjects()
			if err != nil {
				return err
			}
			i, err := projectIndex(list, id)
			if err != nil {
				return err
			}
			if list[i].Namespace != "" {
				return errors.New("add an HTTPRoute to the project namespace; Envoy manages routing")
			}
			if label == "tilt" {
				return errors.New("the tilt subdomain is reserved for the Tilt UI")
			}
			host := label + "." + id + ".localhost"
			for _, existing := range list {
				if v, ok := existing.Routes[host]; existing.lifecycleOverride() == "" && ok && (existing.ID != id || v != port) {
					return fmt.Errorf("route %s is already assigned", host)
				}
			}
			if err = activateRoute(list[i], host, port); err != nil {
				return err
			}
			if list[i].Routes == nil {
				list[i].Routes = map[string]int{}
			}
			list[i].Routes[host] = port
			return saveProjects(list)
		})
	})
}

func ValidID(id string) bool { return labelPattern.MatchString(id) }
