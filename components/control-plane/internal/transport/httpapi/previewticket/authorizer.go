package previewticket

import (
	"context"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

var ErrSandboxForbidden = errors.New("sandbox preview access is forbidden")

type ManagedSandboxLookup interface {
	LookupSandboxOwner(ctx context.Context, clusterID, sandboxID string) (workspaceID, actorUserID string, found bool, err error)
}

type TaskProviderLookup interface {
	List(ctx context.Context) ([]sandbox.Handle, error)
}

type TaskSandboxLookup interface {
	LookupSandboxWorkspace(clusterID, sandboxID string) (workspaceID, ownerUserID string, ok bool)
}

type DevelopmentSandboxLookup interface {
	OwnsSandbox(ctx context.Context, userID, sandboxID string) (bool, error)
}

type SandboxAuthorizerDeps struct {
	ManagedRuns ManagedSandboxLookup
	TaskHandles TaskProviderLookup
	Tasks       TaskSandboxLookup
	Development DevelopmentSandboxLookup
}

type sandboxCandidate struct {
	clusterID string
	sandboxID string
}

func NewSandboxAuthorizer(deps SandboxAuthorizerDeps) func(context.Context, iam.Principal, string) error {
	return func(ctx context.Context, principal iam.Principal, rawSandboxID string) error {
		candidates := expandSandboxCandidates(rawSandboxID)
		for _, c := range candidates {
			allowed, matched, err := authorizeCandidate(ctx, deps, principal, c)
			if err != nil {
				return err
			}
			if matched {
				return allowOrForbid(allowed)
			}
		}
		return ErrSandboxForbidden
	}
}

func authorizeCandidate(ctx context.Context, deps SandboxAuthorizerDeps, principal iam.Principal, c sandboxCandidate) (bool, bool, error) {
	if allowed, matched, err := checkManagedRunOwner(ctx, deps.ManagedRuns, principal, c); err != nil || matched {
		return allowed, matched, err
	}
	if allowed, matched, err := checkTaskOwner(ctx, deps, principal, c); err != nil || matched {
		return allowed, matched, err
	}
	if deps.Development == nil {
		return false, false, nil
	}
	owns, err := deps.Development.OwnsSandbox(ctx, principal.SubjectID, c.sandboxID)
	if err != nil || !owns {
		return false, false, err
	}
	return true, true, nil
}

func allowOrForbid(allowed bool) error {
	if allowed {
		return nil
	}
	return ErrSandboxForbidden
}

func expandSandboxCandidates(raw string) []sandboxCandidate {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	out := []sandboxCandidate{{sandboxID: trimmed}}
	if left, right, ok := strings.Cut(trimmed, "~"); ok && left != "" && right != "" {
		out = append(out,
			sandboxCandidate{clusterID: left, sandboxID: right},
			sandboxCandidate{sandboxID: right},
			sandboxCandidate{sandboxID: left},
		)
	}
	return out
}

func checkManagedRunOwner(ctx context.Context, store ManagedSandboxLookup, principal iam.Principal, c sandboxCandidate) (bool, bool, error) {
	if store == nil {
		return false, false, nil
	}
	wsID, _, found, err := store.LookupSandboxOwner(ctx, c.clusterID, c.sandboxID)
	if err != nil || !found {
		return false, false, err
	}
	return principal.CanAccessWorkspace(wsID), true, nil
}

func checkTaskOwner(ctx context.Context, deps SandboxAuthorizerDeps, principal iam.Principal, c sandboxCandidate) (bool, bool, error) {
	if allowed, matched, err := checkTaskHandles(ctx, deps.TaskHandles, principal, c); err != nil || matched {
		return allowed, matched, err
	}
	if deps.Tasks == nil {
		return false, false, nil
	}
	wsID, _, ok := deps.Tasks.LookupSandboxWorkspace(c.clusterID, c.sandboxID)
	if !ok {
		return false, false, nil
	}
	return principal.CanAccessWorkspace(wsID), true, nil
}

func checkTaskHandles(ctx context.Context, lookup TaskProviderLookup, principal iam.Principal, c sandboxCandidate) (bool, bool, error) {
	if lookup == nil {
		return false, false, nil
	}
	handles, err := lookup.List(ctx)
	if err != nil {
		return false, false, err
	}
	for _, h := range handles {
		if c.clusterID != "" && strings.TrimSpace(h.ProviderInstanceID) != c.clusterID {
			continue
		}
		if h.ID == c.sandboxID || strings.TrimSpace(h.Properties["e2b_sandbox_id"]) == c.sandboxID {
			return principal.CanAccessWorkspace(h.WorkspaceID), true, nil
		}
	}
	return false, false, nil
}
