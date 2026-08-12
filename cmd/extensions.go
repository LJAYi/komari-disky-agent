package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/komari-monitor/komari-agent/extensions"
	dockerprovider "github.com/komari-monitor/komari-agent/extensions/providers/docker"
	hardwareprovider "github.com/komari-monitor/komari-agent/extensions/providers/hardware"
	nvidiaprovider "github.com/komari-monitor/komari-agent/extensions/providers/nvidia"
	proxmoxprovider "github.com/komari-monitor/komari-agent/extensions/providers/proxmox"
	slurmprovider "github.com/komari-monitor/komari-agent/extensions/providers/slurm"
	wslprovider "github.com/komari-monitor/komari-agent/extensions/providers/wsl"
	"github.com/komari-monitor/komari-agent/extensions/sshx"
)

func configureExtensionProviders() error {
	if flags.HardwareEnabled {
		if err := configureHardwareProvider(); err != nil {
			return err
		}
	}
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
	if flags.WSLSSHEnabled {
		if err := configureWSLSSHProvider(); err != nil {
			return err
		}
	}
	if flags.SlurmEnabled {
		if err := configureSlurmProvider(); err != nil {
			return err
		}
	}
	if flags.SlurmSSHEnabled {
		if err := configureSlurmSSHProvider(); err != nil {
			return err
		}
	}
	if flags.NVIDIAEnabled {
		if err := configureNVIDIAProvider(); err != nil {
			return err
		}
	}
	if flags.NVIDIASSHEnabled {
		if err := configureNVIDIASSHProvider(); err != nil {
			return err
		}
	}
	return nil
}

func configureHardwareProvider() error {
	if flags.HardwareTTLSeconds <= 0 {
		return fmt.Errorf("hardware TTL must be positive")
	}
	config := hardwareprovider.Config{Instance: flags.HardwareInstance, TTLSeconds: uint32(flags.HardwareTTLSeconds), Root: flags.HardwareRoot}
	if flags.ProxmoxEnabled {
		if hostname, hostnameErr := os.Hostname(); hostnameErr == nil && hostname != "" {
			config.ParentProvider = "proxmox"
			config.ParentInstance = flags.ProxmoxInstance
			config.ParentResourceID = "proxmox.node:" + hostname
		}
	}
	provider, err := hardwareprovider.New(config)
	if err != nil {
		return fmt.Errorf("configure hardware extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register hardware extension provider: %w", err)
	}
	return nil
}

func configureNVIDIAProvider() error {
	if flags.NVIDIATTLSeconds <= 0 {
		return fmt.Errorf("NVIDIA TTL must be positive")
	}
	provider, err := nvidiaprovider.New(nvidiaprovider.Config{Instance: flags.NVIDIAInstance, TTLSeconds: uint32(flags.NVIDIATTLSeconds)})
	if err != nil {
		return fmt.Errorf("configure NVIDIA extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register NVIDIA extension provider: %w", err)
	}
	return nil
}

func configureNVIDIASSHProvider() error {
	if flags.NVIDIASSHTTLSeconds <= 0 || flags.NVIDIASSHTimeout <= 0 {
		return fmt.Errorf("NVIDIA SSH TTL and timeout must be positive")
	}
	runner, err := nvidiaprovider.NewSSHRunner(sshx.Config{
		Address: flags.NVIDIASSHAddress, User: flags.NVIDIASSHUser,
		PrivateKeyPath: flags.NVIDIASSHPrivateKeyPath, PrivateKeyPassphrase: flags.NVIDIASSHKeyPassphrase,
		Password: flags.NVIDIASSHPassword, HostKeyFingerprint: flags.NVIDIASSHHostKey,
		InsecureIgnoreHostKey: flags.NVIDIASSHInsecureHostKey, Timeout: time.Duration(flags.NVIDIASSHTimeout) * time.Second,
	})
	if err != nil {
		return err
	}
	provider, err := nvidiaprovider.New(nvidiaprovider.Config{
		Instance: flags.NVIDIASSHInstance, TTLSeconds: uint32(flags.NVIDIASSHTTLSeconds), Runner: runner,
		ParentProvider: flags.NVIDIASSHParentProvider, ParentInstance: flags.NVIDIASSHParentInstance,
		ParentResourceID: flags.NVIDIASSHParentResource,
	})
	if err != nil {
		return fmt.Errorf("configure NVIDIA SSH extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register NVIDIA SSH extension provider: %w", err)
	}
	return nil
}

