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
                  {"Id":"swarm-container","Names":["/api.2.task"],"Image":"api:v1","ImageID":"sha256:api","Created":12,"State":"running","Status":"Up","Labels":{"com.docker.swarm.service.id":"service-1","com.docker.swarm.service.name":"api","com.docker.swarm.task.id":"task-1","com.docker.swarm.task.name":"api.2.task-1","com.docker.stack.namespace":"demo-stack"}}
                ]`)
		case "/containers/plain-container/json":
			fmt.Fprint(w, `{"Name":"/redis","RestartCount":2,"Config":{"Hostname":"redis"},"State":{"StartedAt":"2026-08-07T00:00:00Z","Health":{"Status":"healthy","FailingStreak":0}},"HostConfig":{"NetworkMode":"bridge"},"Mounts":[{"Type":"volume","Name":"redis-data","Source":"/var/lib/docker/volumes/redis-data/_data","Destination":"/data","Driver":"local","Mode":"z","RW":true}],"NetworkSettings":{"Ports":{"6379/tcp":[{"HostIp":"127.0.0.1","HostPort":"6379"}]},"Networks":{"bridge":{"NetworkID":"network-1","IPAddress":"172.17.0.2","Gateway":"172.17.0.1","MacAddress":"02:42:ac:11:00:02"}}}}`)
		case "/containers/compose-container/json", "/containers/swarm-container/json":
			fmt.Fprint(w, `{"State":{"StartedAt":"2026-08-07T00:00:00Z"},"HostConfig":{"NetworkMode":"bridge"},"Mounts":[],"NetworkSettings":{"Ports":{},"Networks":{}}}`)
		case "/containers/plain-container/stats", "/containers/compose-container/stats", "/containers/swarm-container/stats":
			if r.URL.Query().Get("stream") != "false" {
				t.Errorf("stats stream = %q", r.URL.Query().Get("stream"))
			}
			fmt.Fprint(w, `{"read":"2026-08-07T00:00:10Z","cpu_stats":{"cpu_usage":{"total_usage":300,"percpu_usage":[1,1]},"system_cpu_usage":1000,"online_cpus":2},"precpu_stats":{"cpu_usage":{"total_usage":100},"system_cpu_usage":500},"memory_stats":{"usage":1000,"limit":4000,"stats":{"inactive_file":200}},"networks":{"eth0":{"rx_bytes":10,"tx_bytes":20}},"blkio_stats":{"io_service_bytes_recursive":[{"op":"Read","value":30},{"op":"Write","value":40}]},"pids_stats":{"current":5}}`)
		case "/images/json":
			fmt.Fprint(w, `[{"Id":"sha256:redis","RepoTags":["redis:7"],"RepoDigests":["redis@sha256:abc"],"Created":9,"Size":1000,"SharedSize":100,"Containers":1},{"Id":"sha256:nginx","RepoTags":["nginx:latest"],"Created":8,"Size":2000,"Containers":1}]`)
		case "/volumes":
			fmt.Fprint(w, `{"Volumes":[{"Name":"redis-data","Driver":"local","Mountpoint":"/var/lib/docker/volumes/redis-data/_data","CreatedAt":"2026-08-01T00:00:00Z","Scope":"local","UsageData":{"Size":500,"RefCount":1}}]}`)
		case "/networks":
			fmt.Fprint(w, `[{"Name":"bridge","Id":"network-1","Created":"2026-08-01T00:00:00Z","Scope":"local","Driver":"bridge","EnableIPv6":false,"Internal":false,"Attachable":false,"Ingress":false,"IPAM":{"Driver":"default","Config":[{"Subnet":"172.17.0.0/16","Gateway":"172.17.0.1"}]},"Containers":{"plain-container":{"Name":"redis","EndpointID":"endpoint-1","IPv4Address":"172.17.0.2/16"}}}]`)
		case "/system/df":
			fmt.Fprint(w, `{"LayersSize":3000,"BuildCache":[{"Size":400,"InUse":false},{"Size":100,"InUse":true}]}`)
		case "/nodes":
			fmt.Fprint(w, `[{"ID":"node-1","Version":{"Index":2},"Spec":{"Name":"node-a","Labels":{"zone":"a"},"Role":"manager","Availability":"active"},"Description":{"Hostname":"node-a","Platform":{"Architecture":"x86_64","OS":"linux"},"Engine":{"EngineVersion":"28.0.0"}},"Status":{"State":"ready","Addr":"10.0.0.1"},"ManagerStatus":{"Leader":true,"Reachability":"reachable","Addr":"10.0.0.1:2377"}}]`)
		case "/services":
			if r.URL.Query().Get("status") != "true" {
				t.Errorf("status query = %q", r.URL.Query().Get("status"))
			}
			fmt.Fprint(w, `[{"ID":"service-1","Version":{"Index":3},"Spec":{"Name":"api","Labels":{"team":"platform","com.docker.stack.namespace":"demo-stack"},"TaskTemplate":{"ContainerSpec":{"Image":"api:v1"}},"Mode":{"Replicated":{"Replicas":2}}},"UpdateStatus":{"State":"completed","Message":"update completed"},"ServiceStatus":{"RunningTasks":1,"DesiredTasks":2}}]`)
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
		"docker.swarm.stack:demo-stack",
		"docker.swarm.service:service-1",
		"docker.swarm.task:task-1",
		"docker.image:redis",
		"docker.volume:redis-data",
		"docker.network:network-1",
	} {
		if _, ok := resources[id]; !ok {
			t.Errorf("missing resource %q", id)
		}
	}
	service := resources["docker.swarm.service:service-1"]
	if service.Metrics["tasks.running"] != 1 || service.Metrics["tasks.desired"] != 2 {
		t.Fatalf("unexpected service metrics: %#v", service.Metrics)
	}
	if service.Status != "degraded" {
		t.Fatalf("service operational status = %q, want degraded", service.Status)
	}
	if got := string(service.Attributes["update_state"]); got != `"completed"` {
		t.Fatalf("service update state = %s", got)
	}
	stack := resources["docker.swarm.stack:demo-stack"]
	if stack.Status != "degraded" || stack.Metrics["services.total"] != 1 || stack.Metrics["tasks.running"] != 1 {
		t.Fatalf("unexpected stack summary: %#v", stack)
	}
	container := resources["docker.container:plain-container"]
	if container.Metrics["cpu.percent"] != 80 || container.Metrics["memory.used_bytes"] != 800 || container.Metrics["network.rx_bytes"] != 10 {
		t.Fatalf("unexpected container metrics: %#v", container.Metrics)
	}
	if got := string(container.Attributes["health"]); got != `"healthy"` {
		t.Fatalf("container health = %s", got)
	}
	if resources["docker.engine:engine-id"].Metrics["storage.build_cache_reclaimable_bytes"] != 400 {
		t.Fatalf("unexpected engine storage metrics: %#v", resources["docker.engine:engine-id"].Metrics)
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
	assertRelationship(t, payload.Relationships, "docker.engine:engine-id", "docker.swarm.stack:demo-stack", "contains")
	assertRelationship(t, payload.Relationships, "docker.swarm.stack:demo-stack", "docker.swarm.service:service-1", "contains")
	assertRelationship(t, payload.Relationships, "docker.swarm.service:service-1", "docker.swarm.task:task-1", "owns")
	assertRelationship(t, payload.Relationships, "docker.swarm.node:node-1", "docker.swarm.task:task-1", "runs")
	assertRelationship(t, payload.Relationships, "docker.swarm.task:task-1", "docker.container:swarm-container", "realized_by")
	assertRelationship(t, payload.Relationships, "docker.image:redis", "docker.container:plain-container", "used_by")
	assertRelationship(t, payload.Relationships, "docker.volume:redis-data", "docker.container:plain-container", "mounted_by")
	assertRelationship(t, payload.Relationships, "docker.network:network-1", "docker.container:plain-container", "attached_to")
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
			fmt.Fprint(w, `[{"Id":"container-1","Names":["/api.3.task"],"Image":"api:v1","State":"running","Labels":{"com.docker.swarm.service.id":"service-1","com.docker.swarm.service.name":"api","com.docker.swarm.task.id":"task-1","com.docker.swarm.task.name":"api.3.task-1","com.docker.stack.namespace":"demo-stack"}}]`)
		case "/nodes", "/services", "/tasks":
			t.Fatalf("worker must not request manager endpoint %s", r.URL.Path)
		default:
			http.NotFound(w, r)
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
	for _, id := range []string{"docker.swarm.node:worker-node", "docker.swarm.stack:demo-stack", "docker.swarm.service:service-1", "docker.swarm.task:task-1"} {
		if _, ok := resources[id]; !ok {
			t.Errorf("missing worker resource %q", id)
		}
	}
	assertRelationship(t, payload.Relationships, "docker.swarm.node:worker-node", "docker.swarm.task:task-1", "runs")
	assertRelationship(t, payload.Relationships, "docker.swarm.stack:demo-stack", "docker.swarm.service:service-1", "contains")
}

func TestSwarmStackAssignmentsInferDokployServiceFamily(t *testing.T) {
	services := make([]swarmService, 3)
	for index, name := range []string{"dokploy-postgres", "dokploy-redis", "dokploy"} {
		services[index].ID = name + "-id"
		services[index].Spec.Name = name
	}
	assignments := swarmStackAssignments(services)
	for _, service := range services {
		assignment, ok := assignments[service.ID]
		if !ok || assignment.Name != "dokploy" || assignment.Method != "service_name_root" {
			t.Fatalf("assignment for %s = %#v", service.ID, assignment)
		}
	}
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
		"com.docker.stack.namespace": "demo-stack",
		"komari.disky.label.site":    "lab-a",
	})
	if _, exists := labels["com.example.secret"]; exists {
		t.Fatal("arbitrary Docker label was exported")
	}
	if labels["com.docker.compose.project"] != "demo" || labels["com.docker.stack.namespace"] != "demo-stack" || labels["site"] != "lab-a" {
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
