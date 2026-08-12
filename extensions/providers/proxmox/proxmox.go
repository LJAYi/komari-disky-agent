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
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/komari-monitor/komari-agent/extensions"
)

const (
	maxResponseBytes           = 16 << 20
	guestEnrichmentGracePeriod = time.Minute
)

type Config struct {
	Instance           string
	Endpoint           string
	TokenID            string
	TokenSecret        string
	IncludeStopped     bool
	TTLSeconds         uint32
	Timeout            time.Duration
	InsecureSkipVerify bool
	CollectGuestMemory bool
	SMARTCTLRunner     SMARTCTLRunner
}

type SMARTCTLRunner interface {
	Run(context.Context, string) ([]byte, error)
}

type commandSMARTCTLRunner struct{}

func (commandSMARTCTLRunner) Run(ctx context.Context, device string) ([]byte, error) {
	return exec.CommandContext(ctx, "smartctl", "-j", "-a", device).Output()
}

type Provider struct {
	config      Config
	base        *url.URL
	http        *http.Client
	cacheMu     sync.RWMutex
	guestMemory map[string]cachedGuestMemory
	guestDisk   map[string]cachedGuestDisk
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
	if config.SMARTCTLRunner == nil {
		config.SMARTCTLRunner = commandSMARTCTLRunner{}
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
	return &Provider{config: config, base: base, http: &http.Client{Timeout: config.Timeout, Transport: transport},
		guestMemory: make(map[string]cachedGuestMemory), guestDisk: make(map[string]cachedGuestDisk)}, nil
}

func (p *Provider) Descriptor() extensions.Descriptor {
	return extensions.Descriptor{Name: "proxmox", Instance: p.config.Instance, TTLSeconds: p.config.TTLSeconds,
		Capabilities: []string{"proxmox.node", "proxmox.qemu", "proxmox.lxc", "proxmox.topology",
			"proxmox.storage", "proxmox.physical_disk", "proxmox.zfs_pool", "proxmox.network.interface",
			"proxmox.virtual_disk", "proxmox.virtual_nic", "provider.diagnostic"}}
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

type guestFilesystemResponse struct {
	Data struct {
		Result []guestFilesystem `json:"result"`
	} `json:"data"`
}

type guestFilesystem struct {
	Name       string `json:"name"`
	Mountpoint string `json:"mountpoint"`
	Type       string `json:"type"`
	TotalBytes int64  `json:"total-bytes"`
	UsedBytes  int64  `json:"used-bytes"`
	Disks      []struct {
		Device string `json:"dev"`
		Serial string `json:"serial"`
	} `json:"disk"`
}

type guestDisk struct {
	Total  int64
	Used   int64
	Mounts []map[string]any
}

type cachedGuestDisk struct {
	disk    guestDisk
	savedAt time.Time
}

type guestExecResponse struct {
	Data struct {
		PID int `json:"pid"`
	} `json:"data"`
}

type guestExecStatusResponse struct {
	Data struct {
		Exited    int    `json:"exited"`
		ExitCode  int    `json:"exitcode"`
		OutData   string `json:"out-data"`
		Truncated int    `json:"out-truncated"`
	} `json:"data"`
}

type guestMemory struct {
	MemoryTotal     int64
	MemoryAvailable int64
	SwapTotal       int64
	SwapFree        int64
}

type cachedGuestMemory struct {
	memory  guestMemory
	savedAt time.Time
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

type networkResponse struct {
	Data []struct {
		Iface           string   `json:"iface"`
		Type            string   `json:"type"`
		Method          string   `json:"method"`
		Method6         string   `json:"method6"`
		Address         string   `json:"address"`
		Address6        string   `json:"address6"`
		Netmask         string   `json:"netmask"`
		Netmask6        string   `json:"netmask6"`
		Gateway         string   `json:"gateway"`
		Gateway6        string   `json:"gateway6"`
		CIDR            string   `json:"cidr"`
		CIDR6           string   `json:"cidr6"`
		BridgePorts     string   `json:"bridge_ports"`
		Slaves          string   `json:"slaves"`
		BondMode        string   `json:"bond_mode"`
		Comments        string   `json:"comments"`
		Families        []string `json:"families"`
		Active          int      `json:"active"`
		Autostart       int      `json:"autostart"`
		BridgeVlanAware int      `json:"bridge_vlan_aware"`
		MTU             int      `json:"mtu"`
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
		Text string `json:"text"`
	} `json:"data"`
}

type smartctlIdentity struct {
	ModelFamily string `json:"model_family"`
	ModelName   string `json:"model_name"`
}

var (
	nvmeTemperaturePattern     = regexp.MustCompile(`(?im)^Temperature:\s*([0-9][0-9,]*)\s+Celsius`)
	nvmePercentageUsedPattern  = regexp.MustCompile(`(?im)^Percentage Used:\s*([0-9][0-9,]*)%`)
	nvmeSparePattern           = regexp.MustCompile(`(?im)^Available Spare:\s*([0-9][0-9,]*)%`)
	nvmeMediaErrorsPattern     = regexp.MustCompile(`(?im)^Media and Data Integrity Errors:\s*([0-9][0-9,]*)`)
	nvmePowerHoursPattern      = regexp.MustCompile(`(?im)^Power On Hours:\s*([0-9][0-9,]*)`)
	nvmeCriticalWarningPattern = regexp.MustCompile(`(?im)^Critical Warning:\s*(0x[0-9a-f]+|[0-9]+)`)
	firstNumberPattern         = regexp.MustCompile(`-?[0-9]+(?:\.[0-9]+)?`)
)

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

type guestConfigResponse struct {
	Data map[string]any `json:"data"`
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
		if item.Type == "qemu" || item.Type == "lxc" {
			children, links, diagnostic, fallback := p.collectGuestConfig(ctx, item)
			resources = append(resources, children...)
			relationships = append(relationships, links...)
			if diagnostic != nil {
				resources = append(resources, *diagnostic)
			}
			if len(fallback) != 0 {
				for key := range fallback {
					if _, exists := current.Attributes[key]; exists {
						delete(fallback, key)
					}
				}
				current.Attributes = mergeRaw(current.Attributes, rawMap(fallback))
			}
		}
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
	knownResources := make(map[string]struct{}, len(resources))
	for _, current := range resources {
		knownResources[current.ID] = struct{}{}
	}
	validRelationships := relationships[:0]
	for _, relationship := range relationships {
		_, sourceExists := knownResources[relationship.Source]
		_, targetExists := knownResources[relationship.Target]
		if sourceExists && targetExists {
			validRelationships = append(validRelationships, relationship)
		}
	}
	relationships = validRelationships
	sort.Slice(resources, func(i, j int) bool { return resources[i].ID < resources[j].ID })
	sort.Slice(relationships, func(i, j int) bool {
		return relationships[i].Source+"\x00"+relationships[i].Target < relationships[j].Source+"\x00"+relationships[j].Target
	})
	return extensions.Payload{Resources: resources, Relationships: relationships}, nil
}

var (
	qemuDiskKey = regexp.MustCompile(`^(ide|sata|scsi|virtio)[0-9]+$`)
	qemuNICKey  = regexp.MustCompile(`^net[0-9]+$`)
	lxcDiskKey  = regexp.MustCompile(`^(rootfs|mp[0-9]+)$`)
	lxcNICKey   = regexp.MustCompile(`^net[0-9]+$`)
)

func (p *Provider) collectGuestConfig(ctx context.Context, guest resource) ([]extensions.Resource, []extensions.Relationship, *extensions.Resource, map[string]any) {
	path := fmt.Sprintf("/api2/json/nodes/%s/%s/%d/config", url.PathEscape(guest.Node), guest.Type, guest.VMID)
	var response guestConfigResponse
	if err := p.getJSON(ctx, path, &response); err != nil {
		diagnostic := proxmoxDiagnostic(guest.Node, fmt.Sprintf("%s-config:%d", guest.Type, guest.VMID), err)
		return nil, nil, &diagnostic, nil
	}
	parent := "proxmox." + guest.Type + ":" + strconv.Itoa(guest.VMID)
	resources := make([]extensions.Resource, 0)
	relationships := make([]extensions.Relationship, 0)
	fallback := map[string]any{}
	for _, key := range []string{"ostype", "arch", "bios", "machine"} {
		if value := configString(response.Data[key]); value != "" {
			fallback[key] = value
		}
	}
	if osType := configString(response.Data["ostype"]); osType != "" {
		fallback["os"] = normalizeGuestOSType(osType)
	}
	keys := make([]string, 0, len(response.Data))
	for key := range response.Data {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := configString(response.Data[key])
		if value == "" {
			continue
		}
		if (guest.Type == "qemu" && qemuDiskKey.MatchString(key)) || (guest.Type == "lxc" && lxcDiskKey.MatchString(key)) {
			current, links := guestDiskResource(guest, parent, key, value)
			resources = append(resources, current)
			relationships = append(relationships, links...)
		}
		if (guest.Type == "qemu" && qemuNICKey.MatchString(key)) || (guest.Type == "lxc" && lxcNICKey.MatchString(key)) {
			current, links := guestNICResource(guest, parent, key, value)
			resources = append(resources, current)
			relationships = append(relationships, links...)
		}
	}
	return resources, relationships, nil, fallback
}

func guestDiskResource(guest resource, parent, bus, value string) (extensions.Resource, []extensions.Relationship) {
	parts := parseConfigParts(value)
	backing := parts[""]
	storage := ""
	device := ""
	if strings.HasPrefix(backing, "/dev/") {
		device = backing
	} else if separator := strings.Index(backing, ":"); separator > 0 {
		storage = backing[:separator]
	}
	id := proxmoxResourceID("proxmox.virtual_disk", guest.Node, guest.Type, strconv.Itoa(guest.VMID), bus)
	attrs := map[string]any{"node": guest.Node, "vmid": guest.VMID, "guest_type": guest.Type, "bus": bus,
		"backing": backing, "storage": storage, "device": device, "mountpoint": parts["mp"], "size": parts["size"]}
	links := []extensions.Relationship{{Source: parent, Target: id, Type: "attaches"}}
	if storage != "" {
		links = append(links, extensions.Relationship{Source: id, Target: proxmoxResourceID("proxmox.storage", guest.Node, storage), Type: "backed_by"})
	}
	if device != "" {
		links = append(links, extensions.Relationship{Source: id, Target: proxmoxResourceID("proxmox.physical_disk", guest.Node, device), Type: "passes_through"})
	}
	return extensions.Resource{ID: id, Type: "proxmox.virtual_disk", Name: bus, Status: "attached", Attributes: rawMap(attrs)}, links
}

func guestNICResource(guest resource, parent, slot, value string) (extensions.Resource, []extensions.Relationship) {
	parts := parseConfigParts(value)
	model, mac := "", ""
	for key, candidate := range parts {
		if key != "" && key != "bridge" && key != "tag" && key != "firewall" && key != "name" && key != "hwaddr" && !strings.Contains(key, "queues") {
			model, mac = key, candidate
			break
		}
	}
	if guest.Type == "lxc" {
		model = "veth"
		mac = parts["hwaddr"]
	}
	id := proxmoxResourceID("proxmox.virtual_nic", guest.Node, guest.Type, strconv.Itoa(guest.VMID), slot)
	attrs := map[string]any{"node": guest.Node, "vmid": guest.VMID, "guest_type": guest.Type, "slot": slot,
		"name": parts["name"], "model": model, "mac": mac, "bridge": parts["bridge"], "vlan_tag": parts["tag"]}
	links := []extensions.Relationship{{Source: parent, Target: id, Type: "attaches"}}
	if bridge := parts["bridge"]; bridge != "" {
		links = append(links, extensions.Relationship{Source: id, Target: proxmoxResourceID("proxmox.network.interface", guest.Node, bridge), Type: "connected_to"})
	}
	return extensions.Resource{ID: id, Type: "proxmox.virtual_nic", Name: slot, Status: "attached", Attributes: rawMap(attrs)}, links
}

func parseConfigParts(value string) map[string]string {
	result := map[string]string{}
	for index, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if key, candidate, ok := strings.Cut(part, "="); ok {
			result[strings.TrimSpace(key)] = strings.TrimSpace(candidate)
		} else if index == 0 {
			result[""] = part
		}
	}
	return result
}

func configString(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func normalizeGuestOSType(value string) string {
	switch strings.ToLower(value) {
	case "win10", "win11", "win8", "win7", "w2k22", "w2k19", "w2k16", "wvista", "wxp", "w2k":
		return "Windows"
	case "l26", "linux":
		return "Linux"
	case "solaris":
		return "Solaris"
	case "other":
		return "Other"
	default:
		return value
	}
}

func (p *Provider) collectNodeInventory(ctx context.Context, node string) ([]extensions.Resource, []extensions.Relationship) {
	resources := make([]extensions.Resource, 0)
	relationships := make([]extensions.Relationship, 0)
	parent := nodeID(node)
	var storage storageResponse
	if err := p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/storage", &storage); err == nil {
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
	} else {
		resources = append(resources, proxmoxDiagnostic(node, "storage", err))
	}
	var network networkResponse
	if err := p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/network", &network); err == nil {
		for _, item := range network.Data {
			if item.Iface == "" {
				continue
			}
			id := proxmoxResourceID("proxmox.network.interface", node, item.Iface)
			addresses := compactStrings(firstNonEmpty(item.CIDR, joinAddressMask(item.Address, item.Netmask)),
				firstNonEmpty(item.CIDR6, joinAddressMask(item.Address6, item.Netmask6)))
			ports := splitSpaceList(firstNonEmpty(item.BridgePorts, item.Slaves))
			status := "offline"
			if item.Active != 0 {
				status = "online"
			}
			resources = append(resources, extensions.Resource{ID: id, Type: "proxmox.network.interface", Name: item.Iface, Status: status,
				Attributes: rawMap(map[string]any{"node": node, "interface_type": item.Type, "method": item.Method,
					"method6": item.Method6, "addresses": addresses, "gateway": item.Gateway, "gateway6": item.Gateway6,
					"ports": ports, "bond_mode": item.BondMode, "families": item.Families, "comments": item.Comments,
					"active": item.Active != 0, "autostart": item.Autostart != 0,
					"vlan_aware": item.BridgeVlanAware != 0, "mtu": item.MTU})})
			relationships = append(relationships, extensions.Relationship{Source: parent, Target: id, Type: "contains"})
		}
	} else {
		resources = append(resources, proxmoxDiagnostic(node, "network", err))
	}
	var disks diskListResponse
	if err := p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/disks/list", &disks); err == nil {
		for _, disk := range disks.Data {
			id := proxmoxResourceID("proxmox.physical_disk", node, firstNonEmpty(disk.DevPath, disk.Serial, disk.WWN, disk.Model))
			vendor := cleanDiskVendor(disk.Vendor)
			modelFamily, modelName := "", strings.TrimSpace(disk.Model)
			if identity, ok := p.localSMARTCTLIdentity(ctx, disk.DevPath); ok {
				modelFamily = identity.ModelFamily
				if identity.ModelName != "" {
					modelName = identity.ModelName
				}
			}
			attrs := map[string]any{"node": node, "device": disk.DevPath, "model": modelName, "model_family": modelFamily, "serial": disk.Serial,
				"vendor": vendor, "raw_vendor": disk.Vendor, "wwn": disk.WWN, "media_type": disk.Type, "health": disk.Health,
				"used_by": disk.Used, "gpt": disk.GPT != 0}
			metrics := map[string]float64{"size.bytes": float64(disk.Size)}
			if remaining, ok := percentageValue(string(disk.Wearout)); ok {
				attrs["life_remaining_percent"] = remaining
				metrics["life.remaining_percent"] = remaining
				metrics["wear.used_percent"] = 100 - remaining
			}
			status := normalizeHealth(disk.Health)
			if disk.DevPath != "" {
				var smart smartResponse
				if err := p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/disks/smart?disk="+url.QueryEscape(disk.DevPath), &smart); err == nil {
					attrs["smart_health"] = smart.Data.Health
					attrs["smart_type"] = smart.Data.Type
					attrs["smart_attributes"] = smart.Data.Attributes
					applySMARTDetails(attrs, metrics, smart)
					status = normalizeHealth(firstNonEmpty(smart.Data.Health, disk.Health))
					if metrics["smart.critical_warning"] > 0 {
						status = "critical"
					} else if metrics["smart.media_errors"] > 0 && status == "healthy" {
						status = "warning"
					}
				} else {
					resources = append(resources, proxmoxDiagnostic(node, "smart:"+disk.DevPath, err))
				}
			}
			resources = append(resources, extensions.Resource{ID: id, Type: "proxmox.physical_disk",
				Name: firstNonEmpty(modelFamily, strings.TrimSpace(strings.Join(compactStrings(vendor, modelName), " ")), disk.DevPath, disk.Serial), Status: status,
				Attributes: rawMap(attrs), Metrics: metrics})
			relationships = append(relationships, extensions.Relationship{Source: parent, Target: id, Type: "contains"})
		}
	} else {
		resources = append(resources, proxmoxDiagnostic(node, "physical-disks", err))
	}
	var pools zfsResponse
	if err := p.getJSON(ctx, "/api2/json/nodes/"+url.PathEscape(node)+"/disks/zfs", &pools); err == nil {
		for _, pool := range pools.Data {
			id := proxmoxResourceID("proxmox.zfs_pool", node, pool.Name)
			resources = append(resources, extensions.Resource{ID: id, Type: "proxmox.zfs_pool", Name: pool.Name,
				Status: normalizeHealth(pool.Health), Attributes: rawMap(map[string]any{"node": node, "guid": pool.GUID, "health": pool.Health}),
				Metrics: map[string]float64{"capacity.total_bytes": float64(pool.Size), "capacity.used_bytes": float64(pool.Alloc),
					"capacity.available_bytes": float64(pool.Free), "capacity.used_percent": percent(pool.Alloc, pool.Size),
					"fragmentation.percent": pool.Frag, "dedup.ratio": pool.Dedup}})
			relationships = append(relationships, extensions.Relationship{Source: parent, Target: id, Type: "contains"})
		}
	} else {
		resources = append(resources, proxmoxDiagnostic(node, "zfs", err))
	}
	return resources, relationships
}

