// Package docker discovers Docker Engine, container, Compose, and Swarm
// resources. It intentionally does not collect host CPU, memory, disk, or
// network metrics; those remain the responsibility of Komari's standard Agent.
package docker

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/komari-monitor/komari-agent/extensions"
)

const (
	maxResponseBytes  = 32 << 20
	defaultEndpoint   = "unix:///var/run/docker.sock"
	monitorLabel      = "komari.disky.monitor"
	exportLabelPrefix = "komari.disky.label."
)

type Config struct {
	Instance            string
	Endpoint            string
	IncludeStopped      bool
	RequireMonitorLabel bool
	TTLSeconds          uint32
	Timeout             time.Duration
	TLSCAFile           string
	TLSCertFile         string
	TLSKeyFile          string
	InsecureSkipVerify  bool
	InsecureAllowHTTP   bool
}

type Provider struct {
	config  Config
	baseURL string
	http    *http.Client
}

func New(config Config) (*Provider, error) {
	if config.Instance == "" {
		config.Instance = "local"
	}
	if config.Endpoint == "" {
		config.Endpoint = defaultEndpoint
	}
	if config.TTLSeconds == 0 {
		config.TTLSeconds = 90
	}
	if config.Timeout <= 0 {
		config.Timeout = 10 * time.Second
	}
	baseURL, client, err := dockerHTTPClient(config)
	if err != nil {
		return nil, err
	}
	return &Provider{config: config, baseURL: baseURL, http: client}, nil
}

func (p *Provider) Descriptor() extensions.Descriptor {
	return extensions.Descriptor{
		Name: "docker", Instance: p.config.Instance, TTLSeconds: p.config.TTLSeconds,
		Capabilities: []string{
			"docker.engine", "docker.container", "docker.compose", "docker.swarm",
		},
	}
}

type engineInfo struct {
	ID              string `json:"ID"`
	Name            string `json:"Name"`
	ServerVersion   string `json:"ServerVersion"`
	OperatingSystem string `json:"OperatingSystem"`
	OSType          string `json:"OSType"`
	Architecture    string `json:"Architecture"`
	Driver          string `json:"Driver"`
	Swarm           struct {
		NodeID           string `json:"NodeID"`
		NodeAddr         string `json:"NodeAddr"`
		LocalNodeState   string `json:"LocalNodeState"`
		ControlAvailable bool   `json:"ControlAvailable"`
		Cluster          *struct {
			ID string `json:"ID"`
		} `json:"Cluster"`
	} `json:"Swarm"`
}

