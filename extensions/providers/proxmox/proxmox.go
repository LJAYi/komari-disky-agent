// Package proxmox discovers Proxmox VE nodes, QEMU guests, and LXC guests.
// Host metrics remain owned by the standard Komari Agent; this provider emits
// topology and the resource state exposed by the local PVE API.
package proxmox

import (
	"context"
	"crypto/tls"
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
		Capabilities: []string{"proxmox.node", "proxmox.qemu", "proxmox.lxc", "proxmox.topology"}}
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

func (p *Provider) Collect(ctx context.Context) (extensions.Payload, error) {
	var response resourcesResponse
	if err := p.getJSON(ctx, "/api2/json/cluster/resources", &response); err != nil {
		return extensions.Payload{}, fmt.Errorf("cluster resources: %w", err)
	}
	resources := make([]extensions.Resource, 0, len(response.Data))
	relationships := make([]extensions.Relationship, 0, len(response.Data))
	for _, item := range response.Data {
		if item.Template != 0 || (item.Type != "node" && item.Type != "qemu" && item.Type != "lxc") {
			continue
		}
		if !p.config.IncludeStopped && item.Type != "node" && item.Status != "running" {
			continue
		}
		current := p.resource(ctx, item)
		resources = append(resources, current)
		if item.Type == "qemu" || item.Type == "lxc" {
			relationships = append(relationships, extensions.Relationship{Source: nodeID(item.Node), Target: current.ID, Type: "hosts"})
		}
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].ID < resources[j].ID })
	sort.Slice(relationships, func(i, j int) bool {
		return relationships[i].Source+"\x00"+relationships[i].Target < relationships[j].Source+"\x00"+relationships[j].Target
	})
	return extensions.Payload{Resources: resources, Relationships: relationships}, nil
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
	u.Path = strings.TrimRight(p.base.Path, "/") + path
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
func normalizeStatus(status string) string {
	if status == "online" {
		return "running"
	}
	return strings.ToLower(status)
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
