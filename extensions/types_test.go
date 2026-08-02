package extensions

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSnapshotV1WireSchema(t *testing.T) {
	snapshot := Snapshot{
		SchemaVersion: SchemaVersion,
		Provider:      "docker", Instance: "local", GenerationID: "550e8400-e29b-41d4-a716-446655440000",
		SnapshotID: "550e8400-e29b-41d4-a716-446655440001", Sequence: 7, TTLSeconds: 90,
		Mode: SnapshotModeFull, CollectedAt: time.Unix(0, 0).UTC(),
		Resources: []Resource{{
			ID: "container:web", Type: "docker.container", Name: "web", Status: "running",
			Labels: map[string]string{"compose.project": "demo"},
			Attributes: map[string]json.RawMessage{
				"health": json.RawMessage(`{"status":"healthy","checks":[1,true,null]}`),
			},
			Metrics: map[string]float64{"cpu.usage": 12.5},
		}},
		Relationships: []Relationship{{
			Source: "engine:local", Target: "container:web", Type: "contains",
			Attributes: map[string]json.RawMessage{"managed": json.RawMessage(`true`)},
		}},
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(payload, &wire); err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{
		"schema_version", "provider", "provider_instance", "generation_id", "snapshot_id",
		"sequence", "ttl_seconds", "mode", "collected_at", "resources", "relationships",
	} {
		if _, ok := wire[required]; !ok {
			t.Errorf("missing required wire field %q: %s", required, payload)
		}
	}
	for _, legacy := range []string{"source_client_uuid"} {
		if _, ok := wire[legacy]; ok {
			t.Errorf("legacy field %q leaked into envelope", legacy)
		}
	}
	var resourceWire []map[string]json.RawMessage
	if err := json.Unmarshal(wire["resources"], &resourceWire); err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []string{"parent_id", "data"} {
		if _, ok := resourceWire[0][legacy]; ok {
			t.Errorf("legacy resource field %q leaked into wire payload", legacy)
		}
	}
	var relationshipWire []map[string]json.RawMessage
	if err := json.Unmarshal(wire["relationships"], &relationshipWire); err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []string{"from", "to"} {
		if _, ok := relationshipWire[0][legacy]; ok {
			t.Errorf("legacy relationship field %q leaked into wire payload", legacy)
		}
	}
	var decoded Snapshot
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.SchemaVersion != 1 || decoded.Resources[0].Status != "running" || decoded.Relationships[0].Source != "engine:local" {
		t.Fatalf("wire round trip mismatch: %+v", decoded)
	}
}

func TestEmptySnapshotAlwaysEmitsArrays(t *testing.T) {
	snapshot := Snapshot{Resources: []Resource{}, Relationships: []Relationship{}}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(payload, &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire["resources"]) != "[]" || string(wire["relationships"]) != "[]" {
		t.Fatalf("empty arrays must be explicit: %s", payload)
	}
}
