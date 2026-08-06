package cmd

import (
	"fmt"
	"time"

	"github.com/komari-monitor/komari-agent/extensions"
	dockerprovider "github.com/komari-monitor/komari-agent/extensions/providers/docker"
	proxmoxprovider "github.com/komari-monitor/komari-agent/extensions/providers/proxmox"
	slurmprovider "github.com/komari-monitor/komari-agent/extensions/providers/slurm"
	wslprovider "github.com/komari-monitor/komari-agent/extensions/providers/wsl"
)

func configureExtensionProviders() error {
	if flags.DockerEnabled {
		if err := configureDockerProvider(); err != nil {
			return err
		}
	}
	if flags.ProxmoxEnabled {
		if err := configureProxmoxProvider(); err != nil {
			return err
		}
	}
	if flags.WSLEnabled {
		if err := configureWSLProvider(); err != nil {
			return err
		}
	}
	if flags.SlurmEnabled {
		if err := configureSlurmProvider(); err != nil {
			return err
		}
	}
	return nil
}

func configureSlurmProvider() error {
	if flags.SlurmTTLSeconds <= 0 {
		return fmt.Errorf("Slurm TTL must be positive")
	}
	provider, err := slurmprovider.New(slurmprovider.Config{Instance: flags.SlurmInstance, TTLSeconds: uint32(flags.SlurmTTLSeconds)})
	if err != nil {
		return fmt.Errorf("configure Slurm extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register Slurm extension provider: %w", err)
	}
	return nil
}

func configureWSLProvider() error {
	if flags.WSLTTLSeconds <= 0 {
		return fmt.Errorf("WSL TTL must be positive")
	}
	provider, err := wslprovider.New(wslprovider.Config{Instance: flags.WSLInstance, TTLSeconds: uint32(flags.WSLTTLSeconds)})
	if err != nil {
		return fmt.Errorf("configure WSL extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register WSL extension provider: %w", err)
	}
	return nil
}

func configureDockerProvider() error {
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

func configureProxmoxProvider() error {
	if flags.ProxmoxTTLSeconds <= 0 {
		return fmt.Errorf("Proxmox TTL must be positive")
	}
	if flags.ProxmoxTimeout <= 0 {
		return fmt.Errorf("Proxmox timeout must be positive")
	}
	provider, err := proxmoxprovider.New(proxmoxprovider.Config{
		Instance: flags.ProxmoxInstance, Endpoint: flags.ProxmoxEndpoint,
		TokenID: flags.ProxmoxTokenID, TokenSecret: flags.ProxmoxTokenSecret,
		IncludeStopped: flags.ProxmoxIncludeStopped, TTLSeconds: uint32(flags.ProxmoxTTLSeconds),
		Timeout: time.Duration(flags.ProxmoxTimeout) * time.Second, InsecureSkipVerify: flags.ProxmoxTLSInsecure,
	})
	if err != nil {
		return fmt.Errorf("configure Proxmox extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register Proxmox extension provider: %w", err)
	}
	return nil
}
