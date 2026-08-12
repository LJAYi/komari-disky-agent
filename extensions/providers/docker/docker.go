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
	"sync"
	"time"

	"github.com/komari-monitor/komari-agent/extensions"
)

const (
	maxResponseBytes  = 32 << 20
	defaultEndpoint   = "unix:///var/run/docker.sock"
	monitorLabel      = "komari.disky.monitor"
	exportLabelPrefix = "komari.disky.label."
	swarmStackLabel   = "com.docker.stack.namespace"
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
			"docker.image", "docker.volume", "docker.network", "docker.storage",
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

type containerInspect struct {
	Name         string `json:"Name"`
	RestartCount int    `json:"RestartCount"`
	Config       struct {
		Hostname string `json:"Hostname"`
	} `json:"Config"`
	State struct {
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status        string `json:"Status"`
			FailingStreak int    `json:"FailingStreak"`
		} `json:"Health"`
	} `json:"State"`
	HostConfig struct {
		NetworkMode string `json:"NetworkMode"`
	} `json:"HostConfig"`
	Mounts []struct {
		Type        string `json:"Type"`
		Name        string `json:"Name"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		Driver      string `json:"Driver"`
		Mode        string `json:"Mode"`
		RW          bool   `json:"RW"`
		Propagation string `json:"Propagation"`
	} `json:"Mounts"`
	NetworkSettings struct {
		Ports map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"Ports"`
		Networks map[string]struct {
			NetworkID  string `json:"NetworkID"`
			IPAddress  string `json:"IPAddress"`
			Gateway    string `json:"Gateway"`
			MacAddress string `json:"MacAddress"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

type containerStats struct {
	Read     string `json:"read"`
	PreRead  string `json:"preread"`
	CPUStats struct {
		CPUUsage struct {
			TotalUsage  uint64   `json:"total_usage"`
			PercpuUsage []uint64 `json:"percpu_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs  uint32 `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
	BlkioStats struct {
		IoServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value uint64 `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
	PidsStats struct {
		Current uint64 `json:"current"`
	} `json:"pids_stats"`
}

type imageSummary struct {
	ID          string   `json:"Id"`
	RepoTags    []string `json:"RepoTags"`
	RepoDigests []string `json:"RepoDigests"`
	Created     int64    `json:"Created"`
	Size        int64    `json:"Size"`
	SharedSize  int64    `json:"SharedSize"`
	Containers  int64    `json:"Containers"`
}

type volumeList struct {
	Volumes []volumeSummary `json:"Volumes"`
}

type volumeSummary struct {
	Name       string            `json:"Name"`
	Driver     string            `json:"Driver"`
	Mountpoint string            `json:"Mountpoint"`
	CreatedAt  string            `json:"CreatedAt"`
	Scope      string            `json:"Scope"`
	Labels     map[string]string `json:"Labels"`
	UsageData  *struct {
		Size     int64 `json:"Size"`
		RefCount int64 `json:"RefCount"`
	} `json:"UsageData"`
}

type networkSummary struct {
	Name       string            `json:"Name"`
	ID         string            `json:"Id"`
	Created    string            `json:"Created"`
	Scope      string            `json:"Scope"`
	Driver     string            `json:"Driver"`
	EnableIPv6 bool              `json:"EnableIPv6"`
	Internal   bool              `json:"Internal"`
	Attachable bool              `json:"Attachable"`
	Ingress    bool              `json:"Ingress"`
	Labels     map[string]string `json:"Labels"`
	IPAM       struct {
		Driver string `json:"Driver"`
		Config []struct {
			Subnet  string `json:"Subnet"`
			IPRange string `json:"IPRange"`
			Gateway string `json:"Gateway"`
		} `json:"Config"`
	} `json:"IPAM"`
	Containers map[string]struct {
		Name        string `json:"Name"`
		EndpointID  string `json:"EndpointID"`
		MacAddress  string `json:"MacAddress"`
		IPv4Address string `json:"IPv4Address"`
		IPv6Address string `json:"IPv6Address"`
	} `json:"Containers"`
}

type systemDiskUsage struct {
	LayersSize int64 `json:"LayersSize"`
	BuildCache []struct {
		Size  int64 `json:"Size"`
		InUse bool  `json:"InUse"`
	} `json:"BuildCache"`
}

type containerEnrichment struct {
	inspect    *containerInspect
	stats      *containerStats
	inspectErr error
	statsErr   error
}

type swarmNode struct {
	ID      string `json:"ID"`
	Version struct {
		Index uint64 `json:"Index"`
	} `json:"Version"`
	Spec struct {
		Name         string            `json:"Name"`
		Labels       map[string]string `json:"Labels"`
		Role         string            `json:"Role"`
		Availability string            `json:"Availability"`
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
		Name         string            `json:"Name"`
		Labels       map[string]string `json:"Labels"`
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
	enrichment := p.enrichContainers(ctx, containers)
	builder.addContainers(containers, enrichment)
	for _, container := range containers {
		if detail := enrichment[container.ID]; detail.inspectErr != nil {
			builder.addDiagnostic("container-inspect", shortID(container.ID), detail.inspectErr)
		}
		if detail := enrichment[container.ID]; detail.statsErr != nil {
			builder.addDiagnostic("container-stats", shortID(container.ID), detail.statsErr)
		}
	}
	var images []imageSummary
	if err := p.getJSON(ctx, "/images/json?all=1", &images); err == nil {
		builder.addImages(images, containers)
	} else {
		builder.addDiagnostic("images", "engine", err)
	}
	var volumes volumeList
	if err := p.getJSON(ctx, "/volumes", &volumes); err == nil {
		builder.addVolumes(volumes.Volumes)
	} else {
		builder.addDiagnostic("volumes", "engine", err)
	}
	var networks []networkSummary
	if err := p.getJSON(ctx, "/networks", &networks); err == nil {
		builder.addNetworks(networks)
	} else {
		builder.addDiagnostic("networks", "engine", err)
	}
	var diskUsage systemDiskUsage
	if err := p.getJSON(ctx, "/system/df", &diskUsage); err == nil {
		builder.addStorageUsage(diskUsage)
	} else {
		builder.addDiagnostic("system-df", "engine", err)
	}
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

func (p *Provider) enrichContainers(ctx context.Context, containers []containerSummary) map[string]containerEnrichment {
	const workers = 6
	result := make(map[string]containerEnrichment, len(containers))
	jobs := make(chan containerSummary)
	var mutex sync.Mutex
	var wait sync.WaitGroup
	worker := func() {
		defer wait.Done()
		for container := range jobs {
			entry := containerEnrichment{}
			var inspect containerInspect
			if err := p.getJSON(ctx, "/containers/"+url.PathEscape(container.ID)+"/json", &inspect); err == nil {
				entry.inspect = &inspect
			} else {
				entry.inspectErr = err
			}
			if strings.EqualFold(container.State, "running") {
				var stats containerStats
				if err := p.getJSON(ctx, "/containers/"+url.PathEscape(container.ID)+"/stats?stream=false", &stats); err == nil {
					entry.stats = &stats
				} else {
					entry.statsErr = err
				}
			}
			mutex.Lock()
			result[container.ID] = entry
			mutex.Unlock()
		}
	}
	count := workers
	if len(containers) < count {
		count = len(containers)
	}
	for range count {
		wait.Add(1)
		go worker()
	}
	for _, container := range containers {
		jobs <- container
	}
	close(jobs)
	wait.Wait()
	return result
}

type snapshotBuilder struct {
	resources     map[string]extensions.Resource
	relationships map[string]extensions.Relationship
	engineID      string
	containerIDs  map[string]string
}

func newSnapshotBuilder(info engineInfo, fallbackID string) *snapshotBuilder {
	engineIdentity := firstNonEmpty(info.ID, fallbackID)
	engineID := resourceID("docker.engine", engineIdentity)
	b := &snapshotBuilder{
		resources: make(map[string]extensions.Resource), relationships: make(map[string]extensions.Relationship),
		engineID: engineID, containerIDs: make(map[string]string),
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

func (b *snapshotBuilder) addContainers(containers []containerSummary, enrichment map[string]containerEnrichment) {
	sort.Slice(containers, func(i, j int) bool { return containers[i].ID < containers[j].ID })
	for _, container := range containers {
		containerID := resourceID("docker.container", container.ID)
		b.containerIDs[container.ID] = containerID
		name := strings.TrimPrefix(first(container.Names), "/")
		attrs := map[string]any{
			"container_id": container.ID, "image": container.Image, "image_id": container.ImageID,
			"created": container.Created, "status_text": container.Status,
		}
		metrics := map[string]float64{}
		if detail := enrichment[container.ID]; detail.inspect != nil {
			mergeContainerInspect(attrs, detail.inspect)
			if detail.inspect.State.Health != nil {
				attrs["health"] = detail.inspect.State.Health.Status
				attrs["health_failing_streak"] = detail.inspect.State.Health.FailingStreak
			}
		}
		if detail := enrichment[container.ID]; detail.stats != nil {
			metrics = containerMetrics(detail.stats)
			attrs["stats_collected_at"] = detail.stats.Read
		}
		b.addResource(extensions.Resource{
			ID: containerID, Type: "docker.container", Name: firstNonEmpty(name, shortID(container.ID)), Status: container.State,
			Labels:     safeLabels(container.Labels),
			Attributes: attributes(attrs), Metrics: metrics,
		})
		b.addRelationship(b.engineID, containerID, "contains", nil)
		b.addCompose(container, containerID)
	}
}

func mergeContainerInspect(attrs map[string]any, inspect *containerInspect) {
	attrs["hostname"] = inspect.Config.Hostname
	attrs["restart_count"] = inspect.RestartCount
	attrs["started_at"] = inspect.State.StartedAt
	attrs["finished_at"] = inspect.State.FinishedAt
	attrs["network_mode"] = inspect.HostConfig.NetworkMode
	mounts := make([]map[string]any, 0, len(inspect.Mounts))
	for _, mount := range inspect.Mounts {
		mounts = append(mounts, map[string]any{"type": mount.Type, "name": mount.Name, "source": mount.Source,
			"destination": mount.Destination, "driver": mount.Driver, "mode": mount.Mode, "rw": mount.RW, "propagation": mount.Propagation})
	}
	attrs["mounts"] = mounts
	ports := make([]map[string]any, 0, len(inspect.NetworkSettings.Ports))
	for containerPort, bindings := range inspect.NetworkSettings.Ports {
		if len(bindings) == 0 {
			ports = append(ports, map[string]any{"container_port": containerPort})
			continue
		}
		for _, binding := range bindings {
			ports = append(ports, map[string]any{"container_port": containerPort, "host_ip": binding.HostIP, "host_port": binding.HostPort})
		}
	}
	sort.Slice(ports, func(i, j int) bool { return fmt.Sprint(ports[i]) < fmt.Sprint(ports[j]) })
	attrs["ports"] = ports
	networks := make([]map[string]any, 0, len(inspect.NetworkSettings.Networks))
	for name, network := range inspect.NetworkSettings.Networks {
		networks = append(networks, map[string]any{"name": name, "network_id": network.NetworkID, "ip_address": network.IPAddress,
			"gateway": network.Gateway, "mac_address": network.MacAddress})
	}
	sort.Slice(networks, func(i, j int) bool { return fmt.Sprint(networks[i]["name"]) < fmt.Sprint(networks[j]["name"]) })
	attrs["networks"] = networks
}

func containerMetrics(stats *containerStats) map[string]float64 {
	metrics := map[string]float64{}
	var cpuDelta, systemDelta uint64
	if stats.CPUStats.CPUUsage.TotalUsage >= stats.PreCPUStats.CPUUsage.TotalUsage {
		cpuDelta = stats.CPUStats.CPUUsage.TotalUsage - stats.PreCPUStats.CPUUsage.TotalUsage
	}
	if stats.CPUStats.SystemUsage >= stats.PreCPUStats.SystemUsage {
		systemDelta = stats.CPUStats.SystemUsage - stats.PreCPUStats.SystemUsage
	}
	cpus := stats.CPUStats.OnlineCPUs
	if cpus == 0 {
		cpus = uint32(len(stats.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpuDelta > 0 && systemDelta > 0 && cpus > 0 {
		metrics["cpu.percent"] = float64(cpuDelta) / float64(systemDelta) * float64(cpus) * 100
	}
	cache := stats.MemoryStats.Stats["inactive_file"]
	if cache == 0 {
		cache = stats.MemoryStats.Stats["cache"]
	}
	used := stats.MemoryStats.Usage
	if cache < used {
		used -= cache
	}
	metrics["memory.used_bytes"] = float64(used)
	metrics["memory.limit_bytes"] = float64(stats.MemoryStats.Limit)
	if stats.MemoryStats.Limit > 0 {
		metrics["memory.percent"] = float64(used) / float64(stats.MemoryStats.Limit) * 100
	}
	var rx, tx uint64
	for _, network := range stats.Networks {
		rx += network.RxBytes
		tx += network.TxBytes
	}
	metrics["network.rx_bytes"] = float64(rx)
	metrics["network.tx_bytes"] = float64(tx)
	var read, write uint64
	for _, item := range stats.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(item.Op) {
		case "read":
			read += item.Value
		case "write":
			write += item.Value
		}
	}
	metrics["block.read_bytes"] = float64(read)
	metrics["block.write_bytes"] = float64(write)
	metrics["pids.current"] = float64(stats.PidsStats.Current)
	return metrics
}

func (b *snapshotBuilder) addImages(images []imageSummary, containers []containerSummary) {
	sort.Slice(images, func(i, j int) bool { return images[i].ID < images[j].ID })
	for _, image := range images {
		id := resourceID("docker.image", strings.TrimPrefix(image.ID, "sha256:"))
		name := firstNonEmpty(first(image.RepoTags), first(image.RepoDigests), shortID(strings.TrimPrefix(image.ID, "sha256:")))
		b.addResource(extensions.Resource{ID: id, Type: "docker.image", Name: name, Status: "available",
			Attributes: attributes(map[string]any{"image_id": image.ID, "repo_tags": image.RepoTags, "repo_digests": image.RepoDigests,
				"created": image.Created, "size_bytes": image.Size, "shared_size_bytes": image.SharedSize, "containers": image.Containers}),
			Metrics: map[string]float64{"size.bytes": float64(image.Size)}})
		b.addRelationship(b.engineID, id, "contains", nil)
		for _, container := range containers {
			if container.ImageID == image.ID {
				b.addRelationship(id, b.containerIDs[container.ID], "used_by", nil)
			}
		}
	}
}

func (b *snapshotBuilder) addVolumes(volumes []volumeSummary) {
	sort.Slice(volumes, func(i, j int) bool { return volumes[i].Name < volumes[j].Name })
	for _, volume := range volumes {
		id := resourceID("docker.volume", volume.Name)
		attrs := map[string]any{"driver": volume.Driver, "mountpoint": volume.Mountpoint, "created_at": volume.CreatedAt, "scope": volume.Scope}
		metrics := map[string]float64{}
		if volume.UsageData != nil {
			attrs["ref_count"] = volume.UsageData.RefCount
			metrics["size.bytes"] = float64(volume.UsageData.Size)
			metrics["references"] = float64(volume.UsageData.RefCount)
		}
		b.addResource(extensions.Resource{ID: id, Type: "docker.volume", Name: volume.Name, Status: "available",
			Labels: safeLabels(volume.Labels), Attributes: attributes(attrs), Metrics: metrics})
		b.addRelationship(b.engineID, id, "contains", nil)
	}
	for containerID, resourceID := range b.containerIDs {
		resource := b.resources[resourceID]
		var mounts []map[string]any
		if raw := resource.Attributes["mounts"]; raw != nil && json.Unmarshal(raw, &mounts) == nil {
			for _, mount := range mounts {
				if mount["type"] == "volume" && fmt.Sprint(mount["name"]) != "" {
					volumeID := resourceIDForVolume(fmt.Sprint(mount["name"]))
					if _, exists := b.resources[volumeID]; exists {
						b.addRelationship(volumeID, b.containerIDs[containerID], "mounted_by", nil)
					}
				}
			}
		}
	}
}

func resourceIDForVolume(name string) string { return resourceID("docker.volume", name) }

func (b *snapshotBuilder) addNetworks(networks []networkSummary) {
	sort.Slice(networks, func(i, j int) bool { return networks[i].ID < networks[j].ID })
	for _, network := range networks {
		id := resourceID("docker.network", network.ID)
		subnets := make([]map[string]any, 0, len(network.IPAM.Config))
		for _, config := range network.IPAM.Config {
			subnets = append(subnets, map[string]any{"subnet": config.Subnet, "ip_range": config.IPRange, "gateway": config.Gateway})
		}
		b.addResource(extensions.Resource{ID: id, Type: "docker.network", Name: network.Name, Status: "available", Labels: safeLabels(network.Labels),
			Attributes: attributes(map[string]any{"network_id": network.ID, "created_at": network.Created, "scope": network.Scope,
				"driver": network.Driver, "ipam_driver": network.IPAM.Driver, "subnets": subnets, "enable_ipv6": network.EnableIPv6,
				"internal": network.Internal, "attachable": network.Attachable, "ingress": network.Ingress,
				"attached_containers": len(network.Containers)})})
		b.addRelationship(b.engineID, id, "contains", nil)
		for containerID := range network.Containers {
			if target := b.containerIDs[containerID]; target != "" {
				b.addRelationship(id, target, "attached_to", nil)
			}
		}
	}
}

func (b *snapshotBuilder) addStorageUsage(usage systemDiskUsage) {
	resource := b.resources[b.engineID]
	var buildSize, reclaimable int64
	for _, cache := range usage.BuildCache {
		buildSize += cache.Size
		if !cache.InUse {
			reclaimable += cache.Size
		}
	}
	resource.Metrics["storage.layers_bytes"] = float64(usage.LayersSize)
	resource.Metrics["storage.build_cache_bytes"] = float64(buildSize)
	resource.Metrics["storage.build_cache_reclaimable_bytes"] = float64(reclaimable)
	b.resources[b.engineID] = resource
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
			Labels: safeLabels(labels), Attributes: attributes(map[string]any{"service_id": serviceID, "local_view": true}),
		})
		b.addResource(extensions.Resource{
			ID: taskResourceID, Type: "docker.swarm.task", Name: firstNonEmpty(labels["com.docker.swarm.task.name"], shortID(taskID)),
			Status: container.State,
			Attributes: attributes(map[string]any{
				"task_id": taskID, "slot": swarmSlot(labels["com.docker.swarm.task.name"]), "local_view": true,
			}),
		})
		if stackName := strings.TrimSpace(labels[swarmStackLabel]); stackName != "" {
			b.addSwarmStack(stackName, "label", "active", labels, serviceResourceID, nil)
		} else {
			b.addRelationship(b.engineID, serviceResourceID, "observes", nil)
		}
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
			ID: id, Type: "docker.swarm.node", Name: firstNonEmpty(node.Description.Hostname, node.Spec.Name, shortID(node.ID)),
			Status: node.Status.State, Labels: safeLabels(node.Spec.Labels), Attributes: attributes(attrs),
		})
		b.addRelationship(b.engineID, id, "observes", nil)
	}

	stackAssignments := swarmStackAssignments(services)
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
			// UpdateStatus describes the last deployment lifecycle (for example
			// "completed"), not whether the service is currently available.
			// Preserve it as detail instead of replacing the operational status.
			attrs["update_state"] = service.UpdateStatus.State
			attrs["update_message"] = service.UpdateStatus.Message
		}
		if service.ServiceStatus != nil {
			running := service.ServiceStatus.RunningTasks
			desired := service.ServiceStatus.DesiredTasks
			metrics["tasks.running"] = float64(running)
			metrics["tasks.desired"] = float64(desired)
			switch {
			case desired == 0:
				status = "scaled_down"
			case running == 0:
				status = "unavailable"
			case running < desired:
				status = "degraded"
			default:
				status = "active"
			}
		}
		b.addResource(extensions.Resource{
			ID: id, Type: "docker.swarm.service", Name: firstNonEmpty(service.Spec.Name, shortID(service.ID)),
			Status: status, Labels: safeLabels(service.Spec.Labels), Attributes: attributes(attrs), Metrics: metrics,
		})
		if stack, ok := stackAssignments[service.ID]; ok {
			b.addSwarmStack(stack.Name, stack.Method, status, service.Spec.Labels, id, metrics)
		} else {
			b.addRelationship(b.engineID, id, "observes", nil)
		}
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

type swarmStackAssignment struct {
	Name   string
	Method string
}

func swarmStackAssignments(services []swarmService) map[string]swarmStackAssignment {
	result := make(map[string]swarmStackAssignment)
	serviceNames := make(map[string]struct{}, len(services))
	underscoreCounts := make(map[string]int)
	for _, service := range services {
		name := strings.TrimSpace(service.Spec.Name)
		if name != "" {
			serviceNames[name] = struct{}{}
			if root, _, ok := strings.Cut(name, "_"); ok && root != "" {
				underscoreCounts[root]++
			}
		}
		if stack := strings.TrimSpace(service.Spec.Labels[swarmStackLabel]); stack != "" {
			result[service.ID] = swarmStackAssignment{Name: stack, Method: "label"}
		}
	}

	inferredRoots := make(map[string]struct{})
	for _, service := range services {
		if _, assigned := result[service.ID]; assigned {
			continue
		}
		name := strings.TrimSpace(service.Spec.Name)
		if root, _, ok := strings.Cut(name, "_"); ok && root != "" && underscoreCounts[root] >= 2 {
			result[service.ID] = swarmStackAssignment{Name: root, Method: "service_name_prefix"}
			inferredRoots[root] = struct{}{}
			continue
		}
		best := ""
		for candidate := range serviceNames {
			if candidate != name && strings.HasPrefix(name, candidate+"-") && len(candidate) > len(best) {
				best = candidate
			}
		}
		if best != "" {
			result[service.ID] = swarmStackAssignment{Name: best, Method: "service_name_root"}
			inferredRoots[best] = struct{}{}
		}
	}
	for _, service := range services {
		if _, assigned := result[service.ID]; assigned {
			continue
		}
		if _, root := inferredRoots[strings.TrimSpace(service.Spec.Name)]; root {
			result[service.ID] = swarmStackAssignment{Name: service.Spec.Name, Method: "service_name_root"}
		}
	}
	return result
}

func (b *snapshotBuilder) addSwarmStack(name, method, serviceStatus string, labels map[string]string, serviceID string, serviceMetrics map[string]float64) {
	stackID := resourceID("docker.swarm.stack", name)
	stack := b.resources[stackID]
	stack.ID, stack.Type, stack.Name = stackID, "docker.swarm.stack", name
	stack.Status = aggregateSwarmStackStatus(stack.Status, serviceStatus)
	stack.Labels = safeLabels(labels)
	stack.Attributes = attributes(map[string]any{"stack_namespace": name, "grouping_method": method})
	if stack.Metrics == nil {
		stack.Metrics = map[string]float64{}
	}
	stack.Metrics["services.total"]++
	stack.Metrics["tasks.running"] += serviceMetrics["tasks.running"]
	stack.Metrics["tasks.desired"] += serviceMetrics["tasks.desired"]
	b.addResource(stack)
	b.addRelationship(b.engineID, stackID, "contains", nil)
	b.addRelationship(stackID, serviceID, "contains", nil)
}

func aggregateSwarmStackStatus(existing, current string) string {
	rank := func(status string) int {
		switch status {
		case "unavailable":
			return 4
		case "degraded":
			return 3
		case "active":
			return 2
		case "scaled_down":
			return 1
		default:
			return 0
		}
	}
	if rank(current) >= rank(existing) {
		return current
	}
	return existing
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

func (b *snapshotBuilder) addDiagnostic(operation, scope string, err error) {
	message := "unknown collection error"
	if err != nil {
		message = err.Error()
	}
	id := resourceID("provider.diagnostic", "docker:"+operation+":"+scope)
	b.addResource(extensions.Resource{ID: id, Type: "provider.diagnostic", Name: "Docker " + operation, Status: "warning",
		Attributes: attributes(map[string]any{"provider": "docker", "operation": operation, "scope": scope, "message": message})})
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
			"com.docker.swarm.task.id", "com.docker.swarm.task.name", swarmStackLabel, monitorLabel:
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
