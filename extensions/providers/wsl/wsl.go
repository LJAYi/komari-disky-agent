// Package wsl discovers Windows Subsystem for Linux distributions registered
// to the Windows user running the Agent. Stopped distributions are never
// started by discovery.
package wsl

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/komari-monitor/komari-agent/extensions"
)

type Runner interface {
	Run(context.Context) ([]byte, error)
}

type Config struct {
	Instance         string
	TTLSeconds       uint32
	Runner           Runner
	Names            map[string]string
	ParentProvider   string
	ParentInstance   string
	ParentResourceID string
	CollectMetrics   bool
}

type Provider struct {
	config Config
	runner Runner
}

func New(config Config) (*Provider, error) {
	parentFields := 0
	for _, value := range []string{config.ParentProvider, config.ParentInstance, config.ParentResourceID} {
		if strings.TrimSpace(value) != "" {
			parentFields++
		}
	}
	if parentFields != 0 && parentFields != 3 {
		return nil, fmt.Errorf("WSL parent_provider, parent_instance, and parent_resource_id must be configured together")
	}
	if config.Instance == "" {
		config.Instance = "local"
	}
	if config.TTLSeconds == 0 {
		config.TTLSeconds = 90
	}
	runner := config.Runner
	if runner == nil {
		runner = platformRunner(config.CollectMetrics)
	}
	if runner == nil {
		return nil, fmt.Errorf("WSL discovery is available only on Windows")
	}
	return &Provider{config: config, runner: runner}, nil
}

func (p *Provider) Descriptor() extensions.Descriptor {
	capabilities := []string{"windows.wsl", "windows.wsl.discovery"}
	if p.config.CollectMetrics {
		capabilities = append(capabilities, "windows.wsl.metrics")
	}
	return extensions.Descriptor{Name: "windows_wsl", Instance: p.config.Instance, TTLSeconds: p.config.TTLSeconds,
		Capabilities: capabilities}
}

type distribution struct {
	GUID        string             `json:"guid"`
	Name        string             `json:"name"`
	Version     int                `json:"version"`
	DefaultUID  uint32             `json:"default_uid"`
	Running     bool               `json:"running"`
	Metrics     map[string]float64 `json:"metrics"`
	MetricError string             `json:"metric_error"`
}

func (p *Provider) Collect(ctx context.Context) (extensions.Payload, error) {
	output, err := p.runner.Run(ctx)
	if err != nil {
		return extensions.Payload{}, fmt.Errorf("discover WSL distributions: %w", err)
	}
	var distributions []distribution
	if err := json.Unmarshal(output, &distributions); err != nil {
		return extensions.Payload{}, fmt.Errorf("decode WSL discovery output: %w", err)
	}
	resources := make([]extensions.Resource, 0, len(distributions))
	for _, distro := range distributions {
		guid := strings.ToLower(strings.Trim(strings.TrimSpace(distro.GUID), "{}"))
		if guid == "" || strings.TrimSpace(distro.Name) == "" {
			continue
		}
		name := distro.Name
		if alias := strings.TrimSpace(p.config.Names[distro.Name]); alias != "" {
			name = alias
		}
		status := "stopped"
		if distro.Running {
			status = "running"
		}
		attributes := map[string]any{
			"distribution_guid": guid, "distribution_name": distro.Name,
			"wsl_version": distro.Version, "default_uid": distro.DefaultUID,
		}
		if strings.TrimSpace(distro.MetricError) != "" {
			attributes["metrics_error"] = distro.MetricError
		}
		if p.config.ParentResourceID != "" {
			attributes["parent_resource_id"] = p.config.ParentResourceID
			attributes["parent_provider"] = p.config.ParentProvider
			attributes["parent_provider_instance"] = p.config.ParentInstance
		}
		resources = append(resources, extensions.Resource{ID: "windows.wsl:" + guid, Type: "windows.wsl", Name: name, Status: status,
			Attributes: rawMap(attributes), Metrics: distro.Metrics})
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].ID < resources[j].ID })
	return extensions.Payload{Resources: resources, Relationships: []extensions.Relationship{}}, nil
}

func rawMap(values map[string]any) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		encoded, _ := json.Marshal(value)
		result[key] = encoded
	}
	return result
}
