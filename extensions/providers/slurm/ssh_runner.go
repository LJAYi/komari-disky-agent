package slurm

import (
	"context"
	"fmt"
	"strings"

	"github.com/komari-monitor/komari-agent/extensions/sshx"
)

type sshCommandClient interface {
	Run(context.Context, string) ([]byte, error)
}

type sshRunner struct {
	client sshCommandClient
}

func NewSSHRunner(config sshx.Config) (Runner, error) {
	client, err := sshx.New(config)
	if err != nil {
		return nil, fmt.Errorf("configure Slurm SSH transport: %w", err)
	}
	return &sshRunner{client: client}, nil
}

func (r *sshRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	command, err := slurmSSHCommand(name, args)
	if err != nil {
		return nil, err
	}
	return r.client.Run(ctx, command)
}

func slurmSSHCommand(name string, args []string) (string, error) {
	signature := name + "\x00" + strings.Join(args, "\x00")
	switch signature {
	case "sinfo\x00--noheader\x00-o\x00%P|%a|%D|%T|%C|%G":
		return "sinfo --noheader -o '%P|%a|%D|%T|%C|%G'", nil
	case "squeue\x00--noheader\x00-o\x00%i|%j|%P|%u|%T|%M|%D|%R|%b":
		return "squeue --noheader -o '%i|%j|%P|%u|%T|%M|%D|%R|%b'", nil
	case "scontrol\x00show\x00node\x00-o":
		return "scontrol show node -o", nil
	case "systemctl\x00is-active\x00slurmctld":
		return "systemctl is-active slurmctld", nil
	case "systemctl\x00is-active\x00slurmd":
		return "systemctl is-active slurmd", nil
	default:
		return "", fmt.Errorf("Slurm SSH command is not allowed: %s", name)
	}
}