func configureWSLSSHProvider() error {
	if flags.WSLSSHTTLSeconds <= 0 || flags.WSLSSHTimeout <= 0 {
		return fmt.Errorf("Windows WSL SSH TTL and timeout must be positive")
	}
	sshConfig := sshx.Config{
		Address: flags.WSLSSHAddress, User: flags.WSLSSHUser,
		PrivateKeyPath: flags.WSLSSHPrivateKeyPath, PrivateKeyPassphrase: flags.WSLSSHKeyPassphrase,
		Password: flags.WSLSSHPassword, HostKeyFingerprint: flags.WSLSSHHostKey,
		InsecureIgnoreHostKey: flags.WSLSSHInsecureHostKey, Timeout: time.Duration(flags.WSLSSHTimeout) * time.Second,
	}
	var runner wslprovider.Runner
	var err error
	if flags.WSLSSHCollectMetrics {
		runner, err = wslprovider.NewSSHMetricsRunner(sshConfig)
	} else {
		runner, err = wslprovider.NewSSHRunner(sshConfig)
	}
	if err != nil {
		return err
	}
	provider, err := wslprovider.New(wslprovider.Config{
		Instance: flags.WSLSSHInstance, TTLSeconds: uint32(flags.WSLSSHTTLSeconds), Runner: runner,
		CollectMetrics: flags.WSLSSHCollectMetrics,
		Names:          flags.WSLSSHNames, ParentProvider: flags.WSLSSHParentProvider,
		ParentInstance: flags.WSLSSHParentInstance, ParentResourceID: flags.WSLSSHParentResource,
	})
	if err != nil {
		return fmt.Errorf("configure Windows WSL SSH extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register Windows WSL SSH extension provider: %w", err)
	}
	return nil
}

func configureSlurmSSHProvider() error {
	if flags.SlurmSSHTTLSeconds <= 0 || flags.SlurmSSHTimeout <= 0 {
		return fmt.Errorf("Slurm SSH TTL and timeout must be positive")
	}
	runner, err := slurmprovider.NewSSHRunner(sshx.Config{
		Address: flags.SlurmSSHAddress, User: flags.SlurmSSHUser,
		PrivateKeyPath: flags.SlurmSSHPrivateKeyPath, PrivateKeyPassphrase: flags.SlurmSSHKeyPassphrase,
		Password: flags.SlurmSSHPassword, HostKeyFingerprint: flags.SlurmSSHHostKey,
		InsecureIgnoreHostKey: flags.SlurmSSHInsecureHostKey, Timeout: time.Duration(flags.SlurmSSHTimeout) * time.Second,
	})
	if err != nil {
		return err
	}
	provider, err := slurmprovider.New(slurmprovider.Config{
		Instance: flags.SlurmSSHInstance, TTLSeconds: uint32(flags.SlurmSSHTTLSeconds), Runner: runner,
		ParentProvider: flags.SlurmSSHParentProvider, ParentInstance: flags.SlurmSSHParentInstance,
		ParentResourceID: flags.SlurmSSHParentResource,
	})
	if err != nil {
		return fmt.Errorf("configure Slurm SSH extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register Slurm SSH extension provider: %w", err)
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
	provider, err := wslprovider.New(wslprovider.Config{
		Instance: flags.WSLInstance, TTLSeconds: uint32(flags.WSLTTLSeconds), Names: flags.WSLNames,
		CollectMetrics: flags.WSLCollectMetrics,
	})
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
		CollectGuestMemory: flags.ProxmoxQGAMemory,
	})
	if err != nil {
		return fmt.Errorf("configure Proxmox extension provider: %w", err)
	}
	if err := extensions.DefaultRegistry.Register(provider); err != nil {
		return fmt.Errorf("register Proxmox extension provider: %w", err)
	}
	return nil
}
