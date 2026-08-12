package hardware

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectHwmonSensorsAndSummary(t *testing.T) {
	root := t.TempDir()
	chip := filepath.Join(root, "hwmon7")
	if err := os.Mkdir(chip, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"name": "k10temp", "temp1_label": "Tctl", "temp1_input": "67500", "temp1_max": "90000", "temp1_crit": "100000",
		"temp2_label": "bad-zero", "temp2_input": "0", "fan1_label": "CPU Fan", "fan1_input": "1200", "fan1_min": "500",
		"fan1_alarm": "0", "power1_label": "Package", "power1_input": "125000000", "power1_cap": "170000000",
		"in1_label": "Vcore", "in1_input": "1200", "curr1_input": "25000", "energy1_input": "3600000000",
		"pwm1": "128", "pwm1_enable": "2", "intrusion0_alarm": "1",
	}
	for name, value := range files {
		if err := os.WriteFile(filepath.Join(chip, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	provider, err := New(Config{Root: root, Instance: "host-a", DisableSystem: true})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resources := map[string]float64{}
	var hostMetrics map[string]float64
	var stableID string
	for _, resource := range payload.Resources {
		if resource.Type == "hardware.host" {
			hostMetrics = resource.Metrics
			continue
		}
		resources[rawString(resource.Attributes["kind"])]++
		if rawString(resource.Attributes["label"]) == "Tctl" {
			stableID = resource.ID
		}
	}
	if resources["temperature"] != 1 {
		t.Fatalf("temperature sensors = %v", resources["temperature"])
	}
	if resources["fan"] != 1 || resources["power"] != 1 || resources["voltage"] != 1 || resources["current"] != 1 || resources["energy"] != 1 || resources["pwm"] != 1 || resources["intrusion"] != 1 {
		t.Fatalf("sensor kinds = %#v", resources)
	}
	if hostMetrics["temperature.max_celsius"] != 67.5 || hostMetrics["temperature.cpu_package_celsius"] != 67.5 {
		t.Fatalf("temperature summary = %#v", hostMetrics)
	}
	if hostMetrics["fan.minimum_rpm"] != 1200 || hostMetrics["power.total_watts"] != 125 || hostMetrics["alarms.active"] != 1 {
		t.Fatalf("host summary = %#v", hostMetrics)
	}
	if stableID == "" {
		t.Fatal("missing stable temperature id")
	}
	payloadAgain, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, resource := range payloadAgain.Resources {
		if resource.ID == stableID {
			found = true
		}
	}
	if !found {
		t.Fatal("sensor id changed across collections")
	}
}

func TestExcludesGPUAndDriveTemperatureChips(t *testing.T) {
	root := t.TempDir()
	for index, name := range []string{"nvidia", "amdgpu", "drivetemp", "nvme"} {
		directory := filepath.Join(root, "hwmon"+string(rune('0'+index)))
		if err := os.Mkdir(directory, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "name"), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "temp1_input"), []byte("42000"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	provider, _ := New(Config{Root: root, DisableSystem: true})
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, resource := range payload.Resources {
		if resource.Type == "hardware.sensor" {
			count++
			t.Fatalf("unexpected duplicated GPU/storage sensor %s", resource.Attributes["chip"])
		}
	}
	if count != 0 {
		t.Fatalf("sensor count = %d", count)
	}
}

func TestThresholdsAndStoppedFanAffectHealthWithoutKernelAlarm(t *testing.T) {
	root := t.TempDir()
	chip := filepath.Join(root, "hwmon0")
	if err := os.Mkdir(chip, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"name": "k10temp", "temp1_label": "Tdie", "temp1_input": "95000", "temp1_max": "90000", "temp1_crit": "100000", "fan1_input": "0"} {
		if err := os.WriteFile(filepath.Join(chip, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	provider, _ := New(Config{Root: root, DisableSystem: true})
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{}
	var hostAlarms float64
	for _, resource := range payload.Resources {
		if resource.Type == "hardware.sensor" {
			statuses[rawString(resource.Attributes["kind"])] = resource.Status
		} else if resource.Type == "hardware.host" {
			hostAlarms = resource.Metrics["alarms.active"]
		}
	}
	if statuses["temperature"] != "warning" || statuses["fan"] != "warning" || hostAlarms != 2 {
		t.Fatalf("statuses=%v alarms=%v", statuses, hostAlarms)
	}
	if cpuTemperatureRank("Tdie") <= cpuTemperatureRank("Tctl") {
		t.Fatal("Tdie should outrank Tctl")
	}
}

func TestLinuxReliabilityAndEnergyCollection(t *testing.T) {
	sysRoot := t.TempDir()
	writeFixture := func(relative, value string) {
		path := filepath.Join(sysRoot, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture("class/powercap/intel-rapl:0/name", "package-0")
	writeFixture("class/powercap/intel-rapl:0/energy_uj", "123000000")
	writeFixture("devices/system/edac/mc/mc0/mc_name", "UMC0")
	writeFixture("devices/system/edac/mc/mc0/ce_count", "2")
	writeFixture("devices/system/edac/mc/mc0/ue_count", "0")
	writeFixture("devices/system/cpu/cpu0/cpufreq/scaling_cur_freq", "3200000")
	writeFixture("devices/system/cpu/cpu0/thermal_throttle/package_throttle_count", "1")
	writeFixture("bus/pci/devices/0000:01:00.0/aer_dev_correctable", "Receiver Error 3\n")
	writeFixture("bus/pci/devices/0000:01:00.0/aer_dev_fatal", "Surprise Down Error 0\n")
	writeFixture("class/watchdog/watchdog0/identity", "sp5100_tco")
	writeFixture("class/watchdog/watchdog0/status", "0x8000")
	writeFixture("class/watchdog/watchdog0/bootstatus", "0x0")
	hwmon := filepath.Join(sysRoot, "class/hwmon")
	if err := os.MkdirAll(hwmon, 0o755); err != nil {
		t.Fatal(err)
	}
	provider, _ := New(Config{Root: hwmon, SysRoot: sysRoot, Instance: "pve", ParentProvider: "proxmox",
		ParentInstance: "site-a", ParentResourceID: "proxmox.node:pve"})
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	var hostStatus string
	for _, resource := range payload.Resources {
		if resource.Type == "hardware.host" {
			hostStatus = resource.Status
			if rawString(resource.Attributes["parent_resource_id"]) != "proxmox.node:pve" {
				t.Fatalf("missing PVE parent: %#v", resource.Attributes)
			}
			continue
		}
		kinds[rawString(resource.Attributes["kind"])] = resource.Status
	}
	if kinds["energy"] != "healthy" || kinds["edac"] != "warning" || kinds["thermal-throttle"] != "warning" ||
		kinds["pcie-aer"] != "warning" || kinds["watchdog"] != "healthy" || kinds["cpu-frequency"] != "healthy" {
		t.Fatalf("reliability statuses = %#v", kinds)
	}
	if hostStatus != "warning" {
		t.Fatalf("host status = %s", hostStatus)
	}
}

func TestDeduplicatesCPURepresentativeTemperatures(t *testing.T) {
	root := t.TempDir()
	chip := filepath.Join(root, "hwmon0")
	if err := os.Mkdir(chip, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"name": "k10temp", "temp1_label": "Tctl", "temp1_input": "70000",
		"temp2_label": "Tdie", "temp2_input": "65000", "temp3_label": "Core 0", "temp3_input": "60000",
		"temp4_label": "Core 0", "temp4_input": "60000"} {
		if err := os.WriteFile(filepath.Join(chip, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	provider, _ := New(Config{Root: root, DisableSystem: true})
	payload, err := provider.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{}
	for _, resource := range payload.Resources {
		if resource.Type == "hardware.sensor" {
			labels = append(labels, rawString(resource.Attributes["label"]))
		}
	}
	if strings.Join(labels, ",") != "Tdie,Core 0" && strings.Join(labels, ",") != "Core 0,Tdie" {
		t.Fatalf("deduplicated labels = %v", labels)
	}
}
