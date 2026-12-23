package capabilityregistry

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	namePattern              = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	semverPattern            = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
	recreatedGitCapabilityID = regexp.MustCompile(`^skill_[0-9a-f]{32}(?::[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})+$`)
	forbiddenManifestPattern = regexp.MustCompile(`(?im)^\s*(secret|password|api[-_]?key|token)\s*:\s*[^\s]+`)
)

func matchesVisibleCapability(value Capability, scope Scope, workspaceID string) bool {
	return activeCapabilityIdentity(value) && !value.Deleted && value.Scope == scope &&
		(scope == ScopePublic || value.WorkspaceID == workspaceID)
}

func validCapabilityList(workspaceID string, kind Kind) bool {
	return workspaceID != "" && (kind == "" || kind == KindSkill || kind == KindMCP)
}

func validateIdentity(scope Scope, workspaceID string, kind Kind, name string) error {
	if !validScopeIdentity(scope, workspaceID, kind) || (kind != KindSkill && kind != KindMCP) || !namePattern.MatchString(name) {
		return ErrInvalid
	}
	return nil
}

func validScopeIdentity(scope Scope, workspaceID string, kind Kind) bool {
	if scope == ScopePublic {
		return workspaceID == "" || kind == KindSkill
	}
	return scope == ScopeWorkspace && workspaceID != ""
}

func canEditScope(principal identity.Principal, scope Scope, workspaceID string) bool {
	if scope == ScopePublic && workspaceID == "" {
		return principal.IsPlatformAdmin()
	}
	return (scope == ScopeWorkspace || scope == ScopePublic) && principal.CanWriteWorkspace(workspaceID)
}

func canEdit(principal identity.Principal, capability Capability) bool {
	if !activeCapabilityIdentity(capability) {
		return false
	}
	if capability.Scope == ScopePublic && capability.WorkspaceID == "" {
		return principal.IsPlatformAdmin()
	}
	return principal.CanWriteWorkspace(capability.WorkspaceID)
}

func canDelete(principal identity.Principal, capability Capability) bool {
	if !activeCapabilityIdentity(capability) {
		return false
	}
	if capability.Scope == ScopePublic && capability.WorkspaceID == "" {
		return principal.IsPlatformAdmin()
	}
	return principal.CanMaintainResource(capability.WorkspaceID, capability.OwnerUserID)
}

func canDeleteContext(ctx context.Context, principal identity.Principal, capability Capability) bool {
	if !activeCapabilityIdentity(capability) {
		return false
	}
	if capability.Scope == ScopePublic && capability.WorkspaceID == "" {
		return principal.IsPlatformAdmin()
	}
	return identity.CanMaintainResourceContext(ctx, principal, capability.WorkspaceID, capability.OwnerUserID)
}

// ValidCapabilityID 接受现行作用域 ID 和不透明 ID。作用域变更沿用原 ID，Git 同步重建会附加 UUID。
func ValidCapabilityID(id string) bool {
	if id == "" || strings.TrimSpace(id) != id {
		return false
	}
	prefix, rest, hasPrefix := strings.Cut(id, ":")
	if !hasPrefix {
		return true
	}
	switch Scope(prefix) {
	case ScopePublic, ScopeWorkspace:
		return rest != ""
	default:
		return recreatedGitCapabilityID.MatchString(id)
	}
}

func activeCapabilityIdentity(value Capability) bool {
	return (value.Scope == ScopeWorkspace || value.Scope == ScopePublic) && ValidCapabilityID(value.ID)
}

func capabilityKey(scope Scope, workspaceID string, kind Kind, name string) string {
	return string(scope) + ":" + workspaceID + ":" + string(kind) + ":" + name
}

func validVersion(version string) bool { return semverPattern.MatchString(version) }

func validateReference(reference CapabilityReference) error {
	if (reference.Kind != KindSkill && reference.Kind != KindMCP) || !namePattern.MatchString(reference.Name) || strings.TrimSpace(reference.Version) == "" || (reference.RefreshSkillOnRework && reference.Kind != KindSkill) {
		return ErrInvalid
	}
	return nil
}

func activeReleases(releases []Release) []Release {
	result := make([]Release, 0, len(releases))
	for _, release := range releases {
		if release.DeprecatedAt == nil && release.YankedAt == nil {
			result = append(result, release)
		}
	}
	return result
}

func sortedNewest(releases []Release) []Release {
	result := append([]Release(nil), releases...)
	sort.Slice(result, func(i, j int) bool { return compareVersion(result[i].Version, result[j].Version) > 0 })
	return result
}

func findRelease(capability Capability, constraint string) (Release, error) {
	if constraint == "latest" {
		constraint = capability.Tags["latest"]
		if constraint == "" {
			return Release{}, ErrNotFound
		}
	}
	candidates := make([]Release, 0)
	for _, release := range capability.Releases {
		if release.YankedAt == nil && matchesVersion(release.Version, constraint) {
			candidates = append(candidates, release)
		}
	}
	if len(candidates) == 0 {
		return Release{}, ErrNotFound
	}
	sort.Slice(candidates, func(i, j int) bool { return compareVersion(candidates[i].Version, candidates[j].Version) > 0 })
	return candidates[0], nil
}

