// Package proxmox discovers Proxmox VE nodes, QEMU guests, and LXC guests.
// Host metrics remain owned by the standard Komari Agent; this provider emits
// topology and the resource state exposed by the local PVE API.
package proxmox

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/komari-monitor/komari-agent/extensions"
)

const maxResponseBytes = 16 << 20

type Config struct {
	Instance           string
	Endpoint           string
	TokenID            string
	TokenSecret        string
	IncludeStopped     bool
	TTLSeconds         uint32
	Timeout            time.Duration
	InsecureSkipVerify bool
}

type Provider struct {
	config Config
	base   *url.URL
	http   *http.Client
}

func New(config Config) (*Provider, error) {
	if config.Instance == "" {
		config.Instance = "local"
	}
	if config.Endpoint == "" {
		config.Endpoint = "https://127.0.0.1:8006"
	}
	if config.TTLSeconds == 0 {
		config.TTLSeconds = 90
	}
	if config.Timeout <= 0 {
		config.Timeout = 10 * time.Second
	}
	base, err := url.Parse(strings.TrimRight(config.Endpoint, "/"))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("invalid Proxmox endpoint %q", config.Endpoint)
	}
	if base.Scheme != "https" && !(base.Scheme == "http" && isLoopbackHost(base.Hostname())) {
		return nil, fmt.Errorf("Proxmox endpoint must use HTTPS (HTTP is allowed only for loopback)")
	}
	if config.TokenID == "" || config.TokenSecret == "" {
		return nil, fmt.Errorf("Proxmox API token id and secret are required")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: config.InsecureSkipVerify} //nolint:gosec // explicit option for local PVE certificates
	return &Provider{config: config, base: base, http: &http.Client{Timeout: config.Timeout, Transport: transport}}, nil
}

func (p *Provider) Descriptor() extensions.Descriptor {
	return extensions.Descriptor{Name: "proxmox", Instance: p.config.Instance, TTLSeconds: p.config.TTLSeconds,
		Capabilities: []string{"proxmox.node", "proxmox.qemu", "proxmox.lxc", "proxmox.topology",
			"proxmox.storage", "proxmox.physical_disk", "proxmox.zfs_pool"}}
}

type resource struct {
	ID       string  `json:"id"`
	Type     string  `json:"type"`
	Node     string  `json:"node"`
	Name     string  `json:"name"`
	VMID     int     `json:"vmid"`
	Status   string  `json:"status"`
	CPU      float64 `json:"cpu"`
	MaxCPU   float64 `json:"maxcpu"`
	Mem      int64   `json:"mem"`
	MaxMem   int64   `json:"maxmem"`
	Disk     int64   `json:"disk"`
	MaxDisk  int64   `json:"maxdisk"`
	NetIn    int64   `json:"netin"`
	NetOut   int64   `json:"netout"`
	Uptime   int64   `json:"uptime"`
	Template int     `json:"template"`
}

type resourcesResponse struct {
	Data []resource `json:"data"`
}

type nodeStatusResponse struct {
	Data struct {
		CPUInfo struct {
			Model, HVM           string
			CPUs, Cores, Sockets int
		} `json:"cpuinfo"`
		PVEVersion string `json:"pveversion"`
		Kernel     string `json:"kversion"`
	} `json:"data"`
}

type guestOSResponse struct {
	Data struct {
		Result struct {
			Name          string `json:"name"`
			PrettyName    string `json:"pretty-name"`
			Version       string `json:"version"`
			KernelRelease string `json:"kernel-release"`
			Machine       string `json:"machine"`
		} `json:"result"`
	} `json:"data"`
}

type storageResponse struct {
	Data []struct {
		Storage string `json:"storage"`
		Type    string `json:"type"`
		Status  string `json:"status"`
		Content string `json:"content"`
		Active  int    `json:"active"`
		Enabled int    `json:"enabled"`
		Shared  int    `json:"shared"`
		Total   int64  `json:"total"`
		Used    int64  `json:"used"`
		Avail   int64  `json:"avail"`
	} `json:"data"`
}

type diskListResponse struct {
	Data []physicalDisk `json:"data"`
}

