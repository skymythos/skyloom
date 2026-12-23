package sandbox

import (
	"fmt"
	"strconv"
	"strings"
)

// ConfirmedAllocation 从已冻结的 ResourceRequirements.Requests 解析记账数量。
// Limits 不参与分配水位。无法解析时失败，不能把未知数量记成 0。
func ConfirmedAllocation(resources ResourceRequirements) (cpuMillis, memoryMiB int64, err error) {
	cpuMillis, err = parseCPUMillis(resources.Requests["cpu"])
	if err != nil {
		return 0, 0, fmt.Errorf("confirmed cpu request: %w", err)
	}
	memoryMiB, err = parseMemoryMiB(resources.Requests["memory"])
	if err != nil {
		return 0, 0, fmt.Errorf("confirmed memory request: %w", err)
	}
	return cpuMillis, memoryMiB, nil
}

func parseCPUMillis(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("cpu request is empty")
	}
	if strings.HasSuffix(raw, "m") {
		value, err := strconv.ParseInt(strings.TrimSuffix(raw, "m"), 10, 64)
		if err != nil || value <= 0 {
			return 0, fmt.Errorf("cpu request %q is not a positive millicore quantity", raw)
		}
		return value, nil
	}
	value, err := parseDecimal(raw, 1000)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("cpu request %q is not a positive core quantity", raw)
	}
	return value, nil
}

func parseMemoryMiB(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	unit := int64(0)
	number := raw
	switch {
	case strings.HasSuffix(raw, "Mi"):
		unit, number = 1, strings.TrimSuffix(raw, "Mi")
	case strings.HasSuffix(raw, "Gi"):
		unit, number = 1024, strings.TrimSuffix(raw, "Gi")
	default:
		return 0, fmt.Errorf("memory request %q must use Mi or Gi", raw)
	}
	value, err := parseDecimal(number, unit)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("memory request %q is not a positive quantity", raw)
	}
	return value, nil
}

func parseDecimal(raw string, unit int64) (int64, error) {
	if raw == "" || strings.HasPrefix(raw, "-") || strings.HasPrefix(raw, "+") {
		return 0, fmt.Errorf("quantity %q is not a positive decimal", raw)
	}
	whole, frac, dotted := strings.Cut(raw, ".")
	if whole == "" || strings.Contains(frac, ".") {
		return 0, fmt.Errorf("quantity %q is not a decimal", raw)
	}
	wholeValue, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, err
	}
	if !dotted {
		return wholeValue * unit, nil
	}
	if frac == "" || len(frac) > 6 {
		return 0, fmt.Errorf("quantity %q has an unsupported fraction", raw)
	}
	fracValue, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, err
	}
	scale := int64(1)
	for range frac {
		scale *= 10
	}
	fraction := fracValue * unit
	if fraction%scale != 0 {
		return 0, fmt.Errorf("quantity %q is not an exact unit multiple", raw)
	}
	return wholeValue*unit + fraction/scale, nil
}
