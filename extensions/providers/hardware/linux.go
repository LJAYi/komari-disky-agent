package hardware

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/komari-monitor/komari-agent/extensions"
)

func collectLinuxHardware(ctx context.Context, sysRoot string) []extensions.Resource {
	resources := make([]extensions.Resource, 0)
	collectors := []func(context.Context, string) []extensions.Resource{
		collectRAPL, collectEDAC, collectCPUState, collectPCIeAER, collectWatchdogs,
	}
	for _, collect := range collectors {
		if ctx.Err() != nil {
			break
		}
		resources = append(resources, collect(ctx, sysRoot)...)
	}
	return resources
}

func collectRAPL(ctx context.Context, sysRoot string) []extensions.Resource {
	paths, _ := filepath.Glob(filepath.Join(sysRoot, "class/powercap/intel-rapl:*"))
	resources := make([]extensions.Resource, 0, len(paths))
	for _, path := range paths {
		if ctx.Err() != nil || strings.Contains(filepath.Base(path), ":") && strings.Count(filepath.Base(path), ":") > 1 {
			continue
		}
		energyMicrojoules, ok := readNumber(filepath.Join(path, "energy_uj"))
		if !ok || energyMicrojoules < 0 {
			continue
		}
		name := firstNonEmpty(readText(filepath.Join(path, "name")), filepath.Base(path))
		metrics := map[string]float64{"value": energyMicrojoules / 1_000_000, "energy.joules": energyMicrojoules / 1_000_000}
		if maximum, ok := readNumber(filepath.Join(path, "max_energy_range_uj")); ok && maximum > 0 {
			metrics["energy.maximum_joules"] = maximum / 1_000_000
		}
		resources = append(resources, extensions.Resource{ID: hardwareID("rapl", path, name), Type: "hardware.sensor", Name: name,
			Status: "healthy", Attributes: rawMap(map[string]any{"kind": "energy", "category": "power.energy", "source": "linux_rapl",
				"label": name, "device_path": path, "read_only": true}), Metrics: metrics})
	}
	return resources
}

func collectEDAC(ctx context.Context, sysRoot string) []extensions.Resource {
	paths, _ := filepath.Glob(filepath.Join(sysRoot, "devices/system/edac/mc/mc[0-9]*"))
	resources := make([]extensions.Resource, 0, len(paths))
	for _, path := range paths {
		if ctx.Err() != nil {
			break
		}
		correctable, hasCE := readNumber(filepath.Join(path, "ce_count"))
		uncorrectable, hasUE := readNumber(filepath.Join(path, "ue_count"))
		if !hasCE && !hasUE {
			continue
		}
		status := "healthy"
		if uncorrectable > 0 {
			status = "critical"
		} else if correctable > 0 {
			status = "warning"
		}
		name := firstNonEmpty(readText(filepath.Join(path, "mc_name")), filepath.Base(path))
		resources = append(resources, reliabilityResource("edac", path, name, status,
			map[string]any{"category": "reliability.ecc", "controller": filepath.Base(path)},
			map[string]float64{"ecc.correctable_errors": correctable, "ecc.uncorrectable_errors": uncorrectable}))
	}
	return resources
}

func collectCPUState(ctx context.Context, sysRoot string) []extensions.Resource {
	resources := make([]extensions.Resource, 0, 2)
	frequencyPaths, _ := filepath.Glob(filepath.Join(sysRoot, "devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq"))
	var total, minimum, maximum float64
	count := 0
	for _, path := range frequencyPaths {
		if ctx.Err() != nil {
			break
		}
		value, ok := readNumber(path)
		if !ok || value <= 0 {
			continue
		}
		value /= 1000
		if count == 0 || value < minimum {
			minimum = value
		}
		if value > maximum {
			maximum = value
		}
		total += value
		count++
	}
	if count > 0 {
		resources = append(resources, reliabilityResource("cpu-frequency", sysRoot, "CPU frequency", "healthy",
			map[string]any{"category": "reliability.cpu_frequency", "cpus_sampled": count},
			map[string]float64{"cpu.frequency.average_mhz": total / float64(count), "cpu.frequency.minimum_mhz": minimum, "cpu.frequency.maximum_mhz": maximum}))
	}
	packagePaths, _ := filepath.Glob(filepath.Join(sysRoot, "devices/system/cpu/cpu[0-9]*/thermal_throttle/package_throttle_count"))
	corePaths, _ := filepath.Glob(filepath.Join(sysRoot, "devices/system/cpu/cpu[0-9]*/thermal_throttle/core_throttle_count"))
	packageCount := maximumCounter(packagePaths)
	coreCount := maximumCounter(corePaths)
	if len(packagePaths)+len(corePaths) > 0 {
		status := "healthy"
		if packageCount > 0 || coreCount > 0 {
			status = "warning"
		}
		resources = append(resources, reliabilityResource("thermal-throttle", sysRoot, "CPU thermal throttling", status,
			map[string]any{"category": "reliability.thermal_throttling"}, map[string]float64{
				"cpu.throttle.package_events": packageCount, "cpu.throttle.core_events": coreCount}))
	}
	return resources
}

