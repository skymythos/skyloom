package mcpassetpolicy

import "maps"

func Restrict(base, override string) string {
	result := "allow"
	for _, value := range []string{base, override} {
		switch value {
		case "", "allow":
		case "ask":
			result = "ask"
		default:
			return "deny"
		}
	}
	return result
}

func BindingKey(assetID, name, version string) string {
	if assetID == "" {
		assetID = name
	}
	return "mcp/" + assetID + "@" + version
}

func ValidateBindings(policies map[string]map[string]string, selected map[string]bool) error {
	for key, tools := range policies {
		if !selected[key] || tools == nil || len(tools) > 1000 {
			return ErrInvalid
		}
		for name, rule := range tools {
			if !validToolNamePattern.MatchString(name) || rule == "" || !ValidDefaultPolicy(ToolExecutionPolicy(rule)) {
				return ErrInvalid
			}
		}
	}
	return nil
}

func CloneBindings(policies map[string]map[string]string) map[string]map[string]string {
	copy := maps.Clone(policies)
	for key, tools := range copy {
		copy[key] = maps.Clone(tools)
	}
	return copy
}

func RestrictsTools(policies map[string]string) bool {
	for _, policy := range policies {
		if policy != "allow" {
			return true
		}
	}
	return false
}
