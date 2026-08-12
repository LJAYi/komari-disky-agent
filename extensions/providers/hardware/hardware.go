// Package hardware discovers read-only Linux hwmon sensors. It never writes
// PWM or any other sysfs control file.
package hardware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/komari-monitor/komari-agent/extensions"
)

var sensorFilePattern = regexp.MustCompile(`^(temp|fan|power|in|curr|energy|pwm|humidity|intrusion)([0-9]+)(?:_(.+))?$`)

type Config struct {
	Instance         string
	TTLSeconds       uint32
	Root             string
	SysRoot          string
	DisableSystem    bool
	ParentProvider   string
	ParentInstance   string
	ParentResourceID string
}

type Provider struct{ config Config }

func New(config Config) (*Provider, error) {
	if config.Instance == "" {
		config.Instance = "local"
	}
	if config.TTLSeconds == 0 {
		config.TTLSeconds = 90
	}
	if config.Root == "" {
		config.Root = "/sys/class/hwmon"
	}
	if config.SysRoot == "" {
		config.SysRoot = "/sys"
	}
	return &Provider{config: config}, nil
}

func (p *Provider) Descriptor() extensions.Descriptor {
	return extensions.Descriptor{Name: "hardware", Instance: p.config.Instance, TTLSeconds: p.config.TTLSeconds,
		Capabilities: []string{"hardware.host", "hardware.sensor", "hardware.reliability", "hardware.hwmon", "hardware.rapl",
			"hardware.edac", "hardware.cpu_thermal", "hardware.pcie_aer", "hardware.watchdog"}}
}

type sensorFiles struct {
	kind   string
	index  string
	fields map[string]string
}

type summary struct {
	temperatureMax float64
	cpuPackage     float64
	cpuRank        int
	fanMinimum     float64
	powerTotal     float64
	alarms         int
	warnings       int
	criticals      int
	sensors        int
	hasTemperature bool
	hasFan         bool
}

func (p *Provider) Collect(ctx context.Context) (extensions.Payload, error) {
	entries, err := os.ReadDir(p.config.Root)
	if err != nil {
		return extensions.Payload{}, fmt.Errorf("read hwmon root: %w", err)
	}
	resources := make([]extensions.Resource, 0, 32)
	relationships := make([]extensions.Relationship, 0, 32)
	hostID := "hardware.host:" + stableComponent(p.config.Instance)
	var totals summary
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return extensions.Payload{}, err
		}
		if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		directory := filepath.Join(p.config.Root, entry.Name())
		chip := readText(filepath.Join(directory, "name"))
		if chip == "" || excludedChip(chip) {
			continue
		}
		devicePath := stableDevicePath(directory)
		sensors, err := readSensorFiles(directory)
		if err != nil {
			continue
		}
		bases := make([]string, 0, len(sensors))
		for base := range sensors {
			bases = append(bases, base)
		}
		sort.Strings(bases)
		chipResources := make([]extensions.Resource, 0, len(bases))
		for _, base := range bases {
			resource, ok := buildSensor(chip, devicePath, base, sensors[base])
			if !ok {
				continue
			}
			chipResources = append(chipResources, resource)
		}
		for _, resource := range dedupeSensors(chipResources) {
			resources = append(resources, resource)
			relationships = append(relationships, extensions.Relationship{Source: hostID, Target: resource.ID, Type: "contains"})
			accumulate(&totals, resource)
		}
	}
	if !p.config.DisableSystem {
		for _, resource := range collectLinuxHardware(ctx, p.config.SysRoot) {
			resources = append(resources, resource)
			relationships = append(relationships, extensions.Relationship{Source: hostID, Target: resource.ID, Type: "contains"})
			accumulate(&totals, resource)
		}
	}
	hostMetrics := map[string]float64{"sensors.available": float64(totals.sensors), "alarms.active": float64(totals.alarms),
		"alerts.warning": float64(totals.warnings), "alerts.critical": float64(totals.criticals)}
	if totals.hasTemperature {
		hostMetrics["temperature.max_celsius"] = totals.temperatureMax
	}
	if totals.cpuRank > 0 {
		hostMetrics["temperature.cpu_package_celsius"] = totals.cpuPackage
	}
	if totals.hasFan {
		hostMetrics["fan.minimum_rpm"] = totals.fanMinimum
	}
	if totals.powerTotal > 0 {
		hostMetrics["power.total_watts"] = totals.powerTotal
	}
	hostStatus := "healthy"
	if totals.criticals > 0 {
		hostStatus = "critical"
	} else if totals.warnings > 0 {
		hostStatus = "warning"
	}
	hostAttributes := map[string]any{"source": "linux_hardware", "read_only": true}
	if p.config.ParentResourceID != "" {
		hostAttributes["parent_provider"] = p.config.ParentProvider
		hostAttributes["parent_provider_instance"] = p.config.ParentInstance
		hostAttributes["parent_resource_id"] = p.config.ParentResourceID
	}
	resources = append(resources, extensions.Resource{ID: hostID, Type: "hardware.host", Name: p.config.Instance,
		Status: hostStatus, Attributes: rawMap(hostAttributes), Metrics: hostMetrics})
	sort.Slice(resources, func(i, j int) bool { return resources[i].ID < resources[j].ID })
	sort.Slice(relationships, func(i, j int) bool { return relationships[i].Target < relationships[j].Target })
	return extensions.Payload{Resources: resources, Relationships: relationships}, nil
}

