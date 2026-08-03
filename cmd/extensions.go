package cmd

import (
	"fmt"
	"time"

	"github.com/komari-monitor/komari-agent/extensions"
	dockerprovider "github.com/komari-monitor/komari-agent/extensions/providers/docker"
)

func configureExtensionProviders() error {
	if !flags.DockerEnabled {
		return nil
	}
	if flags.DockerTTLSeconds <= 0 {
		return fmt.Errorf("docker TTL must be positive")
	}
	if flags.DockerTimeout <= 0 {
		return fmt.Errorf("docker timeout must be positive")
	}
	provider, err := dockerprovider.New(dockerprovider.Config{
		Instance: flags.DockerInstance, Endpoint: flags.DockerEndpoint,
		IncludeStopped: flags.DockerIncludeStopped, RequireMonitorLabel: flags.DockerRequireLabel,
		TTLSeconds: uint32(flags.DockerTTLSeconds), Timeout: time.Duration(flags.DockerTimeout) * time.Second,
		TLSCAFile: flags.DockerTLSCAFile, TLSCertFile: flags.DockerTLSCertFile, TLSKeyFile: flags.DockerTLSKeyFile,
		InsecureSkipVerify: flags.DockerTLSInsecure, InsecureAllowHTTP: flags.DockerAllowHTTP,
	})
	if err != nil {
		return fmt.Errorf("configure Docker extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register Docker extension provider: %w", err)
	}
	return nil
}
