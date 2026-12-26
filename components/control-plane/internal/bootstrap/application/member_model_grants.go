package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// Member work outlives the short Start HTTP request.
type memberModelGrants struct {
	authorize func(context.Context, string, string, string, string) error
	bridge    conversationworkspace.AgentSessionModelConfiguration
	mu        sync.Mutex
	grants    map[string]*memberModelGrant
}
type memberModelGrant struct {
	learningCloseScheduled      bool
	model                       agentbotv1.Model
	executionID                 string
	workspaceID, conversationID string
	generation                  uint64
	origin                      string
	close                       func()
}

func newMemberModelGrants(bridge conversationworkspace.AgentSessionModelConfiguration) *memberModelGrants {
	return &memberModelGrants{bridge: bridge, grants: map[string]*memberModelGrant{}}
}
func (g *memberModelGrants) open(userID string, wire managedrole.StartRequest, access runtimeAccess) (agentbotv1.Model, bool, func(), error) {
	return g.openWithCancel(userID, wire, access, func(executionID string) {
		cancelMemberExecution(access, userID, wire.WorkspaceID, wire.ConversationID, executionID)
	})
}

func (g *memberModelGrants) openWithCancel(userID string, wire managedrole.StartRequest, access runtimeAccess, cancelExecution func(string)) (agentbotv1.Model, bool, func(), error) {
	if g == nil || g.bridge == nil {
		return agentbotv1.Model{}, false, nil, errors.New("member model bridge unavailable")
	}
	key := wire.WorkspaceID + "\x00" + wire.ConversationID + "\x00" + wire.InvocationID
	g.mu.Lock()
	defer g.mu.Unlock()
	if prior := g.grants[key]; prior != nil {
		return existingMemberGrant(prior, wire, access)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	model, closeModel, err := g.bridge.Open(ctx, wire.WorkspaceID, wire.ConversationID, wire.InvocationID, agentbotv1.Model{Protocol: wire.Model.Protocol, ModelID: wire.Model.ModelID, ProviderID: wire.Model.ProviderID, Capabilities: wire.Model.Clone(), BaseURL: wire.Model.BaseURL, APIKey: wire.Model.APIKey})
	if err != nil {
		cancel()
		return agentbotv1.Model{}, false, nil, err
	}
	grant := &memberModelGrant{model: model, workspaceID: wire.WorkspaceID, conversationID: wire.ConversationID, generation: access.Generation, origin: access.BaseURL}
	var once sync.Once
	grant.close = func() {
		once.Do(func() {
			cancel()
			closeModel()
			g.mu.Lock()
			if g.grants[key] == grant {
				delete(g.grants, key)
			}
			executionID := grant.executionID
			g.mu.Unlock()
			if executionID != "" {
				cancelExecution(executionID)
			}
		})
	}
	g.grants[key] = grant
	context.AfterFunc(ctx, grant.close)
	if g.authorize != nil {
		go safego.Run("memberModelGrants.watchAuth", func() { g.watchAuthorization(ctx, userID, wire, grant) })
	}
	return model, true, grant.close, nil
}
func (g *memberModelGrants) bind(wire managedrole.StartRequest, execution managedrole.Execution) bool {
	if g == nil {
		return false
	}
	key := wire.WorkspaceID + "\x00" + wire.ConversationID + "\x00" + wire.InvocationID
	g.mu.Lock()
	grant := g.grants[key]
	if grant != nil {
		grant.executionID = execution.ExecutionID
	}
	g.mu.Unlock()
	if grant != nil && (execution.State == managedrole.StateCompleted || execution.State == managedrole.StateFailed) {
		if execution.LearningPending {
			g.learningTerminal(wire.WorkspaceID, wire.ConversationID, execution.ExecutionID)
		} else {
			grant.close()
		}
	}
	return grant != nil
}
func (g *memberModelGrants) terminal(workspaceID, conversationID, id string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	var closeGrants []func()
	for _, grant := range g.grants {
		if grant.workspaceID == workspaceID && grant.conversationID == conversationID && grant.executionID == id {
			closeGrants = append(closeGrants, grant.close)
		}
	}
	g.mu.Unlock()
	for _, close := range closeGrants {
		close()
	}
}

func cancelMemberExecution(access runtimeAccess, userID, workspaceID, conversationID, executionID string) {
	endpoint, err := url.Parse(access.BaseURL)
	if err != nil || endpoint.User != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return
	}
	endpoint.Path, endpoint.RawPath, endpoint.RawQuery, endpoint.Fragment = managedrole.CancelPath, "", "", ""
	raw, _ := json.Marshal(managedrole.GetRequest{WorkspaceID: workspaceID, ConversationID: conversationID, ExecutionID: executionID})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(raw))
	if err != nil {
		return
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-User", userID)
	request.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(access.Generation, 10))
	if access.BearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+access.BearerToken)
	}
	client := safehttp.NewWithHeaderTimeout(2*time.Second, 2*time.Second, true)
	response, err := client.Do(request)
	if err == nil {
		_ = response.Body.Close()
	}
}

// Learning closes within one minute, subject to cancellation and the auth loop.
func (g *memberModelGrants) learningTerminal(workspaceID, conversationID, id string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, grant := range g.grants {
		if grant.workspaceID == workspaceID && grant.conversationID == conversationID && grant.executionID == id && !grant.learningCloseScheduled {
			grant.learningCloseScheduled = true
			time.AfterFunc(time.Minute, grant.close)
		}
	}
}

func existingMemberGrant(prior *memberModelGrant, wire managedrole.StartRequest, access runtimeAccess) (agentbotv1.Model, bool, func(), error) {
	if prior.generation != access.Generation {
		return agentbotv1.Model{}, false, nil, errors.New("member execution target changed")
	}
	if access.BaseURL != "" {
		prior.origin = access.BaseURL
	}
	if prior.model.ModelID != wire.Model.ModelID || prior.model.Protocol != wire.Model.Protocol || prior.model.ProviderID != wire.Model.ProviderID {
		return agentbotv1.Model{}, false, nil, errors.New("member model grant conflict")
	}
	return prior.model, false, prior.close, nil
}
func (g *memberModelGrants) watchAuthorization(ctx context.Context, userID string, wire managedrole.StartRequest, grant *memberModelGrant) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkCtx, checkCancel := context.WithTimeout(ctx, 5*time.Second)
			err := g.authorize(checkCtx, userID, wire.WorkspaceID, wire.ConversationID, wire.ActionMode)
			checkCancel()
			if err != nil {
				grant.close()
				return
			}
		}
	}
}
