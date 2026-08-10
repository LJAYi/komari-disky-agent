package wsl

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"unicode/utf16"
)

type fakeWSLSSHClient struct {
	output  []byte
	err     error
	command string
}

func (f *fakeWSLSSHClient) Run(_ context.Context, command string) ([]byte, error) {
	f.command = command
	return f.output, f.err
}

func TestSSHRunnerAcceptsValidJSONWhenExitStatusIsMissing(t *testing.T) {
	client := &fakeWSLSSHClient{
		output: []byte("warning\r\n[{\"guid\":\"abc\",\"name\":\"Ubuntu\"}]\r\n"),
		err:    errors.New("remote command exited without exit status"),
	}
	runner := &sshRunner{client: client}
	output, err := runner.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != `[{"guid":"abc","name":"Ubuntu"}]` {
		t.Fatalf("unexpected output: %s", output)
	}
	parts := strings.Fields(client.command)
	encoded := parts[len(parts)-1]
	bytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	units := make([]uint16, len(bytes)/2)
	for i := range units {
		units[i] = uint16(bytes[i*2]) | uint16(bytes[i*2+1])<<8
	}
	if got := string(utf16.Decode(units)); got != DiscoveryPowerShellScript {
		t.Fatal("encoded PowerShell script did not round trip")
	}
}

func TestSSHRunnerRejectsMissingJSON(t *testing.T) {
	runner := &sshRunner{client: &fakeWSLSSHClient{output: []byte("CLIXML"), err: errors.New("failed")}}
	if _, err := runner.Run(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

func TestSSHMetricsRunnerUsesMetricsScript(t *testing.T) {
	client := &fakeWSLSSHClient{output: []byte(`[]`)}
	runner := &sshRunner{client: client, script: MetricsPowerShellScript}
	if _, err := runner.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	parts := strings.Fields(client.command)
	encoded, err := base64.StdEncoding.DecodeString(parts[len(parts)-1])
	if err != nil {
		t.Fatal(err)
	}
	units := make([]uint16, len(encoded)/2)
	for i := range units {
		units[i] = uint16(encoded[i*2]) | uint16(encoded[i*2+1])<<8
	}
	if got := string(utf16.Decode(units)); got != MetricsPowerShellScript {
		t.Fatal("metrics script mismatch")
	}
}
