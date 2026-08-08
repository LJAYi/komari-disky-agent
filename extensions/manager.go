package extensions

import (
	"context"
	"fmt"
	"log"
	"time"
)

// SnapshotPoster is implemented by Client and makes Manager easy to test.
type SnapshotPoster interface {
	Post(context.Context, Snapshot) error
}

type Manager struct {
	registry     *Registry
	client       SnapshotPoster
	interval     time.Duration
	sequences    map[string]uint64
	pending      map[string]Snapshot
	generationID string
	logger       *log.Logger
}

func NewManager(registry *Registry, client SnapshotPoster, interval time.Duration, logger *log.Logger) (*Manager, error) {
	if registry == nil {
		return nil, fmt.Errorf("registry is required")
	}
	if client == nil {
		return nil, fmt.Errorf("snapshot client is required")
	}
	if interval <= 0 {
		return nil, fmt.Errorf("snapshot interval must be positive")
	}
	if logger == nil {
		logger = log.Default()
	}
	generationID, err := NewSnapshotID()
	if err != nil {
		return nil, fmt.Errorf("generate extension generation id: %w", err)
	}
	return &Manager{
		registry: registry, client: client, interval: interval,
		sequences: make(map[string]uint64), pending: make(map[string]Snapshot),
		generationID: generationID, logger: logger,
	}, nil
}

func (m *Manager) Run(ctx context.Context) {
	m.collect(ctx)
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.collect(ctx)
		}
	}
}

func (m *Manager) collect(ctx context.Context) {
	for _, provider := range m.registry.Providers() {
		descriptor := normalizeDescriptor(provider.Descriptor())
		key := providerKey(descriptor)
		if snapshot, ok := m.pending[key]; ok {
			if err := m.client.Post(ctx, snapshot); err != nil {
				m.logger.Printf("[extensions] snapshot %s/%s failed: %v", descriptor.Name, descriptor.Instance, err)
				continue
			}
			m.sequences[key] = snapshot.Sequence
			delete(m.pending, key)
			continue
		}
		payload, err := collectProvider(ctx, provider)
		if err != nil {
			m.logger.Printf("[extensions] provider %s/%s failed: %v", descriptor.Name, descriptor.Instance, err)
			continue
		}
		if payload.Resources == nil {
			payload.Resources = []Resource{}
		}
		if payload.Relationships == nil {
			payload.Relationships = []Relationship{}
		}
		snapshotID, err := NewSnapshotID()
		if err != nil {
			m.logger.Printf("[extensions] failed to generate snapshot id: %v", err)
			continue
		}
		snapshot := Snapshot{
			SchemaVersion: SchemaVersion,
			Provider:      descriptor.Name,
			Instance:      descriptor.Instance,
			Capabilities:  descriptor.Capabilities,
			GenerationID:  m.generationID,
			SnapshotID:    snapshotID,
			Sequence:      m.sequences[key] + 1,
			TTLSeconds:    descriptor.TTLSeconds,
			Mode:          SnapshotModeFull,
			CollectedAt:   time.Now().UTC(),
			Resources:     payload.Resources,
			Relationships: payload.Relationships,
		}
		if err := m.client.Post(ctx, snapshot); err != nil {
			m.pending[key] = snapshot
			m.logger.Printf("[extensions] snapshot %s/%s failed: %v", descriptor.Name, descriptor.Instance, err)
			continue
		}
		m.sequences[key] = snapshot.Sequence
	}
}

func collectProvider(ctx context.Context, provider Provider) (payload Payload, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("provider panic: %v", recovered)
			payload = Payload{}
		}
	}()
	return provider.Collect(ctx)
}
