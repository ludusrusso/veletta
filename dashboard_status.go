package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

type tiltResource struct {
	Metadata struct{ Name string }
	Status   struct {
		Conditions                  []struct{ Type, Status string }
		Specs                       []struct{ Type string }
		DisableStatus               struct{ State string }
		UpdateStatus, RuntimeStatus string
	}
}

func (res tiltResource) kubernetes() bool {
	for _, spec := range res.Status.Specs {
		if spec.Type == "k8s" {
			return true
		}
	}
	return false
}

func (res tiltResource) ready() bool {
	for _, c := range res.Status.Conditions {
		if c.Type == "Ready" {
			return c.Status == "True"
		}
	}
	return false
}

func (res tiltResource) state() string {
	s := res.Status
	switch {
	case s.DisableStatus.State == "Disabled":
		return "Disabled"
	case s.UpdateStatus == "error" || s.RuntimeStatus == "error":
		return "Error"
	case s.UpdateStatus == "in_progress":
		return "Updating"
	case s.UpdateStatus == "pending":
		return "Pending"
	case res.ready():
		return "Ready"
	case s.UpdateStatus == "none" && s.RuntimeStatus == "not_applicable":
		return "Idle"
	default:
		return "Waiting"
	}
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

type resourceRow struct{ Name, State string }

func (card *projectCard) observe(ctx context.Context) {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(card.TiltPort)), 150*time.Millisecond)
	if err == nil {
		card.TiltOnline = true
		conn.Close()
	}
	card.ResourceSummary = "Offline"
	r, err := runtimeFor(card.Project)
	if err != nil {
		card.ResourceSummary = "Unavailable"
		return
	}
	if card.TiltOnline {
		card.ResourceSummary = "Unavailable"
		tiltCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		resources, err := r.tiltResources(tiltCtx)
		cancel()
		if err == nil {
			var ready int
			for _, res := range resources {
				if !res.kubernetes() {
					continue
				}
				state := res.state()
				if state == "Ready" {
					ready++
				}
				card.Resources = append(card.Resources, resourceRow{res.Metadata.Name, state})
			}
			sort.Slice(card.Resources, func(i, j int) bool { return card.Resources[i].Name < card.Resources[j].Name })
			card.ResourceSummary = fmt.Sprintf("%d/%d ready", ready, len(card.Resources))
		}
	}
	if card.Namespace != "" {
		metricsCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		out, err := r.cmdContext(metricsCtx, "kubectl", "--context", "kind-"+card.Cluster, "--namespace", card.Namespace, "top", "pod", "--sum", "--no-headers").Output()
		if err == nil {
			card.CPU, card.Memory = namespaceTotal(string(out))
		}
	}
}

// kubectl top sums Kubernetes quantities before formatting the final row.
func namespaceTotal(output string) (string, string) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 3 {
		return "", ""
	}
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) != 2 || !strings.HasSuffix(fields[0], "m") || !strings.HasSuffix(fields[1], "Mi") {
		return "", ""
	}
	return fields[0], fields[1] + "B"
}
