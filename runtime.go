package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Each native project keeps its own kubeconfig, Tilt log and ownership records.
type projectRuntime struct {
	Project
	dir string
}

func runtimeFor(p Project) (*projectRuntime, error) {
	base, err := stateDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base, "runtime", p.ID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &projectRuntime{p, dir}, nil
}

func (r *projectRuntime) cmd(argv ...string) *exec.Cmd {
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = r.Root
	if r.Namespace != "" {
		c.Env = append(c.Environ(), "KUBECONFIG="+r.platformFile(r.Namespace+".kubeconfig"))
	} else if _, adapter := r.Commands["start"]; !adapter {
		kubeconfig := filepath.Join(r.dir, "kubeconfig")
		if info, err := os.Stat(kubeconfig); err == nil && info.Mode().IsRegular() {
			c.Env = append(c.Environ(), "KUBECONFIG="+kubeconfig)
		}
	}
	return c
}

func (r *projectRuntime) tool(argv ...string) error {
	c := r.cmd(argv...)
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	c.Stdin = os.Stdin
	return c.Run()
}

func runProject(p Project, action string, args []string) error {
	if action == "terminate" && !slices.Equal(args, []string{"--yes"}) {
		return errors.New("terminate deletes cluster data; pass --yes to confirm")
	}
	r, err := runtimeFor(p)
	if err != nil {
		return err
	}
	if action == "use" && (len(p.Repositories) != 0 || p.Commands[action] == nil) {
		return r.use(args)
	}
	if p.Namespace != "" && action == "routes" {
		if len(args) != 0 {
			return errors.New("usage: satl PROJECT routes")
		}
		routes, err := r.sharedRoutes()
		if err != nil {
			return err
		}
		hosts := make([]string, 0, len(routes))
		for host := range routes {
			hosts = append(hosts, "https://"+host)
		}
		slices.Sort(hosts)
		for _, host := range hosts {
			fmt.Println(host)
		}
		return nil
	}
	if p.Namespace != "" && slices.Contains([]string{"start", "stop", "terminate", "status"}, action) {
		return r.shared(action, args)
	}
	if override, ok := p.Commands[action]; ok {
		if len(override) == 0 {
			return fmt.Errorf("empty command %q", action)
		}
		if err = r.profileCommand(append(slices.Clone(override), args...)...); err != nil {
			return err
		}
	} else {
		if err = r.native(action, args); err != nil {
			return err
		}
	}
	switch action {
	case "start":
		for host, port := range p.Routes {
			if err = r.route(host, port); err != nil {
				return err
			}
		}
	case "stop", "terminate":
		return r.releaseRoutes()
	}
	return nil
}

type portlessRoute struct {
	Hostname string `json:"hostname"`
	Port     int    `json:"port"`
	PID      int    `json:"pid"`
	Stamp    int64  `json:"registeredAt"`
}

func (r *projectRuntime) lookupRoute(host string) (portlessRoute, error) {
	out, err := r.cmd("portless", "list", "--json").Output()
	if err != nil {
		return portlessRoute{}, fmt.Errorf("portless list: %w", err)
	}
	var list struct{ Routes []portlessRoute }
	if err = json.Unmarshal(out, &list); err != nil {
		return portlessRoute{}, err
	}
	for _, route := range list.Routes {
		if route.Hostname == host {
			return route, nil
		}
	}
	return portlessRoute{}, nil
}

func activateRoute(p Project, host string, port int) error {
	r, err := runtimeFor(p)
	if err != nil {
		return err
	}
	return r.route(host, port)
}

func (r *projectRuntime) route(host string, port int) error {
	current, err := r.lookupRoute(host)
	if err != nil {
		return err
	}
	if current.Hostname != "" {
		if current.Port == port {
			return nil
		}
		return fmt.Errorf("%s already routes to port %d", host, current.Port)
	}
	if err = r.tool("portless", "alias", strings.TrimSuffix(host, ".localhost"), strconv.Itoa(port), "--tld", "localhost"); err != nil {
		return err
	}
	current, err = r.lookupRoute(host)
	if err != nil {
		return err
	}
	if current.Port != port || current.PID != 0 || current.Stamp == 0 {
		return fmt.Errorf("unable to verify alias %s after registration", host)
	}
	b, err := json.Marshal(current)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.dir, "route-"+host), b, 0600)
}

func (r *projectRuntime) releaseRoutes() error {
	return r.releaseRoutesMatching(func(portlessRoute) bool { return true })
}

func (r *projectRuntime) releaseRoutesMatching(match func(portlessRoute) bool) error {
	files, err := filepath.Glob(filepath.Join(r.dir, "route-*"))
	if err != nil {
		return err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		var owned portlessRoute
		if err = json.Unmarshal(b, &owned); err != nil {
			return err
		}
		if !match(owned) {
			continue
		}
		current, err := r.lookupRoute(owned.Hostname)
		if err != nil {
			return err
		}
		if owned == current {
			if err = r.tool("portless", "alias", "--remove", strings.TrimSuffix(owned.Hostname, ".localhost"), "--tld", "localhost"); err != nil {
				return err
			}
		}
		if err = os.Remove(f); err != nil {
			return err
		}
	}
	return nil
}

