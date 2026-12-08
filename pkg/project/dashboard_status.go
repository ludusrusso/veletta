package project

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type resourceRow struct{ Name, Kind, State, Count string }

type observedWorkload struct {
	Kind     string
	Metadata struct {
		Name, Namespace string
		Generation      int64
	}
	Spec struct {
		Replicas, Completions *int
		Suspend               bool
		UpdateStrategy        struct {
			Type          string
			RollingUpdate struct{ Partition int }
		}
	}
	Status struct {
		ObservedGeneration                                                           int64
		ReadyReplicas, UpdatedReplicas, AvailableReplicas, Replicas                  int
		DesiredNumberScheduled, NumberReady, UpdatedNumberScheduled, NumberAvailable int
		Active                                                                       json.RawMessage
		Succeeded                                                                    int
		Conditions                                                                   []struct{ Type, Status, Reason string }
	}
}

func (w observedWorkload) row() resourceRow {
	row := resourceRow{Name: w.Metadata.Name, Kind: w.Kind, State: "Updating"}
	s := w.Status
	desired := 1
	if w.Spec.Replicas != nil {
		desired = *w.Spec.Replicas
	}
	ready, updated := s.ReadyReplicas, s.UpdatedReplicas
	switch w.Kind {
	case "Job":
		row.State = "Pending"
		if string(s.Active) != "" && string(s.Active) != "0" {
			row.State = "Running"
		}
		if w.Spec.Suspend {
			row.State = "Suspended"
		}
		if w.Spec.Completions != nil {
			row.Count = fmt.Sprintf("%d/%d completed", s.Succeeded, *w.Spec.Completions)
		}
		for _, c := range s.Conditions {
			if c.Status == "True" && c.Type == "Complete" {
				row.State = "Completed"
			}
			if c.Status == "True" && c.Type == "Failed" {
				row.State = "Failed"
			}
		}
		return row
	case "CronJob":
		row.State = "Scheduled"
		var active []json.RawMessage
		if json.Unmarshal(s.Active, &active) == nil && len(active) > 0 {
			row.State = "Running"
		}
		if w.Spec.Suspend {
			row.State = "Suspended"
		}
		return row
	case "DaemonSet":
		desired, ready, updated = s.DesiredNumberScheduled, s.NumberReady, s.UpdatedNumberScheduled
	}
	row.Count = fmt.Sprintf("%d/%d ready", ready, desired)
	if s.ObservedGeneration < w.Metadata.Generation {
		return row
	}
	for _, c := range s.Conditions {
		if (c.Type == "Progressing" && c.Status == "False" && c.Reason == "ProgressDeadlineExceeded") || (c.Type == "ReplicaFailure" && c.Status == "True") {
			row.State = "Failed"
			return row
		}
	}
	target := desired
	if w.Kind == "StatefulSet" {
		target = max(0, desired-w.Spec.UpdateStrategy.RollingUpdate.Partition)
	}
	switch {
	case desired == 0 && ready == 0:
		row.State = "Scaled down"
	case ready != desired:
		row.State = "Waiting"
	default:
		rolloutComplete := w.Spec.UpdateStrategy.Type == "OnDelete" || updated >= target
		if w.Kind == "Deployment" {
			rolloutComplete = rolloutComplete && s.AvailableReplicas >= desired && s.Replicas == desired
		}
		if w.Kind == "DaemonSet" {
			rolloutComplete = rolloutComplete && s.NumberAvailable >= desired
		}
		if rolloutComplete {
			row.State = "Ready"
		}
	}
	return row
}

func (card *projectCard) observe(ctx context.Context) {
	card.ResourceSummary = "Workloads unavailable"
	r, err := runtimeFor(card.Project)
	if err != nil {
		return
	}
	args := []string{"kubectl", "--context", "kind-" + card.Cluster}
	if card.Namespace != "" {
		args = append(args, "--namespace", card.Namespace)
	} else {
		args = append(args, "--kubeconfig", filepath.Join(r.dir, "kubeconfig"), "--all-namespaces")
	}
	workloadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	out, err := r.cmdContext(workloadCtx, append(args, "get", "deployments,statefulsets,daemonsets,jobs,cronjobs", "-o", "json")...).Output()
	cancel()
	var list struct{ Items []observedWorkload }
	if err == nil && json.Unmarshal(out, &list) == nil {
		var ready int
		for _, w := range list.Items {
			row := w.row()
			if card.Namespace == "" {
				row.Name = w.Metadata.Namespace + "/" + row.Name
			}
			if row.State == "Ready" || row.State == "Completed" || row.State == "Scheduled" {
				ready++
			}
			card.Resources = append(card.Resources, row)
		}
		sort.Slice(card.Resources, func(i, j int) bool {
			a, b := card.Resources[i], card.Resources[j]
			if a.Name == b.Name {
				return a.Kind < b.Kind
			}
			return a.Name < b.Name
		})
		card.ResourceSummary = fmt.Sprintf("%d/%d ready", ready, len(card.Resources))
		if len(card.Resources) == 0 {
			card.ResourceSummary = "No workloads"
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
