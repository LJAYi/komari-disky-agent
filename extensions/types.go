// Package extensions defines the device-side extension provider contract used
// by Komari Disky Agent. Providers describe resources around a Komari client;
// standard host metrics continue to use Komari's native agent protocol.
package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"time"
)

const (
	SchemaVersion    = 1
	SnapshotModeFull = "full"
)

var AgentCapabilities = []string{
	"agent.basic_info",
	"agent.report",
	"agent.ping",
	"agent.task",
	"agent.terminal",
	"agent.update",
	"extension.snapshot",
}

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)

// Descriptor is stable metadata for a provider instance.
type Descriptor struct {
	Name         string   `json:"name"`
	Instance     string   `json:"instance"`
	Capabilities []string `json:"capabilities,omitempty"`
	TTLSeconds   uint32   `json:"ttl_seconds"`
}

// Resource is a provider-owned object. ID must be stable within the provider
// instance. Attributes use raw JSON values so provider-specific state remains
// extensible while preserving the plugin's JSON wire schema.
type Resource struct {
	ID         string                     `json:"id"`
	Type       string                     `json:"type"`
	Name       string                     `json:"name,omitempty"`
	Status     string                     `json:"status,omitempty"`
	Labels     map[string]string          `json:"labels,omitempty"`
	Attributes map[string]json.RawMessage `json:"attributes,omitempty"`
	Metrics    map[string]float64         `json:"metrics,omitempty"`
}

// Relationship represents a typed edge between two resource IDs.
type Relationship struct {
	Source     string                     `json:"source"`
	Target     string                     `json:"target"`
	Type       string                     `json:"type"`
	Attributes map[string]json.RawMessage `json:"attributes,omitempty"`
}

// Payload is a complete replacement snapshot for one provider instance.
type Payload struct {
	Resources     []Resource     `json:"resources"`
	Relationships []Relationship `json:"relationships"`
}

// Snapshot is the authenticated wire payload. It deliberately has no
// source_client_uuid: the plugin derives client identity from the Agent token.
type Snapshot struct {
	SchemaVersion int            `json:"schema_version"`
	Provider      string         `json:"provider"`
	Instance      string         `json:"provider_instance"`
	Capabilities  []string       `json:"capabilities,omitempty"`
	GenerationID  string         `json:"generation_id"`
	SnapshotID    string         `json:"snapshot_id"`
	Sequence      uint64         `json:"sequence"`
	TTLSeconds    uint32         `json:"ttl_seconds"`
	Mode          string         `json:"mode"`
	CollectedAt   time.Time      `json:"collected_at"`
	Resources     []Resource     `json:"resources"`
	Relationships []Relationship `json:"relationships"`
}

// Provider collects one full snapshot. Collect must honor context cancellation.
type Provider interface {
	Descriptor() Descriptor
	Collect(context.Context) (Payload, error)
}

type CapabilityManifest struct {
	Agent     []string     `json:"agent"`
	Providers []Descriptor `json:"providers"`
}

func Manifest(registry *Registry) CapabilityManifest {
	agent := append([]string(nil), AgentCapabilities...)
	sort.Strings(agent)
	providers := []Descriptor(nil)
	if registry != nil {
		providers = registry.Descriptors()
	}
	return CapabilityManifest{Agent: agent, Providers: providers}
}

func ValidateDescriptor(d Descriptor) error {
	if !namePattern.MatchString(d.Name) {
		return fmt.Errorf("invalid provider name %q", d.Name)
	}
	if d.Instance == "" || len(d.Instance) > 128 {
		return errors.New("provider instance must contain 1 to 128 characters")
	}
	if d.TTLSeconds == 0 {
		return errors.New("provider ttl_seconds must be positive")
	}
	for _, capability := range d.Capabilities {
		if !namePattern.MatchString(capability) {
			return fmt.Errorf("invalid capability %q", capability)
		}
	}
	return nil
}

func normalizeDescriptor(d Descriptor) Descriptor {
	d.Capabilities = append([]string(nil), d.Capabilities...)
	sort.Strings(d.Capabilities)
	return d
}
