package proxmox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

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
		case "/api2/json/nodes/pve-a/storage":
			fmt.Fprint(w, `{"data":[{"storage":"local-zfs","type":"zfspool","content":"images,rootdir","active":1,"enabled":1,"shared":0,"total":1000,"used":400,"avail":600}]}`)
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

	provider, err := New(Config{Endpoint: server.URL, TokenID: "user@pam!disky", TokenSecret: "secret", IncludeStopped: true, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Resources) != 6 || len(payload.Relationships) != 5 {
		t.Fatalf("resources=%d relationships=%d", len(payload.Resources), len(payload.Relationships))
	}
	resources := map[string]map[string]json.RawMessage{}
	statuses := map[string]string{}
	for _, resource := range payload.Resources {
		resources[resource.ID] = resource.Attributes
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
	if got := string(resources["proxmox.node:pve-a"]["cpu_sockets"]); got != "2" {
		t.Fatalf("cpu sockets = %s", got)
	}
	if got := string(resources["proxmox.storage:pve-a:local-zfs"]["storage_type"]); got != `"zfspool"` {
		t.Fatalf("storage type = %s", got)
	}
	if statuses["proxmox.storage:pve-a:local-zfs"] != "healthy" {
		t.Fatalf("storage status was not normalized")
	}
	if got := string(resources["proxmox.physical_disk:pve-a:/dev/sda"]["smart_health"]); got != `"PASSED"` {
		t.Fatalf("smart health = %s", got)
	}
	if got := string(resources["proxmox.zfs_pool:pve-a:rpool"]["health"]); got != `"ONLINE"` {
		t.Fatalf("zfs health = %s", got)
	}
	if payload.Relationships[0].Source != "proxmox.node:pve-a" {
		t.Fatalf("relationship = %+v", payload.Relationships[0])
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
	if len(payload.Resources) != 1 {
		t.Fatalf("resources = %d", len(payload.Resources))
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
	if len(payload.Resources) != 2 || len(payload.Relationships) != 1 {
		t.Fatalf("optional inventory failure discarded core topology: resources=%d relationships=%d", len(payload.Resources), len(payload.Relationships))
	}
}
