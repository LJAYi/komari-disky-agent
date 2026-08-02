package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

type recordingPoster struct {
	mu        sync.Mutex
	snapshots []Snapshot
}

type failingProvider struct{ descriptor Descriptor }

func (p failingProvider) Descriptor() Descriptor { return p.descriptor }
func (p failingProvider) Collect(context.Context) (Payload, error) {
	return Payload{}, errors.New("fixture collection failed")
}

func (p *recordingPoster) Post(_ context.Context, snapshot Snapshot) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.snapshots = append(p.snapshots, snapshot)
	return nil
}

func TestManagerDoesNotPostCollectionFailure(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(failingProvider{descriptor: Descriptor{Name: "fixture", Instance: "failed", TTLSeconds: 60}}); err != nil {
		t.Fatal(err)
	}
	poster := &recordingPoster{}
	manager, err := NewManager(registry, poster, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	manager.collect(context.Background())
	if len(poster.snapshots) != 0 {
		t.Fatalf("collection failure posted %d snapshots", len(poster.snapshots))
	}
}

func TestManagerBuildsProviderSnapshot(t *testing.T) {
	registry := NewRegistry()
	image := json.RawMessage(`"example:latest"`)
	if err := registry.Register(fixtureProvider{
		descriptor: Descriptor{Name: "fixture", Instance: "local", Capabilities: []string{"fixture.resources"}, TTLSeconds: 90},
		payload: Payload{Resources: []Resource{{
			ID: "resource:1", Type: "fixture", Status: "running",
			Labels:     map[string]string{"site": "fixture"},
			Attributes: map[string]json.RawMessage{"image": image},
			Metrics:    map[string]float64{"cpu.usage": 12.5},
		}}},
	}); err != nil {
		t.Fatal(err)
	}
	poster := &recordingPoster{}
	manager, err := NewManager(registry, poster, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	manager.collect(context.Background())
	if len(poster.snapshots) != 1 {
		t.Fatalf("snapshots = %d", len(poster.snapshots))
	}
	snapshot := poster.snapshots[0]
	if snapshot.Provider != "fixture" || snapshot.Instance != "local" || snapshot.Sequence != 1 || snapshot.SnapshotID == "" || snapshot.GenerationID == "" || snapshot.TTLSeconds != 90 || snapshot.Mode != SnapshotModeFull {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
}

func TestManagerSequenceIsPerScopeAndEmptySnapshotClears(t *testing.T) {
	registry := NewRegistry()
	for _, instance := range []string{"a", "b"} {
		if err := registry.Register(fixtureProvider{descriptor: Descriptor{Name: "fixture", Instance: instance, TTLSeconds: 60}}); err != nil {
			t.Fatal(err)
		}
	}
	poster := &recordingPoster{}
	manager, err := NewManager(registry, poster, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	manager.collect(context.Background())
	manager.collect(context.Background())
	if len(poster.snapshots) != 4 {
		t.Fatalf("snapshots = %d", len(poster.snapshots))
	}
	for i, snapshot := range poster.snapshots {
		want := uint64(i/2 + 1)
		if snapshot.Sequence != want {
			t.Fatalf("snapshot %d sequence=%d, want %d", i, snapshot.Sequence, want)
		}
		if snapshot.Resources == nil || snapshot.Relationships == nil || len(snapshot.Resources) != 0 || snapshot.Mode != SnapshotModeFull {
			t.Fatalf("empty full snapshot must be posted as a clear: %+v", snapshot)
		}
	}
}
