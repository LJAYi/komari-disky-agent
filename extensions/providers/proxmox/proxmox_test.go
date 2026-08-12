package proxmox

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

type fixtureSMARTCTLRunner struct {
	output []byte
	err    error
}

func (runner fixtureSMARTCTLRunner) Run(_ context.Context, _ string) ([]byte, error) {
	return runner.output, runner.err
}

func TestCollectTopologyAndEnrichment(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "PVEAPIToken=user@pam!disky=secret" {
			t.Fatalf("authorization = %q", got)
		}
		switch r.URL.Path {
		case "/api2/json/cluster/resources":
			fmt.Fprint(w, `{"data":[
                {"id":"node/pve-a","type":"node","node":"pve-a","status":"online","cpu":0.2,"maxcpu":64,"mem":10,"maxmem":100,"disk":20,"maxdisk":200,"uptime":99},
                {"id":"qemu/105","type":"qemu","node":"pve-a","name":"gpu-node","vmid":105,"status":"running","cpu":0.4,"maxcpu":16,"mem":30,"maxmem":50,"disk":40,"maxdisk":80,"netin":12,"netout":13,"uptime":88},
                {"id":"lxc/106","type":"lxc","node":"pve-a","name":"router","vmid":106,"status":"stopped"},
                {"id":"qemu/999","type":"qemu","node":"pve-a","name":"template","vmid":999,"status":"stopped","template":1}
            ]}`)
		case "/api2/json/nodes/pve-a/status":
			fmt.Fprint(w, `{"data":{"cpuinfo":{"model":"AMD EPYC 9354","cpus":128,"cores":64,"sockets":2},"pveversion":"pve-manager/9.0","kversion":"6.14"}}`)
		case "/api2/json/nodes/pve-a/qemu/105/agent/get-osinfo":
			fmt.Fprint(w, `{"data":{"result":{"pretty-name":"Ubuntu 24.04","version":"24.04","kernel-release":"6.8","machine":"x86_64"}}}`)
		case "/api2/json/nodes/pve-a/qemu/105/config":
			fmt.Fprint(w, `{"data":{"ostype":"l26","arch":"x86_64","scsi0":"local-zfs:vm-105-disk-0,size=80G","virtio0":"/dev/sda","net0":"virtio=52:54:00:12:34:56,bridge=vmbr0,tag=31"}}`)
		case "/api2/json/nodes/pve-a/lxc/106/config":
			fmt.Fprint(w, `{"data":{"ostype":"debian","arch":"amd64","rootfs":"local-zfs:subvol-106-disk-0,size=8G","net0":"name=eth0,bridge=vmbr0,hwaddr=52:54:00:65:43:21,tag=32"}}`)
		case "/api2/json/nodes/pve-a/qemu/105/agent/get-fsinfo":
			fmt.Fprint(w, `{"data":{"result":[{"name":"/dev/sda1","mountpoint":"/","type":"ext4","total-bytes":1000,"used-bytes":400,"disk":[{"dev":"/dev/sda1"}]},{"name":"tmpfs","mountpoint":"/run","type":"tmpfs","total-bytes":200,"used-bytes":10}]}}`)
		case "/api2/json/nodes/pve-a/qemu/105/agent/exec":
			if r.Method != http.MethodPost || r.FormValue("command") != "/bin/cat" {
				t.Fatalf("unexpected QGA exec request: method=%s command=%q", r.Method, r.Form["command"])
			}
			fmt.Fprint(w, `{"data":{"pid":7}}`)
		case "/api2/json/nodes/pve-a/qemu/105/agent/exec-status":
			if r.URL.Query().Get("pid") != "7" {
				t.Fatalf("unexpected QGA pid: %q", r.URL.Query().Get("pid"))
			}
			fmt.Fprint(w, `{"data":{"exited":1,"exitcode":0,"out-data":"MemTotal: 1000 kB\nMemAvailable: 250 kB\nSwapTotal: 100 kB\nSwapFree: 80 kB\n"}}`)
		case "/api2/json/nodes/pve-a/storage":
			fmt.Fprint(w, `{"data":[{"storage":"local-zfs","type":"zfspool","content":"images,rootdir","active":1,"enabled":1,"shared":0,"total":1000,"used":400,"avail":600}]}`)
		case "/api2/json/nodes/pve-a/network":
			fmt.Fprint(w, `{"data":[{"iface":"vmbr0","type":"bridge","method":"static","cidr":"192.0.2.10/24","gateway":"192.0.2.1","bridge_ports":"eno1 eno2","bridge_vlan_aware":1,"active":1,"autostart":1,"mtu":1500}]}`)
		case "/api2/json/nodes/pve-a/disks/list":
			fmt.Fprint(w, `{"data":[{"devpath":"/dev/sda","model":"SSD 1TB","serial":"serial-1","vendor":"ACME","wwn":"wwn-1","type":"ssd","health":"PASSED","used":"ZFS","wearout":3,"size":1000,"gpt":1}]}`)
		case "/api2/json/nodes/pve-a/disks/smart":
			if r.URL.Query().Get("disk") != "/dev/sda" {
				t.Fatalf("smart disk = %q", r.URL.Query().Get("disk"))
			}
			fmt.Fprint(w, `{"data":{"health":"PASSED","type":"ata","attributes":[{"id":"5","name":"Reallocated_Sector_Ct","value":100,"worst":100,"threshold":10,"fail":"-","raw":"0"}]}}`)
		case "/api2/json/nodes/pve-a/disks/zfs":
			fmt.Fprint(w, `{"data":[{"name":"rpool","health":"ONLINE","guid":123,"size":1000,"alloc":400,"free":600,"frag":2,"dedup":1}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider, err := New(Config{Endpoint: server.URL, TokenID: "user@pam!disky", TokenSecret: "secret", IncludeStopped: true, Timeout: time.Second, CollectGuestMemory: true,
		SMARTCTLRunner: fixtureSMARTCTLRunner{output: []byte(`{"model_family":"Western Digital Ultrastar DC HC550","model_name":"WUH721816ALE6L4"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if countResources(payload.Resources, "proxmox.node") != 1 || countResources(payload.Resources, "proxmox.qemu") != 1 ||
		countResources(payload.Resources, "proxmox.lxc") != 1 || countResources(payload.Resources, "proxmox.virtual_disk") != 3 ||
		countResources(payload.Resources, "proxmox.virtual_nic") != 2 || len(payload.Relationships) != 16 {
		t.Fatalf("resources=%d relationships=%d", len(payload.Resources), len(payload.Relationships))
	}
	resources := map[string]map[string]json.RawMessage{}
	metrics := map[string]map[string]float64{}
	statuses := map[string]string{}
	for _, resource := range payload.Resources {
		resources[resource.ID] = resource.Attributes
		metrics[resource.ID] = resource.Metrics
		statuses[resource.ID] = resource.Status
	}
	if _, ok := resources["proxmox.node:pve-a"]; !ok {
		t.Fatal("missing PVE node")
	}
	if _, ok := resources["proxmox.qemu:105"]; !ok {
		t.Fatal("missing qemu guest")
	}
	if got := string(resources["proxmox.qemu:105"]["os"]); got != `"Ubuntu 24.04"` {
		t.Fatalf("qemu os = %s", got)
	}
	if got := metrics["proxmox.qemu:105"]["disk.used_bytes"]; got != 400 {
		t.Fatalf("qemu disk used = %v", got)
	}
	if got := metrics["proxmox.qemu:105"]["disk.total_bytes"]; got != 1000 {
		t.Fatalf("qemu disk total = %v", got)
	}
	if got := metrics["proxmox.qemu:105"]["memory.used_bytes"]; got != 750*1024 {
		t.Fatalf("qemu guest memory used = %v", got)
	}
	if got := string(resources["proxmox.qemu:105"]["disk_source"]); got != `"qga_get_fsinfo"` {
		t.Fatalf("qemu disk source = %s", got)
	}
	if got := string(resources["proxmox.qemu:105"]["memory_source"]); got != `"qga_guest"` {
		t.Fatalf("qemu memory source = %s", got)
	}
	if got := string(resources["proxmox.qemu:105"]["mountpoints"]); !strings.Contains(got, `"mountpoint":"/"`) || strings.Contains(got, "tmpfs") {
		t.Fatalf("qemu mountpoints = %s", got)
	}
	if got := string(resources["proxmox.node:pve-a"]["cpu_sockets"]); got != "2" {
		t.Fatalf("cpu sockets = %s", got)
	}
	if got := string(resources["proxmox.storage:pve-a:local-zfs"]["storage_type"]); got != `"zfspool"` {
		t.Fatalf("storage type = %s", got)
	}
	if statuses["proxmox.storage:pve-a:local-zfs"] != "healthy" {
		t.Fatalf("storage status was not normalized")
	}
	if got := string(resources["proxmox.network.interface:pve-a:vmbr0"]["addresses"]); got != `["192.0.2.10/24"]` {
		t.Fatalf("network addresses = %s", got)
	}
	if got := string(resources["proxmox.network.interface:pve-a:vmbr0"]["ports"]); got != `["eno1","eno2"]` {
		t.Fatalf("network ports = %s", got)
	}
	if statuses["proxmox.network.interface:pve-a:vmbr0"] != "online" {
		t.Fatalf("network status was not normalized")
	}
	if got := string(resources["proxmox.physical_disk:pve-a:/dev/sda"]["smart_health"]); got != `"PASSED"` {
		t.Fatalf("smart health = %s", got)
	}
	if got := string(resources["proxmox.physical_disk:pve-a:/dev/sda"]["model_family"]); got != `"Western Digital Ultrastar DC HC550"` {
		t.Fatalf("model family = %s", got)
	}
	if got := string(resources["proxmox.physical_disk:pve-a:/dev/sda"]["vendor"]); got != `"ACME"` {
		t.Fatalf("clean vendor = %s", got)
	}
	if got := string(resources["proxmox.zfs_pool:pve-a:rpool"]["health"]); got != `"ONLINE"` {
		t.Fatalf("zfs health = %s", got)
	}
	foundHost := false
	for _, relationship := range payload.Relationships {
		if relationship.Source == "proxmox.node:pve-a" && relationship.Target == "proxmox.qemu:105" && relationship.Type == "hosts" {
			foundHost = true
		}
	}
	if !foundHost {
		t.Fatal("missing node-to-guest host relationship")
	}
}

func TestResourceIDComponentsMatchPluginIdentifiers(t *testing.T) {
	tests := map[string]string{
		"/dev/sda":      "/dev/sda",
		"local-zfs":     "local-zfs",
		"pool with gap": "b64-cG9vbCB3aXRoIGdhcA",
		"b64-literal":   "b64-YjY0LWxpdGVyYWw",
	}
	for input, want := range tests {
		if got := resourceIDComponent(input); got != want {
			t.Errorf("resourceIDComponent(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSMARTDetailsParseATAAndNVMeSemantics(t *testing.T) {
	ata := smartResponse{}
	ata.Data.Attributes = append(ata.Data.Attributes, struct {
		ID        scalarString `json:"id"`
		Name      string       `json:"name"`
		Value     int          `json:"value"`
		Worst     int          `json:"worst"`
		Threshold int          `json:"threshold"`
		Fail      string       `json:"fail"`
		Raw       string       `json:"raw"`
	}{Name: "Temperature_Celsius", Raw: "39 (Min/Max 18/51)"})
	ataMetrics := map[string]float64{}
	applySMARTDetails(map[string]any{}, ataMetrics, ata)
	if ataMetrics["temperature.celsius"] != 39 {
		t.Fatalf("ATA temperature = %v", ataMetrics)
	}

	nvme := smartResponse{}
	nvme.Data.Text = "Temperature:                        44 Celsius\nPercentage Used:                   8%\nAvailable Spare:                   100%\nMedia and Data Integrity Errors:   2\nPower On Hours:                    12,345\nCritical Warning:                  0x01\n"
	attrs := map[string]any{}
	metrics := map[string]float64{}
	applySMARTDetails(attrs, metrics, nvme)
	if metrics["temperature.celsius"] != 44 || metrics["life.remaining_percent"] != 92 || metrics["wear.used_percent"] != 8 || metrics["smart.media_errors"] != 2 || metrics["smart.power_on_hours"] != 12345 || metrics["smart.critical_warning"] != 1 {
		t.Fatalf("NVMe SMART metrics = %#v", metrics)
	}
	if attrs["life_remaining_percent"] != float64(92) {
		t.Fatalf("life remaining = %#v", attrs)
	}
}

func TestDiskVendorCleanup(t *testing.T) {
	for _, value := range []string{"unknown", " ATA ", "N/A", "none", "-", ""} {
		if cleaned := cleanDiskVendor(value); cleaned != "" {
			t.Fatalf("cleanDiskVendor(%q) = %q", value, cleaned)
		}
	}
	if cleaned := cleanDiskVendor("Samsung"); cleaned != "Samsung" {
		t.Fatalf("meaningful vendor removed: %q", cleaned)
	}
}

func TestStoppedGuestsCanBeExcluded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api2/json/cluster/resources" {
			fmt.Fprint(w, `{"data":[{"id":"node/pve","type":"node","node":"pve","status":"online"},{"id":"lxc/101","type":"lxc","node":"pve","vmid":101,"status":"stopped"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	provider, err := New(Config{Endpoint: server.URL, TokenID: "id", TokenSecret: "secret", IncludeStopped: false})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if countResources(payload.Resources, "proxmox.node") != 1 || countResources(payload.Resources, "proxmox.lxc") != 0 {
		t.Fatalf("unexpected core resources: %#v", payload.Resources)
	}
}

func TestGuestConfigKeepsDiskButDropsDanglingBackingRelationship(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/cluster/resources":
			fmt.Fprint(w, `{"data":[{"id":"node/pve","type":"node","node":"pve","status":"online"},{"id":"qemu/100","type":"qemu","node":"pve","vmid":100,"status":"stopped"}]}`)
		case "/api2/json/nodes/pve/qemu/100/config":
			fmt.Fprint(w, `{"data":{"virtio0":"/dev/mapper/passthrough"}}`)
		default:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	provider, _ := New(Config{Endpoint: server.URL, TokenID: "id", TokenSecret: "secret", IncludeStopped: true})
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if countResources(payload.Resources, "proxmox.virtual_disk") != 1 {
		t.Fatal("virtual disk was discarded with its missing physical target")
	}
	for _, relationship := range payload.Relationships {
		if relationship.Type == "passes_through" {
			t.Fatalf("dangling relationship was retained: %+v", relationship)
		}
	}
}

func TestRequiresTokenAndSecureRemoteEndpoint(t *testing.T) {
	if _, err := New(Config{Endpoint: "https://127.0.0.1:8006"}); err == nil {
		t.Fatal("expected missing token error")
	}
	if _, err := New(Config{Endpoint: "http://pve.example:8006", TokenID: "id", TokenSecret: "secret"}); err == nil {
		t.Fatal("expected insecure endpoint error")
	}
}

func TestOptionalInventoryFailureDoesNotDiscardNodeAndGuests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/cluster/resources":
			fmt.Fprint(w, `{"data":[{"id":"node/pve","type":"node","node":"pve","status":"online"},{"id":"qemu/105","type":"qemu","node":"pve","name":"gpu-node","vmid":105,"status":"running"}]}`)
		case "/api2/json/nodes/pve/status":
			fmt.Fprint(w, `{"data":{"cpuinfo":{"model":"AMD EPYC 9354","cpus":128,"cores":64,"sockets":2}}}`)
		default:
			http.Error(w, "fixture optional API unavailable", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	provider, err := New(Config{Endpoint: server.URL, TokenID: "id", TokenSecret: "secret", IncludeStopped: true})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if countResources(payload.Resources, "proxmox.node") != 1 || countResources(payload.Resources, "proxmox.qemu") != 1 || len(payload.Relationships) != 1 {
		t.Fatalf("optional inventory failure discarded core topology: resources=%d relationships=%d", len(payload.Resources), len(payload.Relationships))
	}
	if countResources(payload.Resources, "provider.diagnostic") == 0 {
		t.Fatal("optional inventory failures were not reported")
	}
	for _, resource := range payload.Resources {
		if resource.Type == "proxmox.qemu" {
			if _, ok := resource.Metrics["disk.used_bytes"]; ok {
				t.Fatalf("QEMU disk usage fell back to the misleading PVE zero: %#v", resource.Metrics)
			}
		}
	}
}

func countResources(resources []extensions.Resource, kind string) int {
	count := 0
	for _, resource := range resources {
		if resource.Type == kind {
			count++
		}
	}
	return count
}

func TestGuestEnrichmentCacheExpires(t *testing.T) {
	provider, err := New(Config{Endpoint: "https://127.0.0.1:8006", TokenID: "id", TokenSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	provider.storeGuestDisk("vm", guestDisk{Total: 100, Used: 40})
	provider.storeGuestMemory("vm", guestMemory{MemoryTotal: 100, MemoryAvailable: 60})
	if _, ok := provider.loadGuestDisk("vm"); !ok {
		t.Fatal("fresh disk cache was unavailable")
	}
	if _, ok := provider.loadGuestMemory("vm"); !ok {
		t.Fatal("fresh memory cache was unavailable")
	}
	provider.guestDisk["vm"] = cachedGuestDisk{disk: guestDisk{Total: 100, Used: 40}, savedAt: time.Now().Add(-guestEnrichmentGracePeriod - time.Second)}
	provider.guestMemory["vm"] = cachedGuestMemory{memory: guestMemory{MemoryTotal: 100, MemoryAvailable: 60}, savedAt: time.Now().Add(-guestEnrichmentGracePeriod - time.Second)}
	if _, ok := provider.loadGuestDisk("vm"); ok {
		t.Fatal("expired disk cache remained available")
	}
	if _, ok := provider.loadGuestMemory("vm"); ok {
		t.Fatal("expired memory cache remained available")
	}
}

func TestWindowsGuestMemoryUsesFixedReadOnlyCommand(t *testing.T) {
	command := guestMemoryCommand("Windows 10 Pro")
	if len(command) != 5 || command[0] != "powershell.exe" || command[1] != "-NoProfile" ||
		!strings.Contains(command[4], "Win32_OperatingSystem") {
		t.Fatalf("unexpected Windows QGA command: %#v", command)
	}
	memory, err := parseGuestMemory("MemTotal: 1000 kB\r\nMemAvailable: 250 kB\r\nSwapTotal: 0 kB\r\nSwapFree: 0 kB\r\n")
	if err != nil || memory.MemoryTotal != 1000*1024 || memory.MemoryAvailable != 250*1024 {
		t.Fatalf("Windows memory parse = %#v, %v", memory, err)
	}
}
