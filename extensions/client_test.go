package extensions

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestClientRetriesIdenticalSnapshot(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	var ids []string
	var sequences []string
	var tokens []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Encoding") != "" {
			t.Errorf("snapshot v1 must not use content encoding: %q", r.Header.Get("Content-Encoding"))
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, body)
		ids = append(ids, r.Header.Get("Idempotency-Key"))
		sequences = append(sequences, r.Header.Get("X-Komari-Snapshot-Sequence"))
		tokens = append(tokens, r.URL.Query().Get("token"))
		attempt := len(bodies)
		mu.Unlock()
		if attempt == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client, err := NewClient(ClientConfig{
		URL: server.URL + "/snapshot?existing=1", Token: "secret", Timeout: time.Second,
		MaxRetries: 1, RetryDelay: func(int) time.Duration { return 0 },
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := Snapshot{SchemaVersion: SchemaVersion, Provider: "fixture", Instance: "local", SnapshotID: "550e8400-e29b-41d4-a716-446655440000", Sequence: 42, GenerationID: "550e8400-e29b-41d4-a716-446655440001", TTLSeconds: 90, Mode: SnapshotModeFull}
	if err := client.Post(context.Background(), snapshot); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 || string(bodies[0]) != string(bodies[1]) {
		t.Fatalf("retries did not preserve body: %q / %q", bodies[0], bodies[1])
	}
	for i := range ids {
		if ids[i] != snapshot.SnapshotID || sequences[i] != "42" || tokens[i] != "secret" {
			t.Fatalf("attempt %d identity mismatch: id=%q sequence=%q token=%q", i, ids[i], sequences[i], tokens[i])
		}
	}
	var decoded Snapshot
	if err := json.Unmarshal(bodies[0], &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.SnapshotID != snapshot.SnapshotID {
		t.Fatalf("snapshot id = %q", decoded.SnapshotID)
	}
}

func TestSnapshotIDIsUUIDv4(t *testing.T) {
	id, err := NewSnapshotID()
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' || id[14] != '4' {
		t.Fatalf("snapshot id is not UUIDv4: %q", id)
	}
}

func TestSnapshotOmitsSourceClientUUID(t *testing.T) {
	payload, err := json.Marshal(Snapshot{SchemaVersion: SchemaVersion, Provider: "fixture", Instance: "local"})
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(payload, &object); err != nil {
		t.Fatal(err)
	}
	if _, exists := object["source_client_uuid"]; exists {
		t.Fatal("snapshot must not carry a caller-controlled source_client_uuid")
	}
}