// The Tilt API identifies both the loaded Tiltfile and the session process.
// Refuse to signal a different checkout even when its port matches the manifest.
func (r *projectRuntime) tiltPID() (int, error) {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(r.TiltPort))
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if errors.Is(err, syscall.ECONNREFUSED) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	conn.Close()
	get := func(resource, path string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		args := append([]string{"get"}, strings.Fields(resource)...)
		args = append(args, "--port", strconv.Itoa(r.TiltPort), "-o", "jsonpath="+path)
		c := exec.CommandContext(ctx, "tilt", args...)
		c.Dir = r.Root
		out, err := c.Output()
		return strings.TrimSpace(string(out)), err
	}
	path, err := get("tiltfile", "{.items[0].spec.path}")
	if err != nil {
		return 0, fmt.Errorf("cannot identify service on port %d: %w", r.TiltPort, err)
	}
	owner, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	expected, err := os.Stat(filepath.Join(r.Root, "Tiltfile"))
	if err != nil {
		return 0, err
	}
	if !os.SameFile(owner, expected) {
		return 0, fmt.Errorf("port %d serves another checkout: %s", r.TiltPort, path)
	}
	value, err := get("session Tiltfile", "{.status.pid}")
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(value)
	if err != nil || pid <= 1 {
		return 0, fmt.Errorf("invalid Tilt PID %q", value)
	}
	return pid, nil
}

func (r *projectRuntime) nodes() ([]string, error) {
	out, err := r.cmd("docker", "ps", "-a", "--filter", "label=io.x-k8s.kind.cluster="+r.Cluster, "--no-trunc", "--format", "{{.ID}}").Output()
	if err != nil {
		return nil, fmt.Errorf("list Kind nodes: %w", err)
	}
	ids := strings.Fields(string(out))
	slices.Sort(ids)
	return ids, nil
}

func (r *projectRuntime) native(action string, args []string) error {
	switch action {
	case "start", "stop", "terminate", "status":
	default:
		return fmt.Errorf("unknown project command %q", action)
	}
	jsonStatus := action == "status" && slices.Equal(args, []string{"--json"})
	if len(args) > 0 && action != "terminate" && !jsonStatus {
		return fmt.Errorf("unsupported arguments to %s: %v", action, args)
	}
	pid, err := r.tiltPID()
	if err != nil {
		return err
	}
	nodes, err := r.nodes()
	if err != nil {
		return err
	}
	if action == "status" {
		state := "stopped"
		if pid != 0 {
			state = "running"
		} else if len(nodes) > 0 {
			state = "suspended-or-idle"
		}
		if jsonStatus {
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"project": r.ID, "state": state, "tiltPID": pid, "nodes": nodes})
		}
		fmt.Println(state)
		return nil
	}
	marker := filepath.Join(r.dir, "cluster-owner")
	owner, err := os.ReadFile(marker)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	identity := func(ids []string) string { return r.Root + "\n" + r.Cluster + "\n" + strings.Join(ids, "\n") }
	if len(nodes) > 0 && string(owner) != identity(nodes) {
		return fmt.Errorf("existing Kind nodes for %s are not owned by this project", r.Cluster)
	}
	pidPath := filepath.Join(r.dir, "tilt.pid")
	if pid != 0 {
		data, err := os.ReadFile(pidPath)
		if err != nil || string(data) != strconv.Itoa(pid) || len(nodes) == 0 {
			return fmt.Errorf("Tilt on %d is not owned by this project", r.TiltPort)
		}
	}
	kubeconfig := filepath.Join(r.dir, "kubeconfig")
	if action == "start" {
		if len(nodes) == 0 {
			create := []string{"kind", "create", "cluster", "--name", r.Cluster, "--kubeconfig", kubeconfig}
			if r.KindConfig != "" {
				create = append(create, "--config", r.KindConfig)
			}
			if err = r.tool(create...); err != nil {
				return err
			}
			nodes, err = r.nodes()
			if err != nil {
				return err
			}
			if len(nodes) == 0 {
				return fmt.Errorf("Kind created no Docker nodes for %s", r.Cluster)
			}
			if err = os.WriteFile(marker, []byte(identity(nodes)), 0600); err != nil {
				return err
			}
		} else {
			if err = r.tool(append([]string{"docker", "start"}, nodes...)...); err != nil {
				return err
			}
			if err = r.tool("kind", "export", "kubeconfig", "--name", r.Cluster, "--kubeconfig", kubeconfig); err != nil {
				return err
			}
		}
		if pid == 0 {
			return r.startTilt()
		}
		return nil
	}
	if pid != 0 {
		if err = syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		deadline := time.Now().Add(30 * time.Second)
		for syscall.Kill(pid, 0) == nil {
			if time.Now().After(deadline) {
				return errors.New("Tilt did not stop in 30s")
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	if action == "stop" && len(nodes) > 0 {
		return r.tool(append([]string{"docker", "stop"}, nodes...)...)
	}
	if action == "terminate" {
		if len(nodes) > 0 {
			if err = r.tool("kind", "delete", "cluster", "--name", r.Cluster, "--kubeconfig", kubeconfig); err != nil {
				return err
			}
		}
		if len(owner) > 0 {
			return os.Remove(marker)
		}
	}
	return nil
}

func (r *projectRuntime) startTilt() error {
	logPath := filepath.Join(r.dir, "tilt.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	c := r.cmd("tilt", "up", "--stream", "--context", "kind-"+r.Cluster, "--port", strconv.Itoa(r.TiltPort))
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.Stdout = f
	c.Stderr = f
	if err = c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			return fmt.Errorf("Tilt exited during startup; see %s", logPath)
		case <-time.After(200 * time.Millisecond):
		}
		if pid, err := r.tiltPID(); err == nil && pid > 0 {
			if err = os.WriteFile(filepath.Join(r.dir, "tilt.pid"), []byte(strconv.Itoa(pid)), 0600); err == nil {
				return nil
			}
			_ = c.Process.Signal(syscall.SIGTERM)
			return err
		}
	}
	_ = c.Process.Signal(syscall.SIGTERM)
	return fmt.Errorf("Tilt API did not become available; see %s", logPath)
}
