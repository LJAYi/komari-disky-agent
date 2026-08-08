package nvidia

import (
	"context"
	"testing"
)

type fakeSSHClient struct{ command string }

func (f *fakeSSHClient) Run(_ context.Context, command string) ([]byte, error) {
	f.command = command
	return []byte(""), nil
}

func TestSSHRunnerAllowsOnlyFixedNvidiaSMIQuery(t *testing.T) {
	client := &fakeSSHClient{}
	runner := &sshRunner{client: client}
	if _, err := runner.Run(context.Background(), "nvidia-smi", "--query-gpu="+queryFields, "--format=csv,noheader,nounits"); err != nil {
		t.Fatal(err)
	}
	if client.command != "nvidia-smi --query-gpu="+queryFields+" --format=csv,noheader,nounits" {
		t.Fatalf("command = %q", client.command)
	}
	if _, err := runner.Run(context.Background(), "sh", "-c", "id"); err == nil {
		t.Fatal("expected non-allowlisted command rejection")
	}
}
