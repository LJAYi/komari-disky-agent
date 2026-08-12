// Package slurm discovers local Slurm partitions, jobs, and GPU allocation.
// It intentionally leaves host and GPU device metrics to Komari's standard
// Agent collectors.
package slurm

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/komari-monitor/komari-agent/extensions"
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
		return nil, fmt.Errorf("Slurm parent_provider, parent_instance, and parent_resource_id must be configured together")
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
	return extensions.Descriptor{Name: "slurm", Instance: p.config.Instance, TTLSeconds: p.config.TTLSeconds,
		Capabilities: []string{"slurm.cluster", "slurm.partition", "slurm.job", "slurm.gpu_allocation"}}
}

func (p *Provider) Collect(ctx context.Context) (extensions.Payload, error) {
	clusterID := "slurm.cluster:" + p.config.Instance
	resources := []extensions.Resource{}
	relationships := []extensions.Relationship{}
	sinfo, err := p.runner.Run(ctx, "sinfo", "--noheader", "-o", "%P|%a|%D|%T|%C|%G")
	if err != nil || strings.TrimSpace(string(sinfo)) == "" {
		resources = append(resources, extensions.Resource{ID: clusterID, Type: "slurm.cluster", Name: p.config.Instance, Status: "unavailable",
			Attributes: p.clusterAttributes(nil)})
		return extensions.Payload{Resources: resources, Relationships: relationships}, nil
	}
	for _, line := range lines(sinfo) {
		fields := strings.SplitN(line, "|", 6)
		if len(fields) != 6 {
			continue
		}
		name := strings.TrimSuffix(strings.TrimSpace(fields[0]), "*")
		if name == "" {
			continue
		}
		cpuAllocated, cpuIdle, cpuOther, cpuTotal := parseCPUAllocation(fields[4])
		id := "slurm.partition:" + name
		resources = append(resources, extensions.Resource{ID: id, Type: "slurm.partition", Name: name, Status: strings.ToLower(strings.TrimSpace(fields[3])),
			Attributes: rawMap(map[string]any{"availability": strings.TrimSpace(fields[1]), "nodes": parseInt(fields[2]), "cpu_allocation": strings.TrimSpace(fields[4]), "gres": strings.TrimSpace(fields[5])}),
			Metrics: map[string]float64{"nodes.total": float64(parseInt(fields[2])), "cpus.allocated": float64(cpuAllocated),
				"cpus.idle": float64(cpuIdle), "cpus.other": float64(cpuOther), "cpus.total": float64(cpuTotal),
				"gpus.configured": float64(gresGPUCount(fields[5]))}})
		relationships = append(relationships, extensions.Relationship{Source: clusterID, Target: id, Type: "contains"})
	}
	jobsRunning, jobsPending, jobsOther := 0, 0, 0
	queueAvailable := false
	if queue, queueErr := p.runner.Run(ctx, "squeue", "--noheader", "-o", "%i|%j|%P|%u|%T|%M|%D|%R|%b"); queueErr == nil {
		queueAvailable = true
		for _, line := range lines(queue) {
			fields := strings.SplitN(line, "|", 9)
			if len(fields) != 9 {
				continue
			}
			jobID := strings.TrimSpace(fields[0])
			if jobID == "" {
				continue
			}
			state := strings.ToUpper(strings.TrimSpace(fields[4]))
			switch state {
			case "RUNNING":
				jobsRunning++
			case "PENDING":
				jobsPending++
			default:
				jobsOther++
			}
			id := "slurm.job:" + jobID
			resources = append(resources, extensions.Resource{ID: id, Type: "slurm.job", Name: firstNonEmpty(strings.TrimSpace(fields[1]), jobID), Status: strings.ToLower(state), Attributes: rawMap(map[string]any{
				"job_id": jobID, "partition": strings.TrimSpace(fields[2]), "user": strings.TrimSpace(fields[3]),
				"elapsed": strings.TrimSpace(fields[5]), "nodes": parseInt(fields[6]), "reason": strings.TrimSpace(fields[7]), "gres": strings.TrimSpace(fields[8])})})
			relationships = append(relationships, extensions.Relationship{Source: clusterID, Target: id, Type: "contains"})
		}
	} else {
		resources = append(resources, slurmDiagnostic("queue", queueErr))
	}
	configured, allocated, allocationErr := p.gpuAllocation(ctx)
	allocationAvailable := allocationErr == nil
	if allocationErr != nil {
		resources = append(resources, slurmDiagnostic("gpu-allocation", allocationErr))
	}
	controllerUp := p.serviceActive(ctx, "slurmctld")
	nodeDaemonUp := p.serviceActive(ctx, "slurmd")
	clusterMetrics := map[string]float64{}
	if queueAvailable {
		clusterMetrics["jobs.running"] = float64(jobsRunning)
		clusterMetrics["jobs.pending"] = float64(jobsPending)
		clusterMetrics["jobs.other"] = float64(jobsOther)
	}
	if allocationAvailable {
		clusterMetrics["gpus.configured"] = float64(configured)
		clusterMetrics["gpus.allocated"] = float64(allocated)
	}
	resources = append(resources, extensions.Resource{ID: clusterID, Type: "slurm.cluster", Name: p.config.Instance, Status: "active",
		Attributes: p.clusterAttributes(map[string]any{"controller_up": controllerUp, "node_daemon_up": nodeDaemonUp,
			"queue_available": queueAvailable, "gpu_allocation_available": allocationAvailable}), Metrics: clusterMetrics})
	sort.Slice(resources, func(i, j int) bool { return resources[i].ID < resources[j].ID })
	sort.Slice(relationships, func(i, j int) bool { return relationships[i].Target < relationships[j].Target })
	return extensions.Payload{Resources: resources, Relationships: relationships}, nil
}