func (p *Provider) localSMARTCTLIdentity(ctx context.Context, device string) (smartctlIdentity, bool) {
	if !isLoopbackHost(p.base.Hostname()) || !strings.HasPrefix(device, "/dev/") || strings.ContainsRune(device, '\x00') {
		return smartctlIdentity{}, false
	}
	commandContext, cancel := context.WithTimeout(ctx, p.config.Timeout)
	defer cancel()
	output, _ := p.config.SMARTCTLRunner.Run(commandContext, device)
	var identity smartctlIdentity
	if len(output) == 0 || json.Unmarshal(output, &identity) != nil {
		return smartctlIdentity{}, false
	}
	identity.ModelFamily = strings.TrimSpace(identity.ModelFamily)
	identity.ModelName = strings.TrimSpace(identity.ModelName)
	return identity, identity.ModelFamily != "" || identity.ModelName != ""
}

func cleanDiskVendor(value string) string {
	value = strings.TrimSpace(value)
	switch strings.ToLower(value) {
	case "", "unknown", "ata", "n/a", "none", "-":
		return ""
	default:
		return value
	}
}

func proxmoxDiagnostic(node, operation string, err error) extensions.Resource {
	message := "unknown collection error"
	if err != nil {
		message = err.Error()
	}
	return extensions.Resource{ID: proxmoxResourceID("provider.diagnostic", node, operation), Type: "provider.diagnostic",
		Name: "Proxmox " + operation, Status: "warning", Attributes: rawMap(map[string]any{
			"provider": "proxmox", "scope": node, "operation": operation, "message": message,
		})}
}

