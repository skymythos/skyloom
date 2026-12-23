package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// DesignRuntimeSession is resolved after the immutable Turn binding has been
// loaded. It is the only place command tools may enter the Agent runtime.
type DesignRuntimeSession struct {
	SkillName    string
	SkillVersion string
	SystemPrompt string
	Tools        []agentruntime.RuntimeTool
}

type DesignToolResolver interface {
	ResolveDesignSession(context.Context, identity.Principal, string, string, string, DesignSession) (DesignRuntimeSession, error)
}

type designEventTracker struct {
	mu                 sync.Mutex
	repository         Repository
	lease              Lease
	tools              []agentruntime.RuntimeTool
	leaseTTL           time.Duration
	checkpointForEvent func(Event) (json.RawMessage, error)
	authWaits          AuthorizationWaitStore
	conversationType   ConversationType
	agentBotID         string
	runtimeID          string
}

func newDesignEventTracker(repository Repository, lease Lease, tools []agentruntime.RuntimeTool) (*designEventTracker, error) {
	tracker := &designEventTracker{repository: repository, lease: lease}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	byName := make(map[string]agentruntime.RuntimeTool, len(tools))
	for _, tool := range tools {
		definition := tool.Definition()
		definitions = append(definitions, definition)
		byName[definition.ProviderName()] = tool
	}
	wrapped, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		tool, ok := byName[call.Name]
		if !ok {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		output, executeErr := tool.Execute(ctx, call)
		if executeErr != nil {
			return nil, executeErr
		}
		var decoded any
		if json.Unmarshal(output, &decoded) != nil || !tool.ValidateOutput(decoded) {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		if checkpointErr := tracker.checkpoint(ctx, output); checkpointErr != nil {
			return nil, checkpointErr
		}
		return output, nil
	}))
	if err != nil {
		return nil, err
	}
	tracker.tools = wrapped
	return tracker, nil
}

func (tracker *designEventTracker) checkpoint(ctx context.Context, output json.RawMessage) error {
	var envelope struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(output, &envelope) != nil {
		return agentruntime.ErrRuntimeToolInvocation
	}
	var eventType EventType
	switch strings.TrimSpace(envelope.Status) {
	case "applied":
		eventType = EventDesignChangeApplied
	case "confirmation_required":
		eventType = EventDesignChangePending
	case "conflict":
		eventType = EventDesignChangeConflict
	default:
		return nil
	}
	return tracker.appendEvent(ctx, eventType, output)
}

func (tracker *designEventTracker) appendEvent(ctx context.Context, eventType EventType, output json.RawMessage) error {
	_, err := tracker.appendEventAt(ctx, eventType, output)
	return err
}

func (tracker *designEventTracker) appendEventAt(ctx context.Context, eventType EventType, output json.RawMessage) (time.Time, error) {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	event := Event{Type: eventType, Data: append(json.RawMessage(nil), output...)}
	checkpoint := tracker.lease.Job.Checkpoint
	if tracker.checkpointForEvent != nil {
		var err error
		checkpoint, err = tracker.checkpointForEvent(event)
		if err != nil {
			return time.Time{}, err
		}
	}
	updated, stored, err := tracker.repository.Apply(ctx, tracker.lease, Update{Disposition: Checkpoint, Checkpoint: checkpoint, ExpectedRevision: tracker.lease.Turn.Revision, Event: event})
	if err != nil {
		if errors.Is(err, ErrLeaseLost) {
			return time.Time{}, agentruntime.ErrRuntimeToolInvocation
		}
		return time.Time{}, err
	}
	tracker.lease = updated
	return stored.OccurredAt, nil
}

func (tracker *designEventTracker) currentLease() Lease {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	return tracker.lease
}

func (tracker *designEventTracker) saveCheckpoint(ctx context.Context, checkpoint json.RawMessage, event Event) error {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	updated, _, err := tracker.repository.Apply(ctx, tracker.lease, Update{Disposition: Checkpoint, Checkpoint: checkpoint, ExpectedRevision: tracker.lease.Turn.Revision, Event: event})
	if err == nil {
		tracker.lease = updated
	}
	return err
}
func (tracker *designEventTracker) renew(ctx context.Context) error {
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	ttl := tracker.leaseTTL
	if ttl == 0 {
		ttl = 3 * time.Minute
	}
	updated, err := tracker.repository.Renew(ctx, tracker.lease, ttl)
	if err == nil {
		tracker.lease = updated
	}
	return err
}
