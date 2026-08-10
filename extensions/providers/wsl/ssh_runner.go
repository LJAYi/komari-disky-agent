package wsl

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"unicode/utf16"

	"github.com/komari-monitor/komari-agent/extensions/sshx"
)

type sshCommandClient interface {
	Run(context.Context, string) ([]byte, error)
}

type sshRunner struct {
	client sshCommandClient
	script string
}

func NewSSHRunner(config sshx.Config) (Runner, error) {
	client, err := sshx.New(config)
	if err != nil {
		return nil, fmt.Errorf("configure Windows WSL SSH transport: %w", err)
	}
	return &sshRunner{client: client, script: DiscoveryPowerShellScript}, nil
}

func NewSSHMetricsRunner(config sshx.Config) (Runner, error) {
	client, err := sshx.New(config)
	if err != nil {
		return nil, fmt.Errorf("configure Windows WSL SSH transport: %w", err)
	}
	return &sshRunner{client: client, script: MetricsPowerShellScript}, nil
}

func (r *sshRunner) Run(ctx context.Context) ([]byte, error) {
	script := r.script
	if script == "" {
		script = DiscoveryPowerShellScript
	}
	command := "powershell.exe -NoLogo -NoProfile -NonInteractive -EncodedCommand " + encodePowerShell(script)
	output, runErr := r.client.Run(ctx, command)
	jsonOutput, extractErr := extractJSONArray(output)
	if extractErr == nil {
		// Windows OpenSSH can omit the exit-status message after returning valid
		// output. A complete JSON payload is authoritative in that case.
		return jsonOutput, nil
	}
	if runErr != nil {
		return nil, runErr
	}
	return nil, extractErr
}

func encodePowerShell(script string) string {
	encoded := utf16.Encode([]rune(script))
	data := make([]byte, len(encoded)*2)
	for i, value := range encoded {
		data[i*2] = byte(value)
		data[i*2+1] = byte(value >> 8)
	}
	return base64.StdEncoding.EncodeToString(data)
}

func extractJSONArray(output []byte) ([]byte, error) {
	output = bytes.TrimPrefix(output, []byte{0xef, 0xbb, 0xbf})
	start := bytes.IndexByte(output, '[')
	end := bytes.LastIndexByte(output, ']')
	if start < 0 || end < start {
		return nil, fmt.Errorf("Windows WSL SSH output did not contain a JSON array")
	}
	result := bytes.TrimSpace(output[start : end+1])
	if !json.Valid(result) {
		return nil, fmt.Errorf("Windows WSL SSH returned invalid JSON")
	}
	return result, nil
}
