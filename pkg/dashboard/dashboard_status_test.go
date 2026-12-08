package dashboard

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

func TestWorkloadRows(t *testing.T) {
	for _, tc := range []struct{ kind, spec, status, state, count string }{
		{"Deployment", `{"replicas":1}`, `{"observedGeneration":1,"updatedReplicas":1,"readyReplicas":1,"availableReplicas":1,"replicas":1}`, "Ready", "1/1 ready"},
		{"Deployment", `{"replicas":1}`, `{"readyReplicas":1}`, "Updating", "1/1 ready"},
		{"Deployment", `{"replicas":1}`, `{"observedGeneration":1,"conditions":[{"type":"Progressing","status":"False","reason":"ProgressDeadlineExceeded"}]}`, "Failed", "0/1 ready"},
		{"StatefulSet", `{"replicas":0}`, `{"observedGeneration":1}`, "Scaled down", "0/0 ready"},
		{"DaemonSet", "{}", `{"observedGeneration":1,"numberReady":1,"desiredNumberScheduled":2}`, "Waiting", "1/2 ready"},
		{"Job", `{"completions":1}`, `{"conditions":[{"type":"Complete","status":"True"}],"succeeded":1}`, "Completed", "1/1 completed"},
		{"CronJob", "{}", `{"active":[{"name":"example"}]}`, "Running", ""},
	} {
		var w observedWorkload
		w.Kind = tc.kind
		w.Metadata.Generation = 1
		if err := json.Unmarshal([]byte(tc.spec), &w.Spec); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(tc.status), &w.Status); err != nil {
			t.Fatal(err)
		}
		if row := w.row(); row.State != tc.state || row.Count != tc.count {
			t.Errorf("%s: got %+v", tc.kind, row)
		}
	}
}
