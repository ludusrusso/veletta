package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"syscall"
)

const sharedGatewayPort = 18180

type sharedHTTPRoute struct {
	Metadata struct {
		Name       string
		Namespace  string
		Generation int64
	}
	Spec struct {
		Hostnames []string
	}
	Status struct {
		Parents []struct {
			ControllerName string
			ParentRef      struct {
				Group       *string
				Kind        *string
				Name        string
				Namespace   string
				SectionName string
				Port        int
			}
			Conditions []struct {
				Type               string
				Status             string
				ObservedGeneration int64
			}
		}
	}
}

func (route sharedHTTPRoute) acceptedListeners() []string {
	var listeners []string
	for _, parent := range route.Status.Parents {
		ref := parent.ParentRef
		if parent.ControllerName != "gateway.envoyproxy.io/gatewayclass-controller" ||
			ref.Name != "local-stack" || ref.Namespace != "envoy-gateway-system" ||
			(ref.Group != nil && *ref.Group != "gateway.networking.k8s.io") ||
			(ref.Kind != nil && *ref.Kind != "Gateway") ||
			(ref.Port != 0 && ref.Port != 80) {
			continue
		}
		var accepted, resolved bool
		for _, condition := range parent.Conditions {
			if condition.Status != "True" || condition.ObservedGeneration != route.Metadata.Generation {
				continue
			}
			switch condition.Type {
			case "Accepted":
				accepted = true
			case "ResolvedRefs":
				resolved = true
			}
		}
		if accepted && resolved {
			listeners = append(listeners, ref.SectionName)
		}
	}
	return listeners
}

func projectListener(namespace, host string) string {
	if host == namespace+".localhost" {
		return namespace
	}
	if strings.HasSuffix(host, "."+namespace+".localhost") {
		return namespace + "-sub"
	}
	return ""
}

func isConcreteHostname(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !labelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

func discoverSharedRoutes(project Project, parsed []sharedHTTPRoute) (map[string]int, error) {
	routes := make(map[string]int)
	var problems []error
	var wildcard string
	for _, route := range parsed {
		if route.Metadata.Namespace != project.Namespace {
			continue
		}
		listeners := route.acceptedListeners()
		for _, host := range route.Spec.Hostnames {
			listener := projectListener(project.ID, host)
			if listener == "" || (!slices.Contains(listeners, listener) && !slices.Contains(listeners, "")) {
				continue
			}
			if host == "*."+project.ID+".localhost" {
				wildcard = host
				continue
			}
			if !isConcreteHostname(host) {
				problems = append(problems, fmt.Errorf("HTTPRoute %s/%s hostname %q needs a concrete hostname for Portless", project.Namespace, route.Metadata.Name, host))
				continue
			}
			routes[host] = sharedGatewayPort
		}
	}
	// Portless forwards subdomains through an alias on the parent domain.
	if wildcard != "" && routes[strings.TrimPrefix(wildcard, "*.")] == 0 {
		problems = append(problems, fmt.Errorf("hostname %q needs a concrete hostname for Portless", wildcard))
	}
	host := project.TiltHost()
	if routes[host] != 0 {
		problems = append(problems, fmt.Errorf("Tilt hostname %q is also used by an HTTPRoute", host))
	}
	routes[host] = project.TiltPort
	return routes, errors.Join(problems...)
}

func (r *projectRuntime) sharedRoutes() (map[string]int, error) {
	out, err := r.cmd("kubectl", "--context", "kind-"+r.Cluster, "--namespace", r.Namespace,
		"--request-timeout=10s", "get", "httproutes.gateway.networking.k8s.io", "-o", "json").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return nil, fmt.Errorf("list HTTPRoutes in %s: %s (%w)", r.Namespace, strings.TrimSpace(string(exit.Stderr)), err)
		}
		return nil, fmt.Errorf("list HTTPRoutes in %s: %w", r.Namespace, err)
	}
	var list struct{ Items []sharedHTTPRoute }
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("decode HTTPRoutes in %s: %w", r.Namespace, err)
	}
	return discoverSharedRoutes(r.Project, list.Items)
}

func (r *projectRuntime) syncSharedRoutes() error {
	desired, discoveryErr := r.sharedRoutes()
	return r.aliases().Reconcile(desired, discoveryErr)
}

func SyncRoutes(p Project) error {
	err := withLockMode("project-"+p.ID, syscall.LOCK_EX|syscall.LOCK_NB, func() error {
		r, err := runtimeFor(p)
		if err != nil {
			return err
		}
		pid, err := r.Tilt().PID()
		if err != nil || pid == 0 {
			return err
		}
		owned, err := r.Tilt().Owns(r.dir, pid)
		if err != nil || !owned {
			return err
		}
		return r.syncSharedRoutes()
	})
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}
	return err
}

func (p Project) RouteDestinations() (map[string]int, error) {
	if p.Namespace == "" {
		return p.nativeRoutes(), nil
	}
	rt, err := runtimeFor(p)
	if err != nil {
		return nil, err
	}
	return rt.sharedRoutes()
}
