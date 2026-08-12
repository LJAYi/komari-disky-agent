package nvidia

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

type fixtureRunner struct {
	output []byte
	err    error
}

func (r fixtureRunner) Run(context.Context, string, ...string) ([]byte, error) {
	return r.output, r.err
}

func TestCollectDynamicallyDiscoversFourRTX5090(t *testing.T) {
	rows := ""
	for i := 0; i < 4; i++ {
		rows += fmt.Sprintf("%d, GPU-5090-%d, NVIDIA GeForce RTX 5090, 580.88, %d, %d, 32607, %d, 300.5, 575.0\n", i, i, 10+i, 1024*(i+1), 50+i)
	}
	provider, err := New(Config{Instance: "tju-ev25", Runner: fixtureRunner{output: []byte(rows)},
		ParentProvider: "proxmox", ParentInstance: "tju-ev2", ParentResourceID: "proxmox.qemu:105"})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Resources) != 4 {
		t.Fatalf("GPU resources = %d, want 4", len(payload.Resources))
	}
	for i, resource := range payload.Resources {
		if resource.Name != "NVIDIA GeForce RTX 5090" || resource.Type != "nvidia.gpu" || resource.Status != "running" {
			t.Fatalf("GPU %d = %+v", i, resource)
		}
		if resource.Metrics["memory.total_bytes"] != 32607*mib {
			t.Fatalf("GPU %d memory.total_bytes = %v", i, resource.Metrics["memory.total_bytes"])
		}
		if string(resource.Attributes["parent_resource_id"]) != `"proxmox.qemu:105"` {
			t.Fatalf("GPU %d parent = %s", i, resource.Attributes["parent_resource_id"])
		}
	}
}

func TestCollectPreservesCommaInQuotedModel(t *testing.T) {
	provider, _ := New(Config{Runner: fixtureRunner{output: []byte(`0, GPU-a, "NVIDIA Test, Datacenter", 1, 2, 3, 4, 5, [N/A], [N/A]`)}})
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, hasPower := payload.Resources[0].Metrics["power.draw_watts"]
	_, hasLimit := payload.Resources[0].Metrics["power.limit_watts"]
	if payload.Resources[0].Name != "NVIDIA Test, Datacenter" || hasPower || hasLimit {
		t.Fatalf("resource = %+v", payload.Resources[0])
	}
}

func TestCollectDoesNotClearOnMalformedOrFailedQuery(t *testing.T) {
	for name, runner := range map[string]fixtureRunner{
		"failed":    {err: errors.New("unreachable")},
		"malformed": {output: []byte("0,too,few")},
	} {
		t.Run(name, func(t *testing.T) {
			provider, _ := New(Config{Runner: runner})
			if _, err := provider.Collect(context.Background()); err == nil {
				t.Fatal("expected collection error")
			}
		})
	}
}

func TestRejectsIncompleteParentReference(t *testing.T) {
	if _, err := New(Config{ParentResourceID: "proxmox.qemu:105"}); err == nil {
		t.Fatal("expected incomplete parent reference error")
	}
}