type physicalDisk struct {
	DevPath string       `json:"devpath"`
	Model   string       `json:"model"`
	Serial  string       `json:"serial"`
	Vendor  string       `json:"vendor"`
	WWN     string       `json:"wwn"`
	Type    string       `json:"type"`
	Health  string       `json:"health"`
	Used    string       `json:"used"`
	Wearout scalarString `json:"wearout"`
	Size    int64        `json:"size"`
	GPT     int          `json:"gpt"`
}

type smartResponse struct {
	Data struct {
		Health     string       `json:"health"`
		Type       string       `json:"type"`
		Wearout    scalarString `json:"wearout"`
		Attributes []struct {
			ID        scalarString `json:"id"`
			Name      string       `json:"name"`
			Value     int          `json:"value"`
			Worst     int          `json:"worst"`
			Threshold int          `json:"threshold"`
			Fail      string       `json:"fail"`
			Raw       string       `json:"raw"`
		} `json:"attributes"`
	} `json:"data"`
}

type scalarString string

func (value *scalarString) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*value = ""
		return nil
	}
	if len(data) > 0 && data[0] == '"' {
		var decoded string
		if err := json.Unmarshal(data, &decoded); err != nil {
			return err
		}
		*value = scalarString(decoded)
		return nil
	}
	*value = scalarString(strings.TrimSpace(string(data)))
	return nil
}

type zfsResponse struct {
	Data []struct {
		Name   string  `json:"name"`
		Health string  `json:"health"`
		GUID   uint64  `json:"guid"`
		Size   int64   `json:"size"`
		Alloc  int64   `json:"alloc"`
		Free   int64   `json:"free"`
		Frag   float64 `json:"frag"`
		Dedup  float64 `json:"dedup"`
	} `json:"data"`
}

func (p *Provider) Collect(ctx context.Context) (extensions.Payload, error) {
	var response resourcesResponse
	if err := p.getJSON(ctx, "/api2/json/cluster/resources", &response); err != nil {
		return extensions.Payload{}, fmt.Errorf("cluster resources: %w", err)
	}
	resources := make([]extensions.Resource, 0, len(response.Data))
	relationships := make([]extensions.Relationship, 0, len(response.Data))
	nodes := make(map[string]struct{})
	for _, item := range response.Data {
		if item.Template != 0 || (item.Type != "node" && item.Type != "qemu" && item.Type != "lxc") {
			continue
		}
		if !p.config.IncludeStopped && item.Type != "node" && item.Status != "running" {
			continue
		}
		current := p.resource(ctx, item)
		resources = append(resources, current)
		if item.Type == "node" {
			nodes[firstNonEmpty(item.Node, item.Name, strings.TrimPrefix(item.ID, "node/"))] = struct{}{}
		}
		if item.Type == "qemu" || item.Type == "lxc" {
			relationships = append(relationships, extensions.Relationship{Source: nodeID(item.Node), Target: current.ID, Type: "hosts"})
		}
	}
	for node := range nodes {
		discovered, links := p.collectNodeInventory(ctx, node)
		resources = append(resources, discovered...)
		relationships = append(relationships, links...)
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].ID < resources[j].ID })
	sort.Slice(relationships, func(i, j int) bool {
		return relationships[i].Source+"\x00"+relationships[i].Target < relationships[j].Source+"\x00"+relationships[j].Target
	})
	return extensions.Payload{Resources: resources, Relationships: relationships}, nil
}

