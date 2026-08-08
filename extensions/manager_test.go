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

type flakyPoster struct {
	recordingPoster
	failures int
}

func (p *flakyPoster) Post(ctx context.Context, snapshot Snapshot) error {
	p.recordingPoster.Post(ctx, snapshot)
	if p.failures > 0 {
		p.failures--
		return errors.New("fixture post failed")
	}
	return nil
}

type failingProvider struct{ descriptor Descriptor }

func (p failingProvider) Descriptor() Descriptor { return p.descriptor }
func (p failingProvider) Collect(context.Context) (Payload, error) {
	return Payload{}, errors.New("fixture collection failed")
}

type panickingProvider struct{ descriptor Descriptor }

func (p panickingProvider) Descriptor() Descriptor { return p.descriptor }
func (p panickingProvider) Collect(context.Context) (Payload, error) {
	panic("fixture panic")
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

func TestManagerIsolatesProviderFailureAndPanic(t *testing.T) {
	registry := NewRegistry()
	providers := []Provider{
		fixtureProvider{descriptor: Descriptor{Name: "fixture", Instance: "before", TTLSeconds: 60}},
		failingProvider{descriptor: Descriptor{Name: "fixture", Instance: "failed", TTLSeconds: 60}},
		panickingProvider{descriptor: Descriptor{Name: "fixture", Instance: "panic", TTLSeconds: 60}},
		fixtureProvider{descriptor: Descriptor{Name: "fixture", Instance: "after", TTLSeconds: 60}},
	}
	for _, provider := range providers {
		if err := registry.Register(provider); err != nil {
			t.Fatal(err)
		}
	}
	poster := &recordingPoster{}
	manager, err := NewManager(registry, poster, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	manager.collect(context.Background())
	if len(poster.snapshots) != 2 {
		t.Fatalf("successful provider snapshots = %d, want 2", len(poster.snapshots))
	}
	instances := map[string]bool{}
	for _, snapshot := range poster.snapshots {
		instances[snapshot.Instance] = true
	}
	if !instances["before"] || !instances["after"] {
		t.Fatalf("successful providers were not both collected: %v", instances)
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

func TestManagerRetriesIdenticalPendingSnapshotBeforeAdvancing(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(fixtureProvider{
		descriptor: Descriptor{Name: "fixture", Instance: "local", TTLSeconds: 60},
	}); err != nil {
		t.Fatal(err)
	}
	poster := &flakyPoster{failures: 1}
	manager, err := NewManager(registry, poster, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	manager.collect(context.Background())
	manager.collect(context.Background())
	manager.collect(context.Background())
	if len(poster.snapshots) != 3 {
		t.Fatalf("snapshots = %d", len(poster.snapshots))
	}
	first, retry, next := poster.snapshots[0], poster.snapshots[1], poster.snapshots[2]
	if first.Sequence != 1 || retry.Sequence != 1 || first.SnapshotID != retry.SnapshotID {
		t.Fatalf("failed snapshot was not retried identically: first=%+v retry=%+v", first, retry)
	}
	if next.Sequence != 2 || next.SnapshotID == retry.SnapshotID {
		t.Fatalf("sequence did not advance after acceptance: retry=%+v next=%+v", retry, next)
	}
}
