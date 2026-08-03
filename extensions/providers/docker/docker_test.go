package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/komari-monitor/komari-agent/extensions"
)

func TestCollectEngineContainersComposeAndSwarm(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/info":
			fmt.Fprint(w, `{"ID":"engine-id","Name":"host-a","ServerVersion":"28.0.0","OperatingSystem":"Linux","OSType":"linux","Architecture":"x86_64","Driver":"overlay2","DockerRootDir":"/var/lib/docker","Swarm":{"NodeID":"node-1","NodeAddr":"10.0.0.1","LocalNodeState":"active","ControlAvailable":true,"Cluster":{"ID":"cluster-1"}}}`)
		case "/containers/json":
			if r.URL.Query().Get("all") != "1" {
				t.Errorf("all = %q", r.URL.Query().Get("all"))
			}
			fmt.Fprint(w, `[
                  {"Id":"plain-container","Names":["/redis"],"Image":"redis:7","ImageID":"sha256:redis","Created":10,"State":"running","Status":"Up","Labels":{}},
                  {"Id":"compose-container","Names":["/demo-web-1"],"Image":"nginx:latest","ImageID":"sha256:nginx","Created":11,"State":"running","Status":"Up","Labels":{"com.docker.compose.project":"demo","com.docker.compose.service":"web","com.docker.compose.container-number":"1","com.docker.compose.project.working_dir":"/private/demo","com.docker.compose.project.config_files":"/private/demo/compose.yml"}},
                  {"Id":"swarm-container","Names":["/api.2.task"],"Image":"api:v1","ImageID":"sha256:api","Created":12,"State":"running","Status":"Up","Labels":{"com.docker.swarm.service.id":"service-1","com.docker.swarm.service.name":"api","com.docker.swarm.task.id":"task-1","com.docker.swarm.task.name":"api.2.task-1"}}
                ]`)
		case "/nodes":
			fmt.Fprint(w, `[{"ID":"node-1","Version":{"Index":2},"Spec":{"Annotations":{"Name":"node-a","Labels":{"zone":"a"}},"Role":"manager","Availability":"active"},"Description":{"Hostname":"node-a","Platform":{"Architecture":"x86_64","OS":"linux"},"Engine":{"EngineVersion":"28.0.0"}},"Status":{"State":"ready","Addr":"10.0.0.1"},"ManagerStatus":{"Leader":true,"Reachability":"reachable","Addr":"10.0.0.1:2377"}}]`)
		case "/services":
			if r.URL.Query().Get("status") != "true" {
				t.Errorf("status query = %q", r.URL.Query().Get("status"))
			}
			fmt.Fprint(w, `[{"ID":"service-1","Version":{"Index":3},"Spec":{"Annotations":{"Name":"api","Labels":{"team":"platform"}},"TaskTemplate":{"ContainerSpec":{"Image":"api:v1"}},"Mode":{"Replicated":{"Replicas":2}}},"ServiceStatus":{"RunningTasks":1,"DesiredTasks":2}}]`)
		case "/tasks":
			fmt.Fprint(w, `[{"ID":"task-1","ServiceID":"service-1","NodeID":"node-1","Slot":2,"Version":{"Index":4},"DesiredState":"running","Status":{"State":"running","ContainerStatus":{"ContainerID":"swarm-container"}},"Spec":{"ContainerSpec":{"Image":"api:v1"}}}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider, err := New(Config{
		Instance: "local", Endpoint: server.URL, IncludeStopped: true,
		InsecureAllowHTTP: true, TTLSeconds: 120, Timeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resources := byID(payload.Resources)
	for _, id := range []string{
		"docker.engine:engine-id",
		"docker.container:plain-container",
		"docker.container:compose-container",
		"docker.container:swarm-container",
		"docker.compose.project:demo",
		"docker.compose.service:demo:web",
		"docker.swarm.node:node-1",
		"docker.swarm.service:service-1",
		"docker.swarm.task:task-1",
	} {
		if _, ok := resources[id]; !ok {
			t.Errorf("missing resource %q", id)
		}
	}
	service := resources["docker.swarm.service:service-1"]
	if service.Metrics["tasks.running"] != 1 || service.Metrics["tasks.desired"] != 2 {
		t.Fatalf("unexpected service metrics: %#v", service.Metrics)
	}
	projectJSON, err := json.Marshal(resources["docker.compose.project:demo"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(projectJSON), "/private/demo") {
		t.Fatalf("Compose host paths were exported: %s", projectJSON)
	}
	assertRelationship(t, payload.Relationships, "docker.compose.project:demo", "docker.compose.service:demo:web", "contains")
	assertRelationship(t, payload.Relationships, "docker.compose.service:demo:web", "docker.container:compose-container", "instance")
	assertRelationship(t, payload.Relationships, "docker.swarm.service:service-1", "docker.swarm.task:task-1", "owns")
	assertRelationship(t, payload.Relationships, "docker.swarm.node:node-1", "docker.swarm.task:task-1", "runs")
	assertRelationship(t, payload.Relationships, "docker.swarm.task:task-1", "docker.container:swarm-container", "realized_by")
	assertNoDanglingRelationships(t, payload)

	firstJSON, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	second, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	secondJSON, _ := json.Marshal(second)
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("full snapshot is not deterministic:\n%s\n%s", firstJSON, secondJSON)
	}
}

func TestWorkerBuildsLocalSwarmTopologyFromContainerLabels(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/info":
			fmt.Fprint(w, `{"ID":"worker-engine","Name":"worker-a","Swarm":{"NodeID":"worker-node","NodeAddr":"10.0.0.2","LocalNodeState":"active","ControlAvailable":false}}`)
		case "/containers/json":
			fmt.Fprint(w, `[{"Id":"container-1","Names":["/api.3.task"],"Image":"api:v1","State":"running","Labels":{"com.docker.swarm.service.id":"service-1","com.docker.swarm.service.name":"api","com.docker.swarm.task.id":"task-1","com.docker.swarm.task.name":"api.3.task-1"}}]`)
		default:
			t.Fatalf("worker must not request manager endpoint %s", r.URL.Path)
		}
	}))
	defer server.Close()
	provider, err := New(Config{Endpoint: server.URL, InsecureAllowHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resources := byID(payload.Resources)
	for _, id := range []string{"docker.swarm.node:worker-node", "docker.swarm.service:service-1", "docker.swarm.task:task-1"} {
		if _, ok := resources[id]; !ok {
			t.Errorf("missing worker resource %q", id)
		}
	}
	assertRelationship(t, payload.Relationships, "docker.swarm.node:worker-node", "docker.swarm.task:task-1", "runs")
}

func TestContainerSelectionAndSafeEndpoint(t *testing.T) {
	t.Parallel()
	containers := []containerSummary{
		{ID: "default", Labels: map[string]string{}},
		{ID: "enabled", Labels: map[string]string{monitorLabel: "true"}},
		{ID: "disabled", Labels: map[string]string{monitorLabel: "false"}},
	}
	selected := selectContainers(containers, false)
	if len(selected) != 2 || selected[0].ID != "default" || selected[1].ID != "enabled" {
		t.Fatalf("default selection = %#v", selected)
	}
	selected = selectContainers(containers, true)
	if len(selected) != 1 || selected[0].ID != "enabled" {
		t.Fatalf("opt-in selection = %#v", selected)
	}
	if _, err := New(Config{Endpoint: "http://docker.example:2375"}); err == nil || !strings.Contains(err.Error(), "insecure_allow_http") {
		t.Fatalf("unsafe endpoint error = %v", err)
	}
}

func TestSafeLabelsRequireExplicitExport(t *testing.T) {
	labels := safeLabels(map[string]string{
		"com.example.secret":         "do-not-export",
		"com.docker.compose.project": "demo",
		"komari.disky.label.site":    "lab-a",
	})
	if _, exists := labels["com.example.secret"]; exists {
		t.Fatal("arbitrary Docker label was exported")
	}
	if labels["com.docker.compose.project"] != "demo" || labels["site"] != "lab-a" {
		t.Fatalf("safe labels = %#v", labels)
	}
}

func TestProviderDoesNotExposeHostMetrics(t *testing.T) {
	t.Parallel()
	provider, err := New(Config{Endpoint: "unix:///tmp/docker.sock"})
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(provider.Descriptor())
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"host.cpu", "host.memory", "host.disk", "host.network"} {
		if strings.Contains(string(manifest), forbidden) {
			t.Errorf("Docker provider duplicated standard capability %q: %s", forbidden, manifest)
		}
	}
}

func byID(resources []extensions.Resource) map[string]extensions.Resource {
	result := make(map[string]extensions.Resource, len(resources))
	for _, resource := range resources {
		result[resource.ID] = resource
	}
	return result
}

func assertRelationship(t *testing.T, relationships []extensions.Relationship, source, target, relationshipType string) {
	t.Helper()
	for _, relationship := range relationships {
		if relationship.Source == source && relationship.Target == target && relationship.Type == relationshipType {
			return
		}
	}
	t.Errorf("missing relationship %s -[%s]-> %s", source, relationshipType, target)
}

func assertNoDanglingRelationships(t *testing.T, payload extensions.Payload) {
	t.Helper()
	resources := byID(payload.Resources)
	for _, relationship := range payload.Relationships {
		if _, exists := resources[relationship.Source]; !exists {
			t.Errorf("relationship has missing source %q: %#v", relationship.Source, relationship)
		}
		if _, exists := resources[relationship.Target]; !exists {
			t.Errorf("relationship has missing target %q: %#v", relationship.Target, relationship)
		}
	}
}