func readSensorFiles(directory string) (map[string]sensorFiles, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	result := make(map[string]sensorFiles)
	for _, entry := range entries {
		matches := sensorFilePattern.FindStringSubmatch(entry.Name())
		if len(matches) == 0 {
			continue
		}
		kind := normalizeKind(matches[1])
		base := matches[1] + matches[2]
		field := matches[3]
		if field == "" && matches[1] == "pwm" {
			field = "input"
		}
		if field == "" {
			continue
		}
		current := result[base]
		if current.fields == nil {
			current = sensorFiles{kind: kind, index: matches[2], fields: make(map[string]string)}
		}
		current.fields[field] = filepath.Join(directory, entry.Name())
		result[base] = current
	}
	return result, nil
}

func buildSensor(chip, devicePath, base string, files sensorFiles) (extensions.Resource, bool) {
	label := readText(files.fields["label"])
	if label == "" {
		label = base
	}
	metrics := make(map[string]float64)
	primary, hasPrimary := sensorPrimary(files.kind, files.fields)
	if hasPrimary {
		metrics["value"] = primary
	}
	for field, metric := range thresholdMetrics(files.kind) {
		if value, ok := readScaled(files.fields[field], files.kind, field); ok {
			metrics[metric] = value
		}
	}
	alarm, fault := false, false
	for field, path := range files.fields {
		if field == "alarm" || strings.HasSuffix(field, "_alarm") {
			if readFlag(path) {
				alarm = true
				metrics["alarm."+strings.TrimSuffix(field, "_alarm")+".active"] = 1
			}
		}
		if field == "fault" || strings.HasSuffix(field, "_fault") {
			if readFlag(path) {
				fault = true
				metrics["fault."+strings.TrimSuffix(field, "_fault")+".active"] = 1
			}
		}
	}
	if alarm {
		metrics["alarm.active"] = 1
	}
	if fault {
		metrics["fault.active"] = 1
	}
	if files.kind == "fan" && hasPrimary && primary == 0 {
		metrics["fan.stopped"] = 1
	}
	if files.kind == "pwm" {
		if raw, ok := readNumber(files.fields["input"]); ok && raw >= 0 && raw <= 255 {
			metrics["pwm.raw"] = raw
			metrics["pwm.percent"] = raw / 255 * 100
			hasPrimary = true
		}
		if mode, ok := readNumber(files.fields["enable"]); ok {
			metrics["pwm.control_mode"] = mode
		}
	}
	if !hasPrimary && !alarm && !fault {
		return extensions.Resource{}, false
	}
	status := "healthy"
	if files.kind == "intrusion" && alarm {
		status = "warning"
	} else if alarm || fault {
		status = "critical"
	} else if files.kind == "temperature" && hasPrimary && metrics["critical"] != 0 && primary >= metrics["critical"] {
		status = "critical"
	} else if files.kind == "temperature" && hasPrimary && metrics["warning"] != 0 && primary >= metrics["warning"] {
		status = "warning"
	} else if files.kind == "power" && hasPrimary && metrics["power.limit_watts"] > 0 && primary > metrics["power.limit_watts"] {
		status = "warning"
	} else if files.kind == "fan" && metrics["fan.stopped"] > 0 {
		status = "warning"
	}
	identity := strings.Join([]string{devicePath, chip, files.kind, label}, "\x00")
	hash := sha256.Sum256([]byte(identity))
	id := "hardware.sensor:" + hex.EncodeToString(hash[:16])
	attributes := map[string]any{"kind": files.kind, "category": sensorCategory(files.kind, label), "chip": chip, "label": label, "sensor": base,
		"device_path": devicePath, "alarm": alarm, "fault": fault, "read_only": true}
	return extensions.Resource{ID: id, Type: "hardware.sensor", Name: label, Status: status, Attributes: rawMap(attributes), Metrics: metrics}, true
}

func sensorPrimary(kind string, fields map[string]string) (float64, bool) {
	field := "input"
	if kind == "power" && fields[field] == "" {
		field = "average"
	}
	value, ok := readScaled(fields[field], kind, field)
	if !ok {
		return 0, false
	}
	return value, true
}

func thresholdMetrics(kind string) map[string]string {
	switch kind {
	case "temperature":
		return map[string]string{"max": "warning", "crit": "critical", "min": "minimum"}
	case "fan":
		return map[string]string{"min": "fan.minimum_rpm", "max": "fan.maximum_rpm"}
	case "power":
		return map[string]string{"average": "power.average_watts", "cap": "power.limit_watts", "max": "power.maximum_watts"}
	case "voltage":
		return map[string]string{"min": "voltage.minimum_volts", "max": "voltage.maximum_volts"}
	case "current":
		return map[string]string{"max": "current.maximum_amperes"}
	default:
		return map[string]string{}
	}
}

