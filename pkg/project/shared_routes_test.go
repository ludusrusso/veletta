package project

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

const acceptedParent = `{
  "controllerName": "gateway.envoyproxy.io/gatewayclass-controller",
  "parentRef": {
    "name": "local-stack",
    "namespace": "envoy-gateway-system",
    "sectionName": "shop-sub"
  },
  "conditions": [
    {"type":"Accepted", "status":"True", "observedGeneration":2},
    {"type":"ResolvedRefs", "status":"True", "observedGeneration":2}
  ]
}`

func parseSharedRoute(t *testing.T, parent string, hosts ...string) sharedHTTPRoute {
	t.Helper()
	var route sharedHTTPRoute
	if err := json.Unmarshal([]byte(`{"status":{"parents":[`+parent+`]}}`), &route); err != nil {
		t.Fatal(err)
	}
	route.Metadata.Name = "test"
	route.Metadata.Namespace = "shop"
	route.Metadata.Generation = 2
	route.Spec.Hostnames = hosts
	return route
}

func TestDiscoverSharedRoutes(t *testing.T) {
	project := Project{ID: "shop", Namespace: "shop", TiltPort: 10410}
	route := parseSharedRoute(t, acceptedParent,
		"mocks.shop.localhost", "shop.localhost", "badshop.localhost",
		"api.catalog.localhost", "*.shop.localhost")
	apex := parseSharedRoute(t, strings.Replace(acceptedParent, "shop-sub", "shop", 1), "shop.localhost")
	outsider := parseSharedRoute(t, acceptedParent, "outsider.shop.localhost")
	outsider.Metadata.Namespace = "catalog"

	routes, err := discoverSharedRoutes(project, []sharedHTTPRoute{route, apex, outsider})
	if err != nil {
		t.Fatal(err)
	}
	_, err = discoverSharedRoutes(project, []sharedHTTPRoute{route})
	if err == nil || !strings.Contains(err.Error(), `"*.shop.localhost" needs a concrete hostname`) {
		t.Fatalf("expected wildcard diagnostic, got %v", err)
	}
	want := map[string]int{
		"shop.localhost":       sharedGatewayPort,
		"mocks.shop.localhost": sharedGatewayPort,
		"tilt.shop.localhost":  10410,
	}
	if !maps.Equal(routes, want) {
		t.Fatalf("routes = %v, want %v", routes, want)
	}
}

func TestSharedRoutesRequireCurrentAcceptedAndResolvedParent(t *testing.T) {
	tests := []struct {
		name, parent string
	}{
		{"wrong gateway", strings.Replace(acceptedParent, "local-stack", "other", 1)},
		{"wrong gateway namespace", strings.Replace(acceptedParent, "envoy-gateway-system", "other", 1)},
		{"wrong controller", strings.Replace(acceptedParent, "gateway.envoyproxy.io/gatewayclass-controller", "example.com/other", 1)},
		{"wrong listener", strings.Replace(acceptedParent, "shop-sub", "catalog-sub", 1)},
		{"rejected", strings.Replace(acceptedParent, "True", "False", 1)},
		{"unresolved", strings.Replace(acceptedParent, `"ResolvedRefs", "status":"True"`, `"ResolvedRefs", "status":"False"`, 1)},
		{"stale", strings.Replace(acceptedParent, "observedGeneration\":2", "observedGeneration\":1", 1)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			route := parseSharedRoute(t, test.parent, "api.shop.localhost")
			routes, err := discoverSharedRoutes(Project{ID: "shop", Namespace: "shop", TiltPort: 10410}, []sharedHTTPRoute{route})
			if err != nil || len(routes) != 1 || routes["tilt.shop.localhost"] != 10410 {
				t.Fatalf("routes = %v, error = %v", routes, err)
			}
		})
	}
}

func TestAcceptedListenersRequiresConditionsFromSameParent(t *testing.T) {
	acceptedOnly := strings.Replace(acceptedParent, `"ResolvedRefs", "status":"True"`, `"ResolvedRefs", "status":"False"`, 1)
	resolvedOnly := strings.Replace(acceptedParent, `"Accepted", "status":"True"`, `"Accepted", "status":"False"`, 1)
	route := parseSharedRoute(t, acceptedOnly+","+resolvedOnly)
	if got := route.acceptedListeners(); len(got) != 0 {
		t.Fatalf("listeners = %v, want none", got)
	}
	route = parseSharedRoute(t, acceptedOnly+","+acceptedParent)
	if got := route.acceptedListeners(); !slices.Equal(got, []string{"shop-sub"}) {
		t.Fatalf("listeners = %v, want [shop-sub]", got)
	}
}
