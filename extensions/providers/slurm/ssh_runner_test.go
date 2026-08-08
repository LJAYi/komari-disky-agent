package slurm

import (
	"context"
	"testing"
)

type fakeSlurmSSHClient struct {
	command string
}

func (f *fakeSlurmSSHClient) Run(_ context.Context, command string) ([]byte, error) {
	f.command = command
	return []byte("ok"), nil
}

func TestSlurmSSHRunnerAllowsOnlyCollectorCommands(t *testing.T) {
	client := &fakeSlurmSSHClient{}
	runner := &sshRunner{client: client}
	if _, err := runner.Run(context.Background(), "sinfo", "--noheader", "-o", "%P|%a|%D|%T|%C|%G"); err != nil {
		t.Fatal(err)
	}
	if client.command != "sinfo --noheader -o '%P|%a|%D|%T|%C|%G'" {
		t.Fatalf("unexpected command: %s", client.command)
	}
	if _, err := runner.Run(context.Background(), "sh", "-c", "id"); err == nil {
		t.Fatal("expected non-allowlisted command to be rejected")
	}
}

func TestSlurmSSHRunnerAllowsOnlyKnownServices(t *testing.T) {
	if _, err := slurmSSHCommand("systemctl", []string{"is-active", "ssh"}); err == nil {
		t.Fatal("expected unknown service to be rejected")
	}
	if command, err := slurmSSHCommand("systemctl", []string{"is-active", "slurmd"}); err != nil || command != "systemctl is-active slurmd" {
		t.Fatalf("unexpected result: %q %v", command, err)
	}
}

func TestSlurmSSHRunnerAllowsJobNameQuery(t *testing.T) {
	command, err := slurmSSHCommand("squeue", []string{"--noheader", "-o", "%i|%j|%P|%u|%T|%M|%D|%R|%b"})
	if err != nil {
		t.Fatal(err)
	}
	if command != "squeue --noheader -o '%i|%j|%P|%u|%T|%M|%D|%R|%b'" {
		t.Fatalf("command = %q", command)
	}
}
