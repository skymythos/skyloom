package agentsandbox

import (
	"encoding/json"
	"regexp"
)

var legacyProfile = regexp.MustCompile(`^fusion/writer-[0-9a-f]{64}\.json$`)

func observedRuntimeIsolation(container map[string]any) string {
	security, _ := container["securityContext"].(map[string]any)
	raw, err := json.Marshal(security["seccompProfile"])
	if err != nil {
		return ""
	}
	var profile map[string]string
	if json.Unmarshal(raw, &profile) != nil {
		return ""
	}
	if len(profile) == 1 && profile["type"] == "RuntimeDefault" {
		return "RuntimeDefault"
	}
	if len(profile) == 2 && profile["type"] == "Localhost" && legacyProfile.MatchString(profile["localhostProfile"]) {
		return "Localhost:" + profile["localhostProfile"]
	}
	return ""
}

func setRuntimeDefault(container map[string]any) {
	security, _ := container["securityContext"].(map[string]any)
	if security == nil {
		security = map[string]any{}
		container["securityContext"] = security
	}
	security["seccompProfile"] = map[string]any{"type": "RuntimeDefault"}
}

func runtimeSeccompMatches(containers, inits []map[string]any) bool {
	runners := 0
	for _, c := range append(append([]map[string]any{}, containers...), inits...) {
		if c["name"] == "runner" {
			runners++
		}
		security, _ := c["securityContext"].(map[string]any)
		profile, _ := security["seccompProfile"].(map[string]any)
		if len(profile) != 1 || profile["type"] != "RuntimeDefault" {
			return false
		}
	}
	return runners == 1
}

func (a *Adapter) sourceSeccompMatches(containers, inits []map[string]any) bool {
	return runtimeSeccompMatches(containers, inits)
}

func (a *Adapter) sourceTemplateSeccompMatches(resource sandboxRead) bool {
	s := resource.Spec.PodTemplate.Spec
	return a.sourceSeccompMatches(s.Containers, s.InitContainers)
}

// Inspection accepts the previous Fusion profile only to migrate it by CAS.
func runtimeSeccompMatchesForInspection(containers, inits []map[string]any) bool {
	runners := 0
	for _, c := range containers {
		revision := observedRuntimeIsolation(c)
		if c["name"] == "runner" {
			runners++
			if revision == "" {
				return false
			}
		} else if revision != "RuntimeDefault" {
			return false
		}
	}
	for _, c := range inits {
		if observedRuntimeIsolation(c) != "RuntimeDefault" {
			return false
		}
	}
	return runners == 1
}
