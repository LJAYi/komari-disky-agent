package extensions

import (
	"context"
	"testing"
)

type fixtureProvider struct {
	descriptor Descriptor
	payload    Payload
}

func (p fixtureProvider) Descriptor() Descriptor                   { return p.descriptor }
func (p fixtureProvider) Collect(context.Context) (Payload, error) { return p.payload, nil }

func TestRegistryRejectsDuplicateIdentity(t *testing.T) {
	registry := NewRegistry()
	provider := fixtureProvider{descriptor: Descriptor{Name: "fixture", Instance: "local", TTLSeconds: 90}}
	if err := registry.Register(provider); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(provider); err == nil {
		t.Fatal("expected duplicate provider error")
	}
}

func TestManifestIsDeterministic(t *testing.T) {
	registry := NewRegistry()
	provider := fixtureProvider{descriptor: Descriptor{
		Name: "fixture", Instance: "local", Capabilities: []string{"fixture.z", "fixture.a"}, TTLSeconds: 90,
	}}
	if err := registry.Register(provider); err != nil {
		t.Fatal(err)
	}
	manifest := Manifest(registry)
	if len(manifest.Providers) != 1 {
		t.Fatalf("providers = %d", len(manifest.Providers))
	}
	got := manifest.Providers[0].Capabilities
	if got[0] != "fixture.a" || got[1] != "fixture.z" {
		t.Fatalf("capabilities not sorted: %v", got)
	}
}