func joinAddressMask(address, mask string) string {
	address = strings.TrimSpace(address)
	mask = strings.TrimSpace(mask)
	if address == "" {
		return ""
	}
	if mask == "" || strings.Contains(address, "/") {
		return address
	}
	return address + "/" + mask
}

func splitSpaceList(value string) []string {
	return strings.Fields(strings.ReplaceAll(value, ",", " "))
}

func compactStrings(values ...string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			result = append(result, value)
		}
	}
	return result
}

func applySMARTDetails(attrs map[string]any, metrics map[string]float64, smart smartResponse) {
	if remaining, ok := percentageValue(string(smart.Data.Wearout)); ok {
		attrs["life_remaining_percent"] = remaining
		metrics["life.remaining_percent"] = remaining
		metrics["wear.used_percent"] = 100 - remaining
	}
	for _, attribute := range smart.Data.Attributes {
		name := strings.ToLower(attribute.Name)
		if strings.Contains(name, "temperature") || strings.Contains(name, "airflow_temperature") {
			if temperature, ok := firstNumber(attribute.Raw); ok && temperature > 0 && temperature < 200 {
				metrics["temperature.celsius"] = temperature
			}
		}
	}
	if value, ok := textNumber(smart.Data.Text, nvmeTemperaturePattern, 10); ok && value > 0 && value < 200 {
		metrics["temperature.celsius"] = value
	}
	if used, ok := textNumber(smart.Data.Text, nvmePercentageUsedPattern, 10); ok && used >= 0 && used <= 100 {
		metrics["wear.used_percent"] = used
		metrics["life.remaining_percent"] = 100 - used
		attrs["life_remaining_percent"] = 100 - used
	}
	if spare, ok := textNumber(smart.Data.Text, nvmeSparePattern, 10); ok {
		metrics["smart.available_spare_percent"] = spare
	}
	if errors, ok := textNumber(smart.Data.Text, nvmeMediaErrorsPattern, 10); ok {
		metrics["smart.media_errors"] = errors
	}
	if hours, ok := textNumber(smart.Data.Text, nvmePowerHoursPattern, 10); ok {
		metrics["smart.power_on_hours"] = hours
	}
	if warning, ok := textNumber(smart.Data.Text, nvmeCriticalWarningPattern, 0); ok {
		metrics["smart.critical_warning"] = warning
	}
}

