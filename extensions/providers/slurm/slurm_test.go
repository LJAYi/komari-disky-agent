package slurm

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fixtureRunner struct {
	outputs map[string]string
	errors  map[string]error
}

func (r fixtureRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	key := name + " " + strings.Join(args, " ")
	return []byte(r.outputs[key]), r.errors[key]
}

func TestRejectsIncompleteParentReference(t *testing.T) {
	if _, err := New(Config{ParentResourceID: "proxmox.qemu:43"}); err == nil {
		t.Fatal("expected incomplete parent reference error")
	}
}

func TestCollectSlurmResources(t *testing.T) {
	runner := fixtureRunner{outputs: map[string]string{
		"sinfo --noheader -o %P|%a|%D|%T|%C|%G":           "gpu*|up|2|mix|32/32/0/64|gpu:4\ncpu|up|1|idle|0/32/0/32|(null)",
		"squeue --noheader -o %i|%j|%P|%u|%T|%M|%D|%R|%b": "123|train-llm|gpu|alice|RUNNING|1:00|1|node-a|gpu:2\n124|queued|gpu|bob|PENDING|0:00|1|Resources|gpu:1",
		"scontrol show node -o":                           "NodeName=a CfgTRES=cpu=32,gres/gpu=4 AllocTRES=cpu=8,gres/gpu=2",
		"systemctl is-active slurmctld":                   "active\n", "systemctl is-active slurmd": "active\n",
	}, errors: map[string]error{}}
	provider, _ := New(Config{
		Instance: "tju", Runner: runner,
		ParentProvider: "proxmox", ParentInstance: "site-b", ParentResourceID: "proxmox.qemu:43",
	})
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Resources) != 5 || len(payload.Relationships) != 4 {
		t.Fatalf("resources=%d relationships=%d", len(payload.Resources), len(payload.Relationships))
	}
	for _, resource := range payload.Resources {
		if resource.ID == "slurm.cluster:tju" {
			if resource.Metrics["jobs.running"] != 1 || resource.Metrics["jobs.pending"] != 1 || resource.Metrics["gpus.configured"] != 4 || resource.Metrics["gpus.allocated"] != 2 {
				t.Fatalf("cluster metrics=%v", resource.Metrics)
			}
			if string(resource.Attributes["parent_resource_id"]) != `"proxmox.qemu:43"` {
				t.Fatalf("parent_resource_id=%s", resource.Attributes["parent_resource_id"])
			}
			return
		}
	}
	t.Fatal("missing cluster")
}

func TestGPUAllocationSupportsTypedGRESWithoutDoubleCountingGeneric(t *testing.T) {
	if got := gpuTRESCount("cpu=64,gres/gpu=4,gres/gpu:rtx5090=4"); got != 4 {
		t.Fatalf("generic and typed GPU count = %d, want 4", got)
	}
	if got := gpuTRESCount("cpu=64,gres/gpu:rtx5090=2,gres/gpu:a100=2"); got != 4 {
		t.Fatalf("typed GPU count = %d, want 4", got)
	}
}

func TestPartitionAllocationParsers(t *testing.T) {
	allocated, idle, other, total := parseCPUAllocation("32/30/2/64")
	if allocated != 32 || idle != 30 || other != 2 || total != 64 {
		t.Fatalf("CPU allocation = %d/%d/%d/%d", allocated, idle, other, total)
	}
	if got := gresGPUCount("gpu:rtx5090:4(S:0-1),shard:8"); got != 4 {
		t.Fatalf("GRES GPU count = %d, want 4", got)
	}
}

func TestQueueFailureKeepsPartitionsAndMarksAvailability(t *testing.T) {
	runner := fixtureRunner{outputs: map[string]string{
		"sinfo --noheader -o %P|%a|%D|%T|%C|%G": "gpu*|up|1|idle|0/64/0/64|gpu:4",
	}, errors: map[string]error{
		"squeue --noheader -o %i|%j|%P|%u|%T|%M|%D|%R|%b": errors.New("controller unavailable"),
		"scontrol show node -o":                           errors.New("controller unavailable"),
	}}
	provider, _ := New(Config{Instance: "tju", Runner: runner})
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Resources) != 4 {
		t.Fatalf("resources = %d, want partition, cluster, and two diagnostics", len(payload.Resources))
	}
	diagnostics := 0
	for _, resource := range payload.Resources {
		if resource.Type == "provider.diagnostic" {
			diagnostics++
		}
		if resource.ID == "slurm.cluster:tju" {
			if string(resource.Attributes["queue_available"]) != "false" || string(resource.Attributes["gpu_allocation_available"]) != "false" {
				t.Fatalf("availability attributes = %v", resource.Attributes)
			}
		}
	}
	if diagnostics != 2 {
		t.Fatalf("diagnostics = %d, want 2", diagnostics)
	}
}

func TestUnavailableSlurmIsReported(t *testing.T) {
	provider, _ := New(Config{Runner: fixtureRunner{outputs: map[string]string{}, errors: map[string]error{"sinfo --noheader -o %P|%a|%D|%T|%C|%G": errors.New("missing")}}})
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Resources) != 1 || payload.Resources[0].Status != "unavailable" {
		t.Fatalf("payload=%+v", payload)
	}
}
