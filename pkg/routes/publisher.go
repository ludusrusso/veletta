package routes

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type Publisher struct {
	dir string
	cmd func(...string) *exec.Cmd
}

func NewPublisher(dir string, command func(...string) *exec.Cmd) Publisher {
	return Publisher{dir: dir, cmd: command}
}

func (r Publisher) tool(args ...string) error {
	c := r.cmd(args...)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}

type portlessRoute struct {
	Hostname string `json:"hostname"`
	Port     int    `json:"port"`
	PID      int    `json:"pid"`
	Stamp    int64  `json:"registeredAt"`
}

func (r Publisher) lookupRoute(host string) (portlessRoute, error) {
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

func (r Publisher) Publish(host string, port int) error {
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

func (r Publisher) Release() error {
	return r.releaseRoutesMatching(func(portlessRoute) bool { return true })
}

func (r Publisher) releaseRoutesMatching(match func(portlessRoute) bool) error {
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

func (r Publisher) Reconcile(desired map[string]int, discoveryErr error) error {
	if desired == nil {
		return discoveryErr
	}
	var problems []error
	for _, host := range slices.Sorted(maps.Keys(desired)) {
		if err := r.Publish(host, desired[host]); err != nil {
			problems = append(problems, err)
		}
	}
	if err := errors.Join(discoveryErr, errors.Join(problems...)); err != nil {
		return err
	}
	return r.releaseRoutesMatching(func(route portlessRoute) bool {
		return desired[route.Hostname] == 0
	})
}
