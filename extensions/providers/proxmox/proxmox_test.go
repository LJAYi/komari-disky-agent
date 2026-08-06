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
	if len(payload.Resources) != 3 || len(payload.Relationships) != 2 {
		t.Fatalf("resources=%d relationships=%d", len(payload.Resources), len(payload.Relationships))
	}
	resources := map[string]map[string]json.RawMessage{}
	for _, resource := range payload.Resources {
		resources[resource.ID] = resource.Attributes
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
	if payload.Relationships[0].Source != "proxmox.node:pve-a" {
		t.Fatalf("relationship = %+v", payload.Relationships[0])
	}
}

func TestStoppedGuestsCanBeExcluded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"node/pve","type":"node","node":"pve","status":"online"},{"id":"lxc/101","type":"lxc","node":"pve","vmid":101,"status":"stopped"}]}`)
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