func collectPCIeAER(ctx context.Context, sysRoot string) []extensions.Resource {
	devices, _ := filepath.Glob(filepath.Join(sysRoot, "bus/pci/devices/*"))
	var correctable, nonfatal, fatal float64
	available := false
	affected := make([]string, 0)
	for _, device := range devices {
		if ctx.Err() != nil {
			break
		}
		deviceCorrectable, hasCorrectable := sumAER(filepath.Join(device, "aer_dev_correctable"))
		deviceNonfatal, hasNonfatal := sumAER(filepath.Join(device, "aer_dev_nonfatal"))
		deviceFatal, hasFatal := sumAER(filepath.Join(device, "aer_dev_fatal"))
		if !hasCorrectable && !hasNonfatal && !hasFatal {
			continue
		}
		available = true
		correctable += deviceCorrectable
		nonfatal += deviceNonfatal
		fatal += deviceFatal
		if deviceCorrectable > 0 || deviceNonfatal > 0 || deviceFatal > 0 {
			affected = append(affected, filepath.Base(device))
		}
	}
	if !available {
		return nil
	}
	status := "healthy"
	if nonfatal > 0 || fatal > 0 {
		status = "critical"
	} else if correctable > 0 {
		status = "warning"
	}
	return []extensions.Resource{reliabilityResource("pcie-aer", filepath.Join(sysRoot, "bus/pci/devices"), "PCIe AER", status,
		map[string]any{"category": "reliability.pcie", "affected_devices": affected, "devices_scanned": len(devices)}, map[string]float64{
			"pcie.correctable_errors": correctable, "pcie.uncorrectable_errors": nonfatal, "pcie.fatal_errors": fatal})}
}

func collectWatchdogs(ctx context.Context, sysRoot string) []extensions.Resource {
	paths, _ := filepath.Glob(filepath.Join(sysRoot, "class/watchdog/watchdog[0-9]*"))
	resources := make([]extensions.Resource, 0, len(paths))
	for _, path := range paths {
		if ctx.Err() != nil {
			break
		}
		statusValue, hasStatus := readInteger(filepath.Join(path, "status"))
		bootStatus, hasBoot := readInteger(filepath.Join(path, "bootstatus"))
		if !hasStatus && !hasBoot && readText(filepath.Join(path, "identity")) == "" {
			continue
		}
		status := "healthy"
		// The upper WDIOF bits describe supported/control states such as
		// KEEPALIVEPING (0x8000); they are not hardware failures. Only the
		// low fault bits (thermal, fan, external input, power, or reset)
		// should affect health.
		if watchdogFaultFlags(statusValue) || watchdogFaultFlags(bootStatus) {
			status = "warning"
		}
		identity := firstNonEmpty(readText(filepath.Join(path, "identity")), filepath.Base(path))
		resources = append(resources, reliabilityResource("watchdog", path, identity, status,
			map[string]any{"category": "reliability.watchdog", "state": readText(filepath.Join(path, "state")),
				"nowayout": readText(filepath.Join(path, "nowayout"))}, map[string]float64{
				"watchdog.status_flags": float64(statusValue), "watchdog.boot_status_flags": float64(bootStatus)}))
	}
	return resources
}

func watchdogFaultFlags(value int64) bool {
	return value&0x7f != 0
}

func reliabilityResource(kind, path, name, status string, attributes map[string]any, metrics map[string]float64) extensions.Resource {
	attributes["kind"] = kind
	attributes["source"] = "linux_sysfs"
	attributes["device_path"] = path
	attributes["read_only"] = true
	return extensions.Resource{ID: hardwareID(kind, path, name), Type: "hardware.reliability", Name: name, Status: status,
		Attributes: rawMap(attributes), Metrics: metrics}
}

func hardwareID(parts ...string) string {
	hash := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "hardware." + stableKind(parts[0]) + ":" + hex.EncodeToString(hash[:16])
}

func stableKind(value string) string {
	return strings.NewReplacer("_", "-", ".", "-").Replace(value)
}

func maximumCounter(paths []string) float64 {
	maximum := float64(0)
	for _, path := range paths {
		if value, ok := readNumber(path); ok && value > maximum {
			maximum = value
		}
	}
	return maximum
}

func sumAER(path string) (float64, bool) {
	file, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer file.Close()
	total := float64(0)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		value, err := strconv.ParseFloat(strings.Trim(fields[len(fields)-1], "[]"), 64)
		if err == nil {
			total += value
		}
	}
	return total, scanner.Err() == nil
}

func readInteger(path string) (int64, bool) {
	value := strings.TrimSpace(readText(path))
	if value == "" {
		return 0, false
	}
	parsed, err := strconv.ParseInt(value, 0, 64)
	return parsed, err == nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