func releaseByVersion(releases []Release, version string) (Release, bool) {
	for _, release := range releases {
		if release.Version == version {
			return release, true
		}
	}
	return Release{}, false
}

func matchesVersion(version, constraint string) bool {
	if validVersion(constraint) {
		return version == constraint
	}
	if strings.Contains(constraint, " ") {
		return matchComparatorRange(version, constraint)
	}
	if prefix, ok := strings.CutSuffix(constraint, ".x"); ok {
		return matchWildcardVersion(version, prefix)
	}
	if base, ok := strings.CutPrefix(constraint, "^"); ok {
		return matchPrefixedSemver(version, base, false)
	}
	if base, ok := strings.CutPrefix(constraint, "~"); ok {
		return matchPrefixedSemver(version, base, true)
	}
	return false
}

func matchPrefixedSemver(version, base string, matchMinor bool) bool {
	target, ok1 := parseVersion(base)
	candidate, ok2 := parseVersion(version)
	if !ok1 || !ok2 || candidate[0] != target[0] {
		return false
	}
	if matchMinor && candidate[1] != target[1] {
		return false
	}
	return compareVersion(version, base) >= 0
}

func matchComparatorRange(version, constraint string) bool {
	for comparator := range strings.FieldsSeq(constraint) {
		operator, target := comparator[:1], comparator[1:]
		if strings.HasPrefix(comparator, ">=") || strings.HasPrefix(comparator, "<=") {
			operator, target = comparator[:2], comparator[2:]
		}
		if !validVersion(target) || !matchComparator(compareVersion(version, target), operator) {
			return false
		}
	}
	return true
}

func matchComparator(comparison int, operator string) bool {
	switch operator {
	case ">":
		return comparison > 0
	case ">=":
		return comparison >= 0
	case "<":
		return comparison < 0
	case "<=":
		return comparison <= 0
	default:
		return false
	}
}

func matchWildcardVersion(version, prefix string) bool {
	parts := strings.Split(prefix, ".")
	candidate, ok := parseVersion(version)
	if !ok || len(parts) == 0 || len(parts) > 2 {
		return false
	}
	var major, minor int
	if _, err := fmt.Sscanf(parts[0], "%d", &major); err != nil || candidate[0] != major {
		return false
	}
	if len(parts) == 2 {
		if _, err := fmt.Sscanf(parts[1], "%d", &minor); err != nil || candidate[1] != minor {
			return false
		}
	}
	return true
}

func parseVersion(value string) ([3]int, bool) {
	match := semverPattern.FindStringSubmatch(value)
	if match == nil {
		return [3]int{}, false
	}
	var result [3]int
	_, err := fmt.Sscanf(value, "%d.%d.%d", &result[0], &result[1], &result[2])
	return result, err == nil
}

func compareVersion(a, b string) int {
	av, aok := parseVersion(a)
	bv, bok := parseVersion(b)
	if !aok || !bok {
		return strings.Compare(a, b)
	}
	for i := range av {
		if av[i] != bv[i] {
			return av[i] - bv[i]
		}
	}
	return 0
}

func parseManifest(raw string) (Manifest, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 64<<10 || forbiddenManifestValue(raw) {
		return Manifest{}, ErrInvalid
	}
	values := parseManifestValues(raw)
	manifest := Manifest{APIVersion: values["apiVersion"], Kind: Kind(strings.ToLower(values["kind"])), Name: values["metadata.name"], Owner: values["metadata.owner"], Version: values["metadata.version"], Raw: raw}
	if manifest.APIVersion != "fusion.io/v1alpha1" || (manifest.Kind != KindSkill && manifest.Kind != KindMCP) || !namePattern.MatchString(manifest.Name) || strings.TrimSpace(manifest.Owner) == "" || !validVersion(manifest.Version) {
		return Manifest{}, ErrInvalid
	}
	return manifest, nil
}

func parseManifestValues(raw string) map[string]string {
	values := map[string]string{}
	section := ""
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, value, found := strings.Cut(trimmed, ":")
		if !found {
			continue
		}
		key, value = strings.TrimSpace(key), strings.Trim(strings.TrimSpace(value), "\"'")
		if len(line)-len(strings.TrimLeft(line, " ")) == 0 {
			if key == "metadata" && value == "" {
				section = "metadata"
			} else {
				section = ""
				values[key] = value
			}
			continue
		}
		if section == "metadata" {
			values["metadata."+key] = value
		}
	}
	return values
}

func forbiddenManifestValue(raw string) bool {
	return forbiddenManifestPattern.MatchString(raw)
}