func (p *Provider) collectNodeInventory(ctx context.Context, node string) ([]extensions.Resource, []extensions.Relationship) {
	resources := make([]extensions.Resource, 0)
	relationships := make([]extensions.Relationship, 0)
	parent := nodeID(node)
	var storage storageResponse
	if p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/storage", &storage) == nil {
		for _, item := range storage.Data {
			id := proxmoxResourceID("proxmox.storage", node, item.Storage)
			status := normalizeStorageStatus(item.Status, item.Active, item.Enabled)
			resources = append(resources, extensions.Resource{ID: id, Type: "proxmox.storage", Name: item.Storage, Status: status,
				Attributes: rawMap(map[string]any{"node": node, "storage": item.Storage, "storage_type": item.Type, "content": splitCSV(item.Content),
					"active": item.Active != 0, "enabled": item.Enabled != 0, "shared": item.Shared != 0}),
				Metrics: map[string]float64{"capacity.total_bytes": float64(item.Total), "capacity.used_bytes": float64(item.Used),
					"capacity.available_bytes": float64(item.Avail), "capacity.used_percent": percent(item.Used, item.Total)}})
			relationships = append(relationships, extensions.Relationship{Source: parent, Target: id, Type: "offers"})
		}
	}
	var disks diskListResponse
	if p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/disks/list", &disks) == nil {
		for _, disk := range disks.Data {
			id := proxmoxResourceID("proxmox.physical_disk", node, firstNonEmpty(disk.DevPath, disk.Serial, disk.WWN, disk.Model))
			attrs := map[string]any{"node": node, "device": disk.DevPath, "model": disk.Model, "serial": disk.Serial,
				"vendor": disk.Vendor, "wwn": disk.WWN, "media_type": disk.Type, "health": disk.Health,
				"used_by": disk.Used, "wearout": string(disk.Wearout), "gpt": disk.GPT != 0}
			status := normalizeHealth(disk.Health)
			var smart smartResponse
			if disk.DevPath != "" && p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/disks/smart?disk="+url.QueryEscape(disk.DevPath), &smart) == nil {
				attrs["smart_health"] = smart.Data.Health
				attrs["smart_type"] = smart.Data.Type
				attrs["smart_attributes"] = smart.Data.Attributes
				if smart.Data.Wearout != "" {
					attrs["wearout"] = string(smart.Data.Wearout)
				}
				status = normalizeHealth(firstNonEmpty(smart.Data.Health, disk.Health))
			}
			resources = append(resources, extensions.Resource{ID: id, Type: "proxmox.physical_disk",
				Name: firstNonEmpty(strings.TrimSpace(disk.Vendor+" "+disk.Model), disk.DevPath, disk.Serial), Status: status,
				Attributes: rawMap(attrs), Metrics: map[string]float64{"size.bytes": float64(disk.Size)}})
			relationships = append(relationships, extensions.Relationship{Source: parent, Target: id, Type: "contains"})
		}
	}
	var pools zfsResponse
	if p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/disks/zfs", &pools) == nil {
		for _, pool := range pools.Data {
			id := proxmoxResourceID("proxmox.zfs_pool", node, pool.Name)
			resources = append(resources, extensions.Resource{ID: id, Type: "proxmox.zfs_pool", Name: pool.Name,
				Status: normalizeHealth(pool.Health), Attributes: rawMap(map[string]any{"node": node, "guid": pool.GUID, "health": pool.Health}),
				Metrics: map[string]float64{"capacity.total_bytes": float64(pool.Size), "capacity.used_bytes": float64(pool.Alloc),
					"capacity.available_bytes": float64(pool.Free), "capacity.used_percent": percent(pool.Alloc, pool.Size),
					"fragmentation.percent": pool.Frag, "dedup.ratio": pool.Dedup}})
			relationships = append(relationships, extensions.Relationship{Source: parent, Target: id, Type: "contains"})
		}
	}
	return resources, relationships
}