type containerSummary struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	Created int64             `json:"Created"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Labels  map[string]string `json:"Labels"`
}

type swarmNode struct {
	ID      string `json:"ID"`
	Version struct {
		Index uint64 `json:"Index"`
	} `json:"Version"`
	Spec struct {
		Annotations struct {
			Name   string            `json:"Name"`
			Labels map[string]string `json:"Labels"`
		} `json:"Annotations"`
		Role         string `json:"Role"`
		Availability string `json:"Availability"`
	} `json:"Spec"`
	Description struct {
		Hostname string `json:"Hostname"`
		Platform struct {
			Architecture string `json:"Architecture"`
			OS           string `json:"OS"`
		} `json:"Platform"`
		Engine struct {
			EngineVersion string `json:"EngineVersion"`
		} `json:"Engine"`
	} `json:"Description"`
	Status struct {
		State   string `json:"State"`
		Message string `json:"Message"`
		Addr    string `json:"Addr"`
	} `json:"Status"`
	ManagerStatus *struct {
		Leader       bool   `json:"Leader"`
		Reachability string `json:"Reachability"`
		Addr         string `json:"Addr"`
	} `json:"ManagerStatus"`
}

type swarmService struct {
	ID      string `json:"ID"`
	Version struct {
		Index uint64 `json:"Index"`
	} `json:"Version"`
	Spec struct {
		Annotations struct {
			Name   string            `json:"Name"`
			Labels map[string]string `json:"Labels"`
		} `json:"Annotations"`
		TaskTemplate struct {
			ContainerSpec struct {
				Image string `json:"Image"`
			} `json:"ContainerSpec"`
		} `json:"TaskTemplate"`
		Mode struct {
			Replicated *struct {
				Replicas *uint64 `json:"Replicas"`
			} `json:"Replicated"`
			Global *struct{} `json:"Global"`
		} `json:"Mode"`
	} `json:"Spec"`
	UpdateStatus *struct {
		State   string `json:"State"`
		Message string `json:"Message"`
	} `json:"UpdateStatus"`
	ServiceStatus *struct {
		RunningTasks uint64 `json:"RunningTasks"`
		DesiredTasks uint64 `json:"DesiredTasks"`
	} `json:"ServiceStatus"`
}

type swarmTask struct {
	ID        string `json:"ID"`
	ServiceID string `json:"ServiceID"`
	NodeID    string `json:"NodeID"`
	Slot      uint64 `json:"Slot"`
	Version   struct {
		Index uint64 `json:"Index"`
	} `json:"Version"`
	DesiredState string `json:"DesiredState"`
	Status       struct {
		State           string `json:"State"`
		Message         string `json:"Message"`
		Err             string `json:"Err"`
		ContainerStatus struct {
			ContainerID string `json:"ContainerID"`
		} `json:"ContainerStatus"`
	} `json:"Status"`
	Spec struct {
		ContainerSpec struct {
			Image string `json:"Image"`
		} `json:"ContainerSpec"`
	} `json:"Spec"`
}

func (p *Provider) Collect(ctx context.Context) (extensions.Payload, error) {
	var info engineInfo
	if err := p.getJSON(ctx, "/info", &info); err != nil {
		return extensions.Payload{}, fmt.Errorf("docker info: %w", err)
	}
	all := "0"
	if p.config.IncludeStopped {
		all = "1"
	}
	var containers []containerSummary
	if err := p.getJSON(ctx, "/containers/json?all="+all, &containers); err != nil {
		return extensions.Payload{}, fmt.Errorf("list containers: %w", err)
	}
	containers = selectContainers(containers, p.config.RequireMonitorLabel)

	builder := newSnapshotBuilder(info, p.config.Instance)
	builder.addContainers(containers)
	if strings.EqualFold(info.Swarm.LocalNodeState, "active") {
		if info.Swarm.ControlAvailable {
			var nodes []swarmNode
			var services []swarmService
			var tasks []swarmTask
			if err := p.getJSON(ctx, "/nodes", &nodes); err != nil {
				return extensions.Payload{}, fmt.Errorf("list swarm nodes: %w", err)
			}
			if err := p.getJSON(ctx, "/services?status=true", &services); err != nil {
				return extensions.Payload{}, fmt.Errorf("list swarm services: %w", err)
			}
			if err := p.getJSON(ctx, "/tasks", &tasks); err != nil {
				return extensions.Payload{}, fmt.Errorf("list swarm tasks: %w", err)
			}
			builder.addSwarmAPI(nodes, services, tasks)
		} else {
			builder.addLocalSwarmNode(info)
			builder.addSwarmFromContainers(containers, info.Swarm.NodeID)
		}
	}
	return builder.payload(), nil
}

type snapshotBuilder struct {
	resources     map[string]extensions.Resource
	relationships map[string]extensions.Relationship
	engineID      string
}

func newSnapshotBuilder(info engineInfo, fallbackID string) *snapshotBuilder {
	engineIdentity := firstNonEmpty(info.ID, fallbackID)
	engineID := resourceID("docker.engine", engineIdentity)
	b := &snapshotBuilder{
		resources: make(map[string]extensions.Resource), relationships: make(map[string]extensions.Relationship),
		engineID: engineID,
	}
	clusterID := ""
	if info.Swarm.Cluster != nil {
		clusterID = info.Swarm.Cluster.ID
	}
	b.addResource(extensions.Resource{
		ID: engineID, Type: "docker.engine", Name: firstNonEmpty(info.Name, fallbackID), Status: "running",
		Labels: map[string]string{"docker.engine.id": info.ID},
		Attributes: attributes(map[string]any{
			"server_version": info.ServerVersion, "operating_system": info.OperatingSystem,
			"os_type": info.OSType, "architecture": info.Architecture, "storage_driver": info.Driver,
			"swarm_state":             info.Swarm.LocalNodeState,
			"swarm_control_available": info.Swarm.ControlAvailable,
			"swarm_cluster_id":        clusterID,
		}),
	})
	return b
}

func (b *snapshotBuilder) addContainers(containers []containerSummary) {
	sort.Slice(containers, func(i, j int) bool { return containers[i].ID < containers[j].ID })
	for _, container := range containers {
		containerID := resourceID("docker.container", container.ID)
		name := strings.TrimPrefix(first(container.Names), "/")
		b.addResource(extensions.Resource{
			ID: containerID, Type: "docker.container", Name: firstNonEmpty(name, shortID(container.ID)), Status: container.State,
			Labels: safeLabels(container.Labels),
			Attributes: attributes(map[string]any{
				"container_id": container.ID, "image": container.Image, "image_id": container.ImageID,
				"created": container.Created, "status_text": container.Status,
			}),
		})
		b.addRelationship(b.engineID, containerID, "contains", nil)
		b.addCompose(container, containerID)
	}
}

func (b *snapshotBuilder) addCompose(container containerSummary, containerID string) {
	project := container.Labels["com.docker.compose.project"]
	if project == "" {
		return
	}
	service := firstNonEmpty(container.Labels["com.docker.compose.service"], "unknown")
	projectID := resourceID("docker.compose.project", project)
	serviceID := resourceID("docker.compose.service", project, service)
	projectStatus := aggregateWorkloadStatus(b.resources[projectID].Status, container.State)
	serviceStatus := aggregateWorkloadStatus(b.resources[serviceID].Status, container.State)
	b.addResource(extensions.Resource{
		ID: projectID, Type: "docker.compose.project", Name: project, Status: projectStatus,
		Labels: labelSubset(container.Labels, "com.docker.compose.project"),
	})
	b.addResource(extensions.Resource{
		ID: serviceID, Type: "docker.compose.service", Name: service, Status: serviceStatus,
		Labels: labelSubset(container.Labels, "com.docker.compose.project", "com.docker.compose.service"),
	})
	b.addRelationship(b.engineID, projectID, "contains", nil)
	b.addRelationship(projectID, serviceID, "contains", nil)
	b.addRelationship(serviceID, containerID, "instance", attributes(map[string]any{
		"container_number": container.Labels["com.docker.compose.container-number"],
		"oneoff":           container.Labels["com.docker.compose.oneoff"],
	}))
}

func (b *snapshotBuilder) addLocalSwarmNode(info engineInfo) {
	if info.Swarm.NodeID == "" {
		return
	}
	nodeID := resourceID("docker.swarm.node", info.Swarm.NodeID)
	b.addResource(extensions.Resource{
		ID: nodeID, Type: "docker.swarm.node", Name: firstNonEmpty(info.Name, shortID(info.Swarm.NodeID)),
		Status:     info.Swarm.LocalNodeState,
		Attributes: attributes(map[string]any{"node_id": info.Swarm.NodeID, "address": info.Swarm.NodeAddr, "local": true}),
	})
	b.addRelationship(b.engineID, nodeID, "observes", nil)
}

func (b *snapshotBuilder) addSwarmFromContainers(containers []containerSummary, localNodeID string) {
	for _, container := range containers {
		labels := container.Labels
		serviceID := labels["com.docker.swarm.service.id"]
		taskID := labels["com.docker.swarm.task.id"]
		if serviceID == "" && taskID == "" {
			continue
		}
		serviceName := firstNonEmpty(labels["com.docker.swarm.service.name"], serviceID)
		serviceIdentity := firstNonEmpty(serviceID, serviceName)
		taskIdentity := firstNonEmpty(taskID, labels["com.docker.swarm.task.name"], container.ID)
		serviceResourceID := resourceID("docker.swarm.service", serviceIdentity)
		taskResourceID := resourceID("docker.swarm.task", taskIdentity)
		containerID := resourceID("docker.container", container.ID)
		b.addResource(extensions.Resource{
			ID: serviceResourceID, Type: "docker.swarm.service", Name: serviceName, Status: "active",
			Attributes: attributes(map[string]any{"service_id": serviceID, "local_view": true}),
		})
		b.addResource(extensions.Resource{
			ID: taskResourceID, Type: "docker.swarm.task", Name: firstNonEmpty(labels["com.docker.swarm.task.name"], shortID(taskID)),
			Status: container.State,
			Attributes: attributes(map[string]any{
				"task_id": taskID, "slot": swarmSlot(labels["com.docker.swarm.task.name"]), "local_view": true,
			}),
		})
		b.addRelationship(b.engineID, serviceResourceID, "observes", nil)
		b.addRelationship(serviceResourceID, taskResourceID, "owns", nil)
		if localNodeID != "" {
			b.addRelationship(resourceID("docker.swarm.node", localNodeID), taskResourceID, "runs", nil)
		}
		b.addRelationship(taskResourceID, containerID, "realized_by", nil)
	}
}

func (b *snapshotBuilder) addSwarmAPI(nodes []swarmNode, services []swarmService, tasks []swarmTask) {
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	for _, node := range nodes {
		id := resourceID("docker.swarm.node", node.ID)
		attrs := map[string]any{
			"node_id": node.ID, "role": node.Spec.Role, "availability": node.Spec.Availability,
			"hostname": node.Description.Hostname, "architecture": node.Description.Platform.Architecture,
			"os": node.Description.Platform.OS, "engine_version": node.Description.Engine.EngineVersion,
			"address": node.Status.Addr, "message": node.Status.Message, "version_index": node.Version.Index,
		}
		if node.ManagerStatus != nil {
			attrs["manager"] = true
			attrs["leader"] = node.ManagerStatus.Leader
			attrs["reachability"] = node.ManagerStatus.Reachability
			attrs["manager_address"] = node.ManagerStatus.Addr
		}
		b.addResource(extensions.Resource{
			ID: id, Type: "docker.swarm.node", Name: firstNonEmpty(node.Description.Hostname, node.Spec.Annotations.Name, shortID(node.ID)),
			Status: node.Status.State, Labels: safeLabels(node.Spec.Annotations.Labels), Attributes: attributes(attrs),
		})
		b.addRelationship(b.engineID, id, "observes", nil)
	}

	sort.Slice(services, func(i, j int) bool { return services[i].ID < services[j].ID })
	for _, service := range services {
		id := resourceID("docker.swarm.service", service.ID)
		mode := "global"
		var replicas any
		if service.Spec.Mode.Replicated != nil {
			mode = "replicated"
			if service.Spec.Mode.Replicated.Replicas != nil {
				replicas = *service.Spec.Mode.Replicated.Replicas
			}
		}
		status := "active"
		attrs := map[string]any{
			"service_id": service.ID, "image": service.Spec.TaskTemplate.ContainerSpec.Image,
			"mode": mode, "replicas": replicas, "version_index": service.Version.Index,
		}
		metrics := map[string]float64{}
		if service.UpdateStatus != nil {
			status = firstNonEmpty(service.UpdateStatus.State, status)
			attrs["update_message"] = service.UpdateStatus.Message
		}
		if service.ServiceStatus != nil {
			metrics["tasks.running"] = float64(service.ServiceStatus.RunningTasks)
			metrics["tasks.desired"] = float64(service.ServiceStatus.DesiredTasks)
		}
		b.addResource(extensions.Resource{
			ID: id, Type: "docker.swarm.service", Name: firstNonEmpty(service.Spec.Annotations.Name, shortID(service.ID)),
			Status: status, Labels: safeLabels(service.Spec.Annotations.Labels), Attributes: attributes(attrs), Metrics: metrics,
		})
		b.addRelationship(b.engineID, id, "observes", nil)
	}

	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	for _, task := range tasks {
		id := resourceID("docker.swarm.task", task.ID)
		b.addResource(extensions.Resource{
			ID: id, Type: "docker.swarm.task", Name: firstNonEmpty(task.ID, "task"), Status: task.Status.State,
			Attributes: attributes(map[string]any{
				"task_id": task.ID, "slot": task.Slot, "desired_state": task.DesiredState,
				"message": task.Status.Message, "error": task.Status.Err,
				"container_id": task.Status.ContainerStatus.ContainerID,
				"image":        task.Spec.ContainerSpec.Image, "version_index": task.Version.Index,
			}),
		})
		if task.ServiceID != "" {
			serviceID := resourceID("docker.swarm.service", task.ServiceID)
			if _, exists := b.resources[serviceID]; exists {
				b.addRelationship(serviceID, id, "owns", nil)
			}
		}
		if task.NodeID != "" {
			nodeID := resourceID("docker.swarm.node", task.NodeID)
			if _, exists := b.resources[nodeID]; exists {
				b.addRelationship(nodeID, id, "runs", nil)
			}
		}
		if task.Status.ContainerStatus.ContainerID != "" {
			containerID := resourceID("docker.container", task.Status.ContainerStatus.ContainerID)
			if _, exists := b.resources[containerID]; exists {
				b.addRelationship(id, containerID, "realized_by", nil)
			}
		}
	}
}

func (b *snapshotBuilder) addResource(resource extensions.Resource) {
	if resource.Labels == nil {
		resource.Labels = map[string]string{}
	}
	if resource.Attributes == nil {
		resource.Attributes = map[string]json.RawMessage{}
	}
	if resource.Metrics == nil {
		resource.Metrics = map[string]float64{}
	}
	b.resources[resource.ID] = resource
}

func (b *snapshotBuilder) addRelationship(source, target, relationshipType string, attrs map[string]json.RawMessage) {
	if source == "" || target == "" {
		return
	}
	key := source + "\x00" + target + "\x00" + relationshipType
	b.relationships[key] = extensions.Relationship{Source: source, Target: target, Type: relationshipType, Attributes: attrs}
}

func (b *snapshotBuilder) payload() extensions.Payload {
	resources := make([]extensions.Resource, 0, len(b.resources))
	for _, resource := range b.resources {
		resources = append(resources, resource)
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].ID < resources[j].ID })
	relationships := make([]extensions.Relationship, 0, len(b.relationships))
	for _, relationship := range b.relationships {
		relationships = append(relationships, relationship)
	}
	sort.Slice(relationships, func(i, j int) bool {
		if relationships[i].Source != relationships[j].Source {
			return relationships[i].Source < relationships[j].Source
		}
		if relationships[i].Target != relationships[j].Target {
			return relationships[i].Target < relationships[j].Target
		}
		return relationships[i].Type < relationships[j].Type
	})
	return extensions.Payload{Resources: resources, Relationships: relationships}
}

func (p *Provider) getJSON(ctx context.Context, path string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+path, nil)
	if err != nil {
		return err
	}
	response, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("Docker API response exceeds %d bytes", maxResponseBytes)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Docker API returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, target); err != nil {
		return fmt.Errorf("decode Docker API response: %w", err)
	}
	return nil
}

func dockerHTTPClient(config Config) (string, *http.Client, error) {
	parsed, err := url.Parse(config.Endpoint)
	if err != nil {
		return "", nil, fmt.Errorf("invalid Docker endpoint: %w", err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	var baseURL string
	switch strings.ToLower(parsed.Scheme) {
	case "unix":
		if parsed.Path == "" {
			return "", nil, fmt.Errorf("Docker unix endpoint has no socket path")
		}
		socket := filepath.Clean(parsed.Path)
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: config.Timeout}).DialContext(ctx, "unix", socket)
		}
		baseURL = "http://docker"
	case "https":
		tlsConfig, err := dockerTLSConfig(config)
		if err != nil {
			return "", nil, err
		}
		transport.TLSClientConfig = tlsConfig
		baseURL = strings.TrimRight(config.Endpoint, "/")
	case "http", "tcp":
		if !config.InsecureAllowHTTP {
			return "", nil, fmt.Errorf("plain Docker API requires insecure_allow_http=true")
		}
		if parsed.Scheme == "tcp" {
			baseURL = "http://" + parsed.Host
		} else {
			baseURL = strings.TrimRight(config.Endpoint, "/")
		}
	default:
		return "", nil, fmt.Errorf("unsupported Docker endpoint scheme %q", parsed.Scheme)
	}
	return baseURL, &http.Client{Timeout: config.Timeout, Transport: transport}, nil
}

func dockerTLSConfig(config Config) (*tls.Config, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: config.InsecureSkipVerify} //nolint:gosec // Explicit private-engine option.
	if config.TLSCAFile != "" {
		pem, err := os.ReadFile(config.TLSCAFile)
		if err != nil {
			return nil, fmt.Errorf("read Docker CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("Docker CA file contains no certificates")
		}
		tlsConfig.RootCAs = pool
	}
	if config.TLSCertFile != "" || config.TLSKeyFile != "" {
		if config.TLSCertFile == "" || config.TLSKeyFile == "" {
			return nil, fmt.Errorf("Docker TLS certificate and key must be configured together")
		}
		certificate, err := tls.LoadX509KeyPair(config.TLSCertFile, config.TLSKeyFile)
		if err != nil {
			return nil, fmt.Errorf("load Docker client certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{certificate}
	}
	return tlsConfig, nil
}

func selectContainers(containers []containerSummary, requireLabel bool) []containerSummary {
	selected := make([]containerSummary, 0, len(containers))
	for _, container := range containers {
		value, present := container.Labels[monitorLabel]
		if present && !enabled(value) {
			continue
		}
		if requireLabel && (!present || !enabled(value)) {
			continue
		}
		selected = append(selected, container)
	}
	return selected
}

func enabled(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on", "enabled":
		return true
	default:
		return false
	}
}

func attributes(values map[string]any) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		if value == nil {
			continue
		}
		encoded, err := json.Marshal(value)
		if err == nil {
			result[key] = encoded
		}
	}
	return result
}

func safeLabels(labels map[string]string) map[string]string {
	copy := make(map[string]string)
	for key, value := range labels {
		if strings.HasPrefix(key, exportLabelPrefix) {
			exportedKey := strings.TrimPrefix(key, exportLabelPrefix)
			if exportedKey != "" {
				copy[exportedKey] = value
			}
			continue
		}
		switch key {
		case "com.docker.compose.project", "com.docker.compose.service", "com.docker.compose.container-number",
			"com.docker.compose.oneoff", "com.docker.swarm.service.id", "com.docker.swarm.service.name",
			"com.docker.swarm.task.id", "com.docker.swarm.task.name", monitorLabel:
			copy[key] = value
		}
	}
	return copy
}

func labelSubset(labels map[string]string, keys ...string) map[string]string {
	result := make(map[string]string, len(keys))
	for _, key := range keys {
		if value := labels[key]; value != "" {
			result[key] = value
		}
	}
	return result
}

func resourceID(resourceType string, components ...string) string {
	parts := []string{resourceType}
	for _, component := range components {
		component = strings.TrimSpace(component)
		if component == "" {
			component = "unknown"
		}
		parts = append(parts, url.QueryEscape(component))
	}
	return strings.Join(parts, ":")
}

func swarmSlot(taskName string) uint64 {
	parts := strings.Split(taskName, ".")
	if len(parts) < 3 {
		return 0
	}
	slot, _ := strconv.ParseUint(parts[len(parts)-2], 10, 64)
	return slot
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func shortID(value string) string {
	if len(value) > 12 {
		return value[:12]
	}
	return value
}

func aggregateWorkloadStatus(existing, current string) string {
	if existing == "running" || current == "running" {
		return "running"
	}
	return firstNonEmpty(current, existing, "unknown")
}