func percentageValue(value string) (float64, bool) {
	number, ok := firstNumber(value)
	return number, ok && number >= 0 && number <= 100
}

func firstNumber(value string) (float64, bool) {
	match := firstNumberPattern.FindString(strings.ReplaceAll(value, ",", ""))
	if match == "" {
		return 0, false
	}
	number, err := strconv.ParseFloat(match, 64)
	return number, err == nil
}

func textNumber(text string, pattern *regexp.Regexp, base int) (float64, bool) {
	match := pattern.FindStringSubmatch(text)
	if len(match) != 2 {
		return 0, false
	}
	value := strings.ReplaceAll(match[1], ",", "")
	if base == 0 {
		number, err := strconv.ParseUint(value, 0, 64)
		return float64(number), err == nil
	}
	number, err := strconv.ParseFloat(value, 64)
	return number, err == nil
}

func (p *Provider) resource(ctx context.Context, item resource) extensions.Resource {
	kind := item.Type
	id := nodeID(firstNonEmpty(item.Node, item.Name, strings.TrimPrefix(item.ID, "node/")))
	name := firstNonEmpty(item.Name, item.Node, item.ID)
	if kind == "qemu" || kind == "lxc" {
		id = "proxmox." + kind + ":" + strconv.Itoa(item.VMID)
		name = firstNonEmpty(item.Name, kind+"-"+strconv.Itoa(item.VMID))
	}
	attributeValues := map[string]any{"node": item.Node, "vmid": item.VMID, "resource_type": kind,
		"max_cpu": item.MaxCPU, "max_memory_bytes": item.MaxMem, "max_disk_bytes": item.MaxDisk, "uptime_seconds": item.Uptime}
	metrics := map[string]float64{"cpu.ratio": item.CPU, "memory.used_bytes": float64(item.Mem),
		"network.rx_bytes": float64(item.NetIn), "network.tx_bytes": float64(item.NetOut)}
	if kind != "qemu" {
		metrics["disk.used_bytes"] = float64(item.Disk)
	}
	attributes := rawMap(attributeValues)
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
			attributeValues["os"] = firstNonEmpty(osInfo.Data.Result.PrettyName, osInfo.Data.Result.Name)
			attributes = mergeRaw(attributes, rawMap(map[string]any{"os": attributeValues["os"],
				"os_version": osInfo.Data.Result.Version, "architecture": osInfo.Data.Result.Machine,
				"kernel": osInfo.Data.Result.KernelRelease}))
		}
		key := "proxmox.qemu:" + strconv.Itoa(item.VMID)
		var filesystems guestFilesystemResponse
		fsPath := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/agent/get-fsinfo", url.PathEscape(item.Node), item.VMID)
		if p.getJSON(ctx, fsPath, &filesystems) == nil {
			if disk, err := summarizeGuestFilesystems(filesystems.Data.Result); err == nil {
				p.storeGuestDisk(key, disk)
				applyGuestDisk(metrics, attributeValues, disk, false)
			} else if disk, ok := p.loadGuestDisk(key); ok {
				applyGuestDisk(metrics, attributeValues, disk, true)
			}
		} else if disk, ok := p.loadGuestDisk(key); ok {
			applyGuestDisk(metrics, attributeValues, disk, true)
		}
		if _, ok := attributeValues["disk_source"]; !ok {
			attributeValues["disk_source"] = "unavailable"
		}

		if p.config.CollectGuestMemory {
			osName, _ := attributeValues["os"].(string)
			if memory, err := p.collectGuestMemory(ctx, item.Node, item.VMID, osName); err == nil {
				p.storeGuestMemory(key, memory)
				applyGuestMemory(metrics, attributeValues, memory, false)
			} else if memory, ok := p.loadGuestMemory(key); ok {
				applyGuestMemory(metrics, attributeValues, memory, true)
			} else {
				delete(metrics, "memory.used_bytes")
				delete(attributeValues, "max_memory_bytes")
				attributeValues["memory_source"] = "qga_unavailable"
			}
		} else {
			attributeValues["memory_source"] = "pve_process"
		}
		attributes = mergeRaw(attributes, rawMap(attributeValues))
	}
	return extensions.Resource{ID: id, Type: "proxmox." + kind, Name: name, Status: normalizeStatus(item.Status), Attributes: attributes,
		Metrics: metrics}
}