func (p *Provider) resource(ctx context.Context, item resource) extensions.Resource {
	kind := item.Type
	id := nodeID(firstNonEmpty(item.Node, item.Name, strings.TrimPrefix(item.ID, "node/")))
	name := firstNonEmpty(item.Name, item.Node, item.ID)
	if kind == "qemu" || kind == "lxc" {
		id = "proxmox." + kind + ":" + strconv.Itoa(item.VMID)
		name = firstNonEmpty(item.Name, kind+"-"+strconv.Itoa(item.VMID))
	}
	attributes := rawMap(map[string]any{"node": item.Node, "vmid": item.VMID, "resource_type": kind,
		"max_cpu": item.MaxCPU, "max_memory_bytes": item.MaxMem, "max_disk_bytes": item.MaxDisk, "uptime_seconds": item.Uptime})
	if kind == "node" {
		var status nodeStatusResponse
		node := firstNonEmpty(item.Node, item.Name, strings.TrimPrefix(item.ID, "node/"))
		if p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/status", &status) == nil {
			attributes = mergeRaw(attributes, rawMap(map[string]any{"cpu_model": status.Data.CPUInfo.Model,
				"cpu_threads": status.Data.CPUInfo.CPUs, "cpu_cores": status.Data.CPUInfo.Cores,
				"cpu_sockets": status.Data.CPUInfo.Sockets, "architecture": "x86_64",
				"os": "Proxmox VE", "kernel": status.Data.Kernel, "version": status.Data.PVEVersion}))
		}
	}
	if kind == "qemu" && item.Status == "running" {
		var osInfo guestOSResponse
		path := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/agent/get-osinfo", url.PathEscape(item.Node), item.VMID)
		if p.getJSON(ctx, path, &osInfo) == nil {
			attributes = mergeRaw(attributes, rawMap(map[string]any{"os": firstNonEmpty(osInfo.Data.Result.PrettyName, osInfo.Data.Result.Name),
				"os_version": osInfo.Data.Result.Version, "architecture": osInfo.Data.Result.Machine,
				"kernel": osInfo.Data.Result.KernelRelease}))
		}
	}
	return extensions.Resource{ID: id, Type: "proxmox." + kind, Name: name, Status: normalizeStatus(item.Status), Attributes: attributes,
		Metrics: map[string]float64{"cpu.ratio": item.CPU, "memory.used_bytes": float64(item.Mem), "disk.used_bytes": float64(item.Disk),
			"network.rx_bytes": float64(item.NetIn), "network.tx_bytes": float64(item.NetOut)}}
}

func (p *Provider) getJSON(ctx context.Context, path string, target any) error {
	u := *p.base
	relative, err := url.Parse(path)
	if err != nil {
		return fmt.Errorf("invalid Proxmox API path: %w", err)
	}
	u.Path = strings.TrimRight(p.base.Path, "/") + relative.Path
	u.RawQuery = relative.RawQuery
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "PVEAPIToken="+p.config.TokenID+"="+p.config.TokenSecret)
	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("response exceeds %d bytes", maxResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, target); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func nodeID(node string) string { return "proxmox.node:" + node }
func proxmoxResourceID(resourceType string, components ...string) string {
	parts := []string{resourceType}
	for _, component := range components {
		parts = append(parts, resourceIDComponent(component))
	}
	return strings.Join(parts, ":")
}

func resourceIDComponent(component string) string {
	component = strings.TrimSpace(component)
	if component != "" && !strings.HasPrefix(component, "b64-") {
		valid := true
		for _, r := range component {
			if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') ||
				(r >= '0' && r <= '9') || strings.ContainsRune("._/@-", r)) {
				valid = false
				break
			}
		}
		if valid {
			return component
		}
	}
	return "b64-" + base64.RawURLEncoding.EncodeToString([]byte(component))
}
func normalizeStatus(status string) string {
	if status == "online" {
		return "running"
	}
	return strings.ToLower(status)
}
func normalizeStorageStatus(status string, active, enabled int) string {
	if enabled == 0 {
		return "disabled"
	}
	if active == 0 {
		return "offline"
	}
	if strings.TrimSpace(status) == "" {
		return "healthy"
	}
	return normalizeHealth(status)
}
func normalizeHealth(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "ok", "online", "passed", "healthy", "available", "active":
		return "healthy"
	case "degraded", "warning", "warn":
		return "degraded"
	case "failed", "faulted", "critical", "offline", "unavail":
		return "critical"
	case "":
		return "unknown"
	default:
		return strings.ToLower(strings.TrimSpace(status))
	}
}
func splitCSV(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			result = append(result, part)
		}
	}
	return result
}
func percent(used, total int64) float64 {
	if used <= 0 || total <= 0 {
		return 0
	}
	return float64(used) / float64(total) * 100
}
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
func rawMap(values map[string]any) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		if encoded, err := json.Marshal(value); err == nil {
			result[key] = encoded
		}
	}
	return result
}
func mergeRaw(left, right map[string]json.RawMessage) map[string]json.RawMessage {
	for key, value := range right {
		left[key] = value
	}
	return left
}
