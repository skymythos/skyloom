package managedworker

import (
	"context"
	"errors"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type PublishedStepGate struct {
	once    sync.Once
	ready   chan struct{}
	service *agentsservice.Service
}

func NewPublishedStepGate() *PublishedStepGate { return &PublishedStepGate{ready: make(chan struct{})} }

func (g *PublishedStepGate) Bind(service *agentsservice.Service) {
	g.once.Do(func() { g.service = service; close(g.ready) })
}

func (g *PublishedStepGate) Authorize(ctx context.Context, spec managed.RunSpec, node managed.NodeSpec) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-g.ready:
	}
	if g.service == nil || spec.Automation == nil || node.Automation == nil {
		return agentsservice.ErrUnavailable
	}
	step := node.Automation
	ref := automation.ManagedAgentReference{AgentID: step.AgentID, Version: step.Version}
	err := g.service.AuthorizePublishedStep(ctx, spec.WorkspaceID, spec.RunID, spec.ActorUserID, spec.Automation.Digest, node.ID, ref, step.ExecutionDigest)
	if err != nil {
		if errors.Is(err, agentsservice.ErrUnavailable) {
			return agentsservice.ErrUnavailable
		}
		return errors.New("published agent authorization or execution binding changed")
	}
	return nil
}