func summarizeGuestFilesystems(filesystems []guestFilesystem) (guestDisk, error) {
	seen := make(map[string]struct{})
	var disk guestDisk
	for _, filesystem := range filesystems {
		if filesystem.TotalBytes <= 0 || filesystem.UsedBytes < 0 || filesystem.UsedBytes > filesystem.TotalBytes {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(filesystem.Type)) {
		case "squashfs", "iso9660", "udf", "tmpfs", "devtmpfs":
			continue
		}
		key := firstNonEmpty(strings.TrimSpace(filesystem.Name), strings.TrimSpace(filesystem.Mountpoint))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		device := ""
		if len(filesystem.Disks) > 0 {
			device = firstNonEmpty(filesystem.Disks[0].Device, filesystem.Disks[0].Serial)
		}
		disk.Total += filesystem.TotalBytes
		disk.Used += filesystem.UsedBytes
		disk.Mounts = append(disk.Mounts, map[string]any{
			"name": filesystem.Name, "mountpoint": firstNonEmpty(filesystem.Mountpoint, filesystem.Name),
			"filesystem": filesystem.Type, "device": device, "total_bytes": filesystem.TotalBytes, "used_bytes": filesystem.UsedBytes,
		})
	}
	if disk.Total <= 0 || disk.Used < 0 || disk.Used > disk.Total {
		return guestDisk{}, fmt.Errorf("QGA filesystem response contains no usable filesystems")
	}
	return disk, nil
}

