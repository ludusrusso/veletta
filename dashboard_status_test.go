package main

import (
	"encoding/json"
	"testing"
)

func TestNamespaceTotal(t *testing.T) {
	for _, tc := range []struct{ output, cpu, memory string }{
		{"pod-a 2m 20Mi\npod-b 1m 10Mi\n _____ _____\n 3m 30Mi\n", "3m", "30MiB"},
		{"pod-a 0m 0Mi\n _____ _____\n 0m 0Mi\n", "0m", "0MiB"},
		{"No resources found in sample namespace.", "", ""},
		{"pod-a 2m 20Mi\npod-b 1m 10Mi\npod-c 0m 0Mi", "", ""},
	} {
		cpu, memory := namespaceTotal(tc.output)
		if cpu != tc.cpu || memory != tc.memory {
			t.Errorf("namespaceTotal(%q) = %q, %q", tc.output, cpu, memory)
		}
	}
}

func TestKubernetesResourceFilter(t *testing.T) {
	for _, tc := range []struct {
		specs string
		want  bool
	}{
		{`[{"type":"local"}]`, false},
		{`[{"type":"image"}]`, false},
		{"null", false},
		{`[{"type":"image"},{"type":"k8s"}]`, true},
	} {
		var res tiltResource
		if err := json.Unmarshal([]byte(tc.specs), &res.Status.Specs); err != nil {
			t.Fatal(err)
		}
		if res.kubernetes() != tc.want {
			t.Errorf("specs %s: expected kubernetes=%v", tc.specs, tc.want)
		}
	}
}
