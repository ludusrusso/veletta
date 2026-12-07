package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
)

type Project struct {
	KindConfig string              `json:"kindConfig,omitempty"`
	Links      map[string]string   `json:"links,omitempty"`
	ID         string              `json:"id"`
	Root       string              `json:"root"`
	Cluster    string              `json:"cluster"`
	TiltPort   int                 `json:"tiltPort"`
	Routes     map[string]int      `json:"routes,omitempty"`
	Commands   map[string][]string `json:"commands,omitempty"`
}

var labelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func stateDir() (string, error) {
	if home := os.Getenv("SATL_HOME"); home != "" {
		return filepath.Abs(home)
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".satl"), err
}

func withLock(name string, fn func() error) error {
	dir, err := stateDir()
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
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn()
}

func projects() ([]Project, error) {
	dir, err := stateDir()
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
	dir, err := stateDir()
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
			return i, nil
		}
	}
	return -1, fmt.Errorf("unknown project %q (see satl list)", id)
}

func validPort(n int) bool { return n > 0 && n <= 65535 }
func validate(p Project) error {
	if !labelPattern.MatchString(p.ID) || !labelPattern.MatchString(p.Cluster) || !validPort(p.TiltPort) {
		return errors.New("profile needs a DNS-label id, a DNS-label cluster and tiltPort between 1 and 65535")
	}
	switch p.ID {
	case "register", "list", "serve", "help", "service":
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
		if err != nil || name == "" || u.Scheme != "https" || !strings.HasSuffix(u.Hostname(), ".localhost") || u.User != nil {
			return fmt.Errorf("invalid local HTTPS link %q", raw)
		}
	}
	for host, port := range p.Routes {
		if !strings.HasSuffix(host, ".localhost") || !validPort(port) || len(host) > 253 {
			return fmt.Errorf("invalid HTTPS route %q", host)
		}
		for _, label := range strings.Split(host, ".") {
			if !labelPattern.MatchString(label) {
				return fmt.Errorf("invalid host %q", host)
			}
		}
	}
	for k, cmd := range p.Commands {
		if !labelPattern.MatchString(k) || k == "route" || len(cmd) == 0 || cmd[0] == "" {
			return fmt.Errorf("invalid command %q", k)
		}
	}
	return nil
}

func register(path, checkout string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var p Project
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err = dec.Decode(&p); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("unexpected data after project profile")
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
		list, err := projects()
		if err != nil {
			return err
		}
		for _, old := range list {
			if old.ID == p.ID {
				return fmt.Errorf("project %q is already registered", p.ID)
			}
			if old.Cluster == p.Cluster || old.TiltPort == p.TiltPort {
				return fmt.Errorf("cluster or Tilt port already registered by %s", old.ID)
			}
			for host := range p.Routes {
				if _, ok := old.Routes[host]; ok {
					return fmt.Errorf("route already registered by %s", old.ID)
				}
			}
		}
		return saveProjects(append(list, p))
	})
}

func addRoute(id, label string, port int) error {
	if !labelPattern.MatchString(id) || !labelPattern.MatchString(label) || !validPort(port) {
		return errors.New("provide a DNS label and a port between 1 and 65535")
	}
	return withLock("project-"+id, func() error {
		return withLock("registry", func() error {
			list, err := projects()
			if err != nil {
				return err
			}
			i, err := projectIndex(list, id)
			if err != nil {
				return err
			}
			host := label + "." + id + ".localhost"
			for _, existing := range list {
				if v, ok := existing.Routes[host]; ok && (existing.ID != id || v != port) {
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