func applyGuestDisk(metrics map[string]float64, attributes map[string]any, disk guestDisk, cached bool) {
	metrics["disk.used_bytes"] = float64(disk.Used)
	metrics["disk.total_bytes"] = float64(disk.Total)
	attributes["max_disk_bytes"] = disk.Total
	attributes["mountpoints"] = disk.Mounts
	attributes["disk_source"] = "qga_get_fsinfo"
	if cached {
		attributes["disk_source"] = "qga_get_fsinfo_cached"
	}
}

func (p *Provider) collectGuestMemory(ctx context.Context, node string, vmid int, osName string) (guestMemory, error) {
	path := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/agent/exec", url.PathEscape(node), vmid)
	form := url.Values{"command": guestMemoryCommand(osName)}
	var started guestExecResponse
	if err := p.postFormJSON(ctx, path, form, &started); err != nil {
		return guestMemory{}, fmt.Errorf("start QGA memory command: %w", err)
	}
	if started.Data.PID <= 0 {
		return guestMemory{}, fmt.Errorf("start QGA memory command: missing pid")
	}
	statusPath := fmt.Sprintf("/api2/json/nodes/%s/qemu/%d/agent/exec-status?pid=%d", url.PathEscape(node), vmid, started.Data.PID)
	for attempt := 0; attempt < 10; attempt++ {
		var status guestExecStatusResponse
		if err := p.getJSON(ctx, statusPath, &status); err != nil {
			return guestMemory{}, fmt.Errorf("read QGA memory command: %w", err)
		}
		if status.Data.Exited != 0 {
			if status.Data.ExitCode != 0 {
				return guestMemory{}, fmt.Errorf("QGA memory command exited with status %d", status.Data.ExitCode)
			}
			if status.Data.Truncated != 0 {
				return guestMemory{}, fmt.Errorf("QGA memory output was truncated")
			}
			return parseGuestMemory(status.Data.OutData)
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return guestMemory{}, ctx.Err()
		case <-timer.C:
		}
	}
	return guestMemory{}, fmt.Errorf("QGA memory command timed out")
}

