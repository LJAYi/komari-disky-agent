// Package nvidia discovers NVIDIA GPU devices locally or through an
// allow-listed Runner. It is an extension provider so a site Agent can attach
// GPU inventory from an agentless guest without replacing Komari host metrics.
package nvidia

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/komari-monitor/komari-agent/extensions"
)

const (
	queryFields = "index,uuid,name,driver_version,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw,power.limit"
	mib         = 1024 * 1024
)

type Runner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}

type commandRunner struct{}

func (commandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

type Config struct {
	Instance         string
	TTLSeconds       uint32
	Runner           Runner
	ParentProvider   string
	ParentInstance   string
	ParentResourceID string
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
		return nil, fmt.Errorf("NVIDIA parent_provider, parent_instance, and parent_resource_id must be configured together")
	}
	if config.Instance == "" {
		config.Instance = "local"
	}
	if config.TTLSeconds == 0 {
		config.TTLSeconds = 90
	}
	if config.Runner == nil {
		config.Runner = commandRunner{}
	}
	return &Provider{config: config, runner: config.Runner}, nil
}

func (p *Provider) Descriptor() extensions.Descriptor {
	return extensions.Descriptor{Name: "nvidia", Instance: p.config.Instance, TTLSeconds: p.config.TTLSeconds,
		Capabilities: []string{"nvidia.gpu", "nvidia.gpu.metrics"}}
}

func (p *Provider) Collect(ctx context.Context) (extensions.Payload, error) {
	output, err := p.runner.Run(ctx, "nvidia-smi", "--query-gpu="+queryFields, "--format=csv,noheader,nounits")
	if err != nil {
		return extensions.Payload{}, fmt.Errorf("query NVIDIA GPUs: %w", err)
	}
	resources, err := p.parse(output)
	if err != nil {
		return extensions.Payload{}, err
	}
	return extensions.Payload{Resources: resources, Relationships: []extensions.Relationship{}}, nil
}

func (p *Provider) parse(output []byte) ([]extensions.Resource, error) {
	reader := csv.NewReader(strings.NewReader(string(output)))
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	resources := make([]extensions.Resource, 0, 4)
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode nvidia-smi CSV: %w", err)
		}
		if len(record) != 10 {
			return nil, fmt.Errorf("decode nvidia-smi CSV: got %d fields, want 10", len(record))
		}
		for index := range record {
			record[index] = strings.TrimSpace(record[index])
		}
		index, uuid, name := record[0], record[1], record[2]
		if name == "" || unavailable(name) {
			continue
		}
		stableID := uuid
		if stableID == "" || unavailable(stableID) {
			stableID = p.config.Instance + ":index-" + index
		}
		attributes := map[string]any{"index": parseInt(index), "uuid": uuid, "driver_version": record[3]}
		if p.config.ParentResourceID != "" {
			attributes["parent_resource_id"] = p.config.ParentResourceID
			attributes["parent_provider"] = p.config.ParentProvider
			attributes["parent_provider_instance"] = p.config.ParentInstance
		}
		metrics := make(map[string]float64)
		if value, ok := parseFloatOptional(record[4]); ok {
			metrics["utilization.percent"] = value
		}
		memoryUsed, usedOK := parseFloatOptional(record[5])
		memoryTotal, totalOK := parseFloatOptional(record[6])
		if usedOK {
			metrics["memory.used_bytes"] = memoryUsed * mib
		}
		if totalOK {
			metrics["memory.total_bytes"] = memoryTotal * mib
		}
		if usedOK && totalOK {
			metrics["memory.used_percent"] = ratioPercent(memoryUsed, memoryTotal)
		}
		if value, ok := parseFloatOptional(record[7]); ok {
			metrics["temperature.celsius"] = value
		}
		if value, ok := parseFloatOptional(record[8]); ok {
			metrics["power.draw_watts"] = value
		}
		if value, ok := parseFloatOptional(record[9]); ok {
			metrics["power.limit_watts"] = value
		}
		resources = append(resources, extensions.Resource{
			ID: "nvidia.gpu:" + stableID, Type: "nvidia.gpu", Name: name, Status: "running",
			Attributes: rawMap(attributes), Metrics: metrics,
		})
	}
	if len(resources) == 0 && strings.TrimSpace(string(output)) != "" {
		return nil, fmt.Errorf("nvidia-smi returned no valid GPU records")
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].ID < resources[j].ID })
	return resources, nil
}

func unavailable(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	return value == "n/a" || value == "[n/a]" || value == "not supported"
}

func parseFloat(value string) float64 {
	number, _ := parseFloatOptional(value)
	return number
}

func parseFloatOptional(value string) (float64, bool) {
	if unavailable(value) || strings.TrimSpace(value) == "" {
		return 0, false
	}
	number, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return number, err == nil
}

func parseInt(value string) int {
	number, _ := strconv.Atoi(strings.TrimSpace(value))
	return number
}

func ratioPercent(used, total float64) float64 {
	if total <= 0 {
		return 0
	}
	return used / total * 100
}

func rawMap(values map[string]any) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		encoded, _ := json.Marshal(value)
		result[key] = encoded
	}
	return result
}