func readScaled(path, kind, field string) (float64, bool) {
	value, ok := readNumber(path)
	if !ok {
		return 0, false
	}
	switch kind {
	case "temperature":
		value /= 1000
		if value == 0 || value <= -200 || value > 300 || (field != "input" && math.Abs(value) > 250) {
			return 0, false
		}
	case "power", "energy":
		value /= 1_000_000
	case "voltage", "current", "humidity":
		value /= 1000
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, true
}

func readNumber(path string) (float64, bool) {
	if path == "" {
		return 0, false
	}
	value, err := strconv.ParseFloat(readText(path), 64)
	return value, err == nil
}

func readFlag(path string) bool {
	value, ok := readNumber(path)
	return ok && value != 0
}

func readText(path string) string {
	if path == "" {
		return ""
	}
	value, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(value))
}

func stableDevicePath(directory string) string {
	if resolved, err := filepath.EvalSymlinks(filepath.Join(directory, "device")); err == nil {
		return resolved
	}
	if resolved, err := filepath.EvalSymlinks(directory); err == nil {
		parent := filepath.Dir(resolved)
		if filepath.Base(parent) == "hwmon" {
			return filepath.Dir(parent)
		}
		return resolved
	}
	return directory
}

func excludedChip(chip string) bool {
	chip = strings.ToLower(chip)
	return strings.Contains(chip, "nvidia") || strings.Contains(chip, "amdgpu") || strings.Contains(chip, "nouveau") || strings.Contains(chip, "drivetemp") || strings.Contains(chip, "nvme")
}

func normalizeKind(kind string) string {
	switch kind {
	case "temp":
		return "temperature"
	case "in":
		return "voltage"
	case "curr":
		return "current"
	default:
		return kind
	}
}

func accumulate(total *summary, resource extensions.Resource) {
	total.sensors++
	switch resource.Status {
	case "critical", "failed":
		total.alarms++
		total.criticals++
	case "warning", "stopped":
		total.alarms++
		total.warnings++
	}
	kind := rawString(resource.Attributes["kind"])
	value, ok := resource.Metrics["value"]
	switch kind {
	case "temperature":
		if ok && (!total.hasTemperature || value > total.temperatureMax) {
			total.temperatureMax, total.hasTemperature = value, true
		}
		rank := cpuTemperatureRank(rawString(resource.Attributes["label"]))
		if ok && (rank > total.cpuRank || rank == total.cpuRank && value > total.cpuPackage) {
			total.cpuRank, total.cpuPackage = rank, value
		}
	case "fan":
		if ok && (!total.hasFan || value < total.fanMinimum) {
			total.fanMinimum, total.hasFan = value, true
		}
	case "power":
		if ok && value > 0 {
			total.powerTotal += value
		}
	}
}

func dedupeSensors(resources []extensions.Resource) []extensions.Resource {
	selected := make(map[string]extensions.Resource)
	order := make([]string, 0, len(resources))
	for _, resource := range resources {
		kind := rawString(resource.Attributes["kind"])
		label := strings.ToLower(strings.TrimSpace(rawString(resource.Attributes["label"])))
		key := kind + "\x00" + label
		if kind == "temperature" && cpuTemperatureRank(label) > 0 && !strings.Contains(label, "core") && !strings.Contains(label, "ccd") {
			key = "temperature\x00cpu-representative"
		}
		current, exists := selected[key]
		if !exists {
			order = append(order, key)
			selected[key] = resource
			continue
		}
		if kind == "temperature" && cpuTemperatureRank(label) > cpuTemperatureRank(rawString(current.Attributes["label"])) {
			selected[key] = resource
		}
	}
	result := make([]extensions.Resource, 0, len(order))
	for _, key := range order {
		result = append(result, selected[key])
	}
	return result
}

func sensorCategory(kind, label string) string {
	label = strings.ToLower(label)
	switch kind {
	case "temperature":
		switch {
		case strings.Contains(label, "dimm") || strings.Contains(label, "memory"):
			return "thermal.memory"
		case strings.Contains(label, "vrm") || strings.Contains(label, "board") || strings.Contains(label, "pch") || strings.Contains(label, "chipset"):
			return "thermal.board"
		case strings.Contains(label, "nic") || strings.Contains(label, "pcie"):
			return "thermal.io"
		default:
			return "thermal.cpu"
		}
	case "fan", "pwm":
		if strings.Contains(label, "pump") {
			return "cooling.pump"
		}
		return "cooling." + kind
	case "power", "energy", "voltage", "current":
		return "power." + kind
	case "intrusion", "humidity":
		return "chassis." + kind
	default:
		return kind
	}
}

func cpuTemperatureRank(label string) int {
	label = strings.ToLower(label)
	for index, token := range []string{"package", "tdie", "tctl", "cpu"} {
		if strings.Contains(label, token) {
			return 4 - index
		}
	}
	return 0
}

func stableComponent(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "local"
	}
	return value
}

func rawString(value json.RawMessage) string {
	var result string
	_ = json.Unmarshal(value, &result)
	return result
}

func rawMap(values map[string]any) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		encoded, _ := json.Marshal(value)
		result[key] = encoded
	}
	return result
}