func guestMemoryCommand(osName string) []string {
	if strings.Contains(strings.ToLower(osName), "windows") {
		command := `$os=Get-CimInstance Win32_OperatingSystem; Write-Output ("MemTotal: {0} kB` + "`n" + `MemAvailable: {1} kB` + "`n" + `SwapTotal: 0 kB` + "`n" + `SwapFree: 0 kB" -f $os.TotalVisibleMemorySize,$os.FreePhysicalMemory)`
		return []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command}
	}
	return []string{"/bin/cat", "/proc/meminfo"}
}

func parseGuestMemory(contents string) (guestMemory, error) {
	values := make(map[string]int64)
	present := make(map[string]bool)
	for _, line := range strings.Split(strings.ReplaceAll(contents, "\r\n", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		switch key {
		case "MemTotal", "MemAvailable", "SwapTotal", "SwapFree":
			value, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil || value < 0 {
				return guestMemory{}, fmt.Errorf("invalid %s value", key)
			}
			values[key] = value * 1024
			present[key] = true
		}
	}
	if !present["MemTotal"] || !present["MemAvailable"] || values["MemTotal"] <= 0 {
		return guestMemory{}, fmt.Errorf("QGA memory output is missing required fields")
	}
	if values["MemAvailable"] > values["MemTotal"] {
		return guestMemory{}, fmt.Errorf("QGA memory available exceeds total")
	}
	if present["SwapTotal"] != present["SwapFree"] || values["SwapFree"] > values["SwapTotal"] {
		return guestMemory{}, fmt.Errorf("QGA swap output is inconsistent")
	}
	return guestMemory{MemoryTotal: values["MemTotal"], MemoryAvailable: values["MemAvailable"],
		SwapTotal: values["SwapTotal"], SwapFree: values["SwapFree"]}, nil
}

func applyGuestMemory(metrics map[string]float64, attributes map[string]any, memory guestMemory, cached bool) {
	metrics["memory.used_bytes"] = float64(memory.MemoryTotal - memory.MemoryAvailable)
	metrics["memory.total_bytes"] = float64(memory.MemoryTotal)
	if memory.SwapTotal > 0 {
		metrics["swap.used_bytes"] = float64(memory.SwapTotal - memory.SwapFree)
		metrics["swap.total_bytes"] = float64(memory.SwapTotal)
	}
	attributes["max_memory_bytes"] = memory.MemoryTotal
	attributes["memory_source"] = "qga_guest"
	if cached {
		attributes["memory_source"] = "qga_guest_cached"
	}
}

func (p *Provider) storeGuestDisk(key string, disk guestDisk) {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	p.guestDisk[key] = cachedGuestDisk{disk: disk, savedAt: time.Now()}
}

func (p *Provider) loadGuestDisk(key string) (guestDisk, bool) {
	p.cacheMu.RLock()
	defer p.cacheMu.RUnlock()
	cached, ok := p.guestDisk[key]
	return cached.disk, ok && time.Since(cached.savedAt) <= guestEnrichmentGracePeriod
}

func (p *Provider) storeGuestMemory(key string, memory guestMemory) {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	p.guestMemory[key] = cachedGuestMemory{memory: memory, savedAt: time.Now()}
}

func (p *Provider) loadGuestMemory(key string) (guestMemory, bool) {
	p.cacheMu.RLock()
	defer p.cacheMu.RUnlock()
	cached, ok := p.guestMemory[key]
	return cached.memory, ok && time.Since(cached.savedAt) <= guestEnrichmentGracePeriod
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
	return p.doJSON(req, target)
}

func (p *Provider) postFormJSON(ctx context.Context, path string, form url.Values, target any) error {
	u := *p.base
	relative, err := url.Parse(path)
	if err != nil {
		return fmt.Errorf("invalid Proxmox API path: %w", err)
	}
	u.Path = strings.TrimRight(p.base.Path, "/") + relative.Path
	u.RawQuery = relative.RawQuery
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return p.doJSON(req, target)
}

func (p *Provider) doJSON(req *http.Request, target any) error {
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
