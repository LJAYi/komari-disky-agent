package wsl

import (
	"context"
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
