package wsl

import (
	"context"
	"regexp"
	"strings"
	"testing"
)

type fixtureRunner struct {
	output string
	err    error
}

func (r fixtureRunner) Run(context.Context) ([]byte, error) { return []byte(r.output), r.err }

func TestCollectUsesStableGUIDAndDoesNotRequireRunning(t *testing.T) {
	provider, err := New(Config{Runner: fixtureRunner{output: `[
        {"guid":"{B1DCEDA0-1111-2222-3333-444444444444}","name":"Ubuntu","version":2,"default_uid":1000,"running":true},
        {"guid":"A2DCEda0-1111-2222-3333-444444444444","name":"Debian","version":2,"default_uid":1000,"running":false}
    ]`}})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Resources) != 2 {
		t.Fatalf("resources = %d", len(payload.Resources))
	}
	if payload.Resources[0].ID != "windows.wsl:a2dceda0-1111-2222-3333-444444444444" || payload.Resources[0].Status != "stopped" {
		t.Fatalf("first = %+v", payload.Resources[0])
	}
	if payload.Resources[1].ID != "windows.wsl:b1dceda0-1111-2222-3333-444444444444" || payload.Resources[1].Status != "running" {
		t.Fatalf("second = %+v", payload.Resources[1])
	}
}

func TestRejectsInvalidOutput(t *testing.T) {
	provider, err := New(Config{Runner: fixtureRunner{output: `not json`}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Collect(context.Background()); err == nil {
		t.Fatal("expected decode error")
	}
}

func TestRejectsIncompleteParentReference(t *testing.T) {
	if _, err := New(Config{ParentResourceID: "proxmox.qemu:42"}); err == nil {
		t.Fatal("expected incomplete parent reference error")
	}
}

func TestCollectAppliesAliasAndParentReference(t *testing.T) {
	provider, err := New(Config{
		Runner:         fixtureRunner{output: `[{"guid":"ABC","name":"Ubuntu","version":2,"running":true}]`},
		Names:          map[string]string{"Ubuntu": "linux-workspace"},
		ParentProvider: "proxmox", ParentInstance: "site-a", ParentResourceID: "proxmox.qemu:42",
	})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resource := payload.Resources[0]
	if resource.Name != "linux-workspace" {
		t.Fatalf("name = %q", resource.Name)
	}
	if string(resource.Attributes["distribution_name"]) != `"Ubuntu"` {
		t.Fatalf("distribution_name = %s", resource.Attributes["distribution_name"])
	}
	if string(resource.Attributes["parent_resource_id"]) != `"proxmox.qemu:42"` {
		t.Fatalf("parent_resource_id = %s", resource.Attributes["parent_resource_id"])
	}
}

func TestCollectPreservesRunningDistributionMetrics(t *testing.T) {
	provider, err := New(Config{CollectMetrics: true, Runner: fixtureRunner{output: `[{
		"guid":"ABC","name":"Ubuntu","version":2,"running":true,
		"metrics":{"cpu.percent":12.5,"memory.used_bytes":2048,"memory.total_bytes":4096,"disk.used_bytes":8192,"disk.total_bytes":16384,"network.rx_bytes":10,"network.tx_bytes":20,"uptime.seconds":30}
	}]`}})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resource := payload.Resources[0]
	if resource.Metrics["cpu.percent"] != 12.5 || resource.Metrics["memory.used_bytes"] != 2048 || resource.Metrics["disk.total_bytes"] != 16384 {
		t.Fatalf("metrics = %#v", resource.Metrics)
	}
	if !contains(provider.Descriptor().Capabilities, "windows.wsl.metrics") {
		t.Fatalf("capabilities = %v", provider.Descriptor().Capabilities)
	}
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func TestDiscoveryScriptNeverStartsOrEntersDistribution(t *testing.T) {
	// The sole wsl.exe call is an inventory query restricted to distributions
	// that are already running. Internal /proc collection would require -d or
	// --distribution and could wake a stopped distribution.
	wslCalls := regexp.MustCompile(`(?m)^\s*& wsl\.exe[^\r\n]*`).FindAllString(DiscoveryPowerShellScript, -1)
	if len(wslCalls) != 1 {
		t.Fatalf("wsl.exe calls = %v", wslCalls)
	}
	call := strings.ToLower(wslCalls[0])
	if !strings.Contains(call, "--list --running --quiet") {
		t.Fatalf("unsafe WSL inventory call: %s", call)
	}
	for _, forbidden := range []string{" -d ", "--distribution", "--exec", "--shell-type"} {
		if strings.Contains(call, forbidden) {
			t.Fatalf("discovery may start a distribution via %q: %s", forbidden, call)
		}
	}
}

func TestMetricsScriptOnlyProbesRunningDistributions(t *testing.T) {
	lower := strings.ToLower(MetricsPowerShellScript)
	if !strings.Contains(lower, "--list --running --quiet") || !strings.Contains(lower, "if ($isrunning)") {
		t.Fatal("metrics script does not gate probes by running inventory")
	}
	if !strings.Contains(lower, "wsl.exe -d $distributionname --exec sh -lc") {
		t.Fatal("metrics script does not probe the selected running distribution")
	}
	if !strings.Contains(lower, "tobase64string") || !strings.Contains(lower, "$probecommand") {
		t.Fatal("metrics script passes the multiline probe directly through Windows native argument quoting")
	}
}
