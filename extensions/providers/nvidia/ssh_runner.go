package nvidia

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
		return nil, fmt.Errorf("configure NVIDIA SSH transport: %w", err)
	}
	return &sshRunner{client: client}, nil
}

func (r *sshRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	command, err := nvidiaSSHCommand(name, args)
	if err != nil {
		return nil, err
	}
	return r.client.Run(ctx, command)
}

func nvidiaSSHCommand(name string, args []string) (string, error) {
	signature := name + "\x00" + strings.Join(args, "\x00")
	want := "nvidia-smi\x00--query-gpu=" + queryFields + "\x00--format=csv,noheader,nounits"
	if signature != want {
		return "", fmt.Errorf("NVIDIA SSH command is not allowed: %s", name)
	}
	return "nvidia-smi --query-gpu=" + queryFields + " --format=csv,noheader,nounits", nil
}