func (p *Provider) clusterAttributes(values map[string]any) map[string]json.RawMessage {
	if values == nil {
		values = make(map[string]any)
	}
	if p.config.ParentResourceID != "" {
		values["parent_resource_id"] = p.config.ParentResourceID
		values["parent_provider"] = p.config.ParentProvider
		values["parent_provider_instance"] = p.config.ParentInstance
	}
	return rawMap(values)
}

var configuredTRES = regexp.MustCompile(`(?:^|\s)CfgTRES=(\S+)`)
var allocatedTRES = regexp.MustCompile(`(?:^|\s)AllocTRES=(\S+)`)

func (p *Provider) gpuAllocation(ctx context.Context) (int, int, error) {
	output, err := p.runner.Run(ctx, "scontrol", "show", "node", "-o")
	if err != nil {
		return 0, 0, err
	}
	configured, allocated := 0, 0
	for _, line := range lines(output) {
		if m := configuredTRES.FindStringSubmatch(line); len(m) == 2 {
			configured += gpuTRESCount(m[1])
		}
		if m := allocatedTRES.FindStringSubmatch(line); len(m) == 2 {
			allocated += gpuTRESCount(m[1])
		}
	}
	return configured, allocated, nil
}

func slurmDiagnostic(operation string, err error) extensions.Resource {
	message := "unknown collection error"
	if err != nil {
		message = err.Error()
	}
	return extensions.Resource{ID: "provider.diagnostic:slurm:" + operation, Type: "provider.diagnostic", Name: "Slurm " + operation,
		Status: "warning", Attributes: rawMap(map[string]any{"provider": "slurm", "operation": operation, "message": message})}
}

func gpuTRESCount(tres string) int {
	typed := 0
	for _, item := range strings.Split(tres, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(item), "=")
		if !ok {
			continue
		}
		switch {
		case key == "gres/gpu":
			return parseInt(value)
		case strings.HasPrefix(key, "gres/gpu:"):
			typed += parseInt(value)
		}
	}
	return typed
}

func gresGPUCount(gres string) int {
	total := 0
	for _, item := range strings.Split(gres, ",") {
		item = strings.SplitN(item, "(", 2)[0]
		parts := strings.Split(strings.TrimSpace(item), ":")
		if len(parts) < 2 || parts[0] != "gpu" {
			continue
		}
		total += parseInt(parts[len(parts)-1])
	}
	return total
}

func parseCPUAllocation(value string) (allocated, idle, other, total int) {
	parts := strings.Split(value, "/")
	if len(parts) != 4 {
		return 0, 0, 0, 0
	}
	return parseInt(parts[0]), parseInt(parts[1]), parseInt(parts[2]), parseInt(parts[3])
}
func (p *Provider) serviceActive(ctx context.Context, name string) bool {
	output, err := p.runner.Run(ctx, "systemctl", "is-active", name)
	return err == nil && strings.TrimSpace(string(output)) == "active"
}
func lines(output []byte) []string {
	var result []string
	for _, line := range strings.Split(string(output), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			result = append(result, line)
		}
	}
	return result
}
func parseInt(value string) int { number, _ := strconv.Atoi(strings.TrimSpace(value)); return number }
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
func rawMap(values map[string]any) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		encoded, _ := json.Marshal(value)
		result[key] = encoded
	}
	return result
}
