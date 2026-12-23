package taskruntime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type chatModelConfiguration struct {
	ModelRef      *workspaceagent.ModelRef         `json:"modelRef,omitempty"`
	Configuration *agentbotv1.SessionConfiguration `json:"configuration,omitempty"`
	ErrorCode     string                           `json:"errorCode,omitempty"`
}

type chatRuntimeConfiguration struct {
	RuntimeID       string                         `json:"runtimeId"`
	AvailableModels workspaceagent.AvailableModels `json:"availableModels"`
	Configurations  []chatModelConfiguration       `json:"configurations"`
}

type chatConfigurationRevisionReader interface {
	NativeConfigurationRevision(context.Context, iam.Principal, workspaceagent.NativeConfigurationRequest) (string, error)
}

type configurationProbe struct {
	request        workspaceagent.NativeConfigurationRequest
	runtime, model int
	revision       string
	err            error
}

func (h *Handler) chatConfigurationSnapshot(ctx context.Context, p iam.Principal, q workspaceagent.NativeConfigurationRequest) (chatConfiguration, error) {
	if p.SubjectID == "" || !p.CanAccessWorkspace(q.WorkspaceID) {
		return chatConfiguration{}, workspaceagent.ErrForbidden
	}
	if q.RuntimeID != "" || q.ModelRef != (workspaceagent.ModelRef{}) || q.ConversationID != "" {
		return chatConfiguration{}, workspaceagent.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	value, err := h.chatConfiguration(ctx, p, q)
	if err != nil {
		return value, err
	}
	jobs, err := h.configurationProbes(ctx, p, q, &value)
	if err != nil {
		return value, err
	}
	machine, _ := executionenvironment.Selected(ctx)
	scope, _ := json.Marshal([]string{p.SubjectID, q.WorkspaceID, machine, q.ProjectID, q.Purpose})
	constraint, _ := executionenvironment.RuntimeConstraintFromContext(ctx)
	encoded, _ := json.Marshal(struct {
		Value      chatConfiguration
		Jobs       []string
		Principal  iam.Principal
		Constraint executionenvironment.RuntimeConstraint
	}{value, configurationRevisions(jobs), p, constraint})
	key := fmt.Sprintf("%x", sha256.Sum256(encoded))
	return h.configurationCache.read(ctx, string(scope), key, q.Refresh, func() (chatConfiguration, error) {
		return h.discoverConfigurations(ctx, p, value, jobs)
	})
}

func (h *Handler) configurationProbes(ctx context.Context, p iam.Principal, q workspaceagent.NativeConfigurationRequest, value *chatConfiguration) ([]configurationProbe, error) {
	jobs := make([]configurationProbe, 0)
	for index, runtime := range value.Runtimes {
		request := q
		request.Snapshot, request.Refresh, request.RuntimeID = false, false, runtime.RuntimeID
		entry, err := h.runtimeConfigurationOptions(ctx, p, request)
		if err != nil {
			return nil, err
		}
		value.RuntimeConfigurations = append(value.RuntimeConfigurations, entry)
		for model, option := range entry.Configurations {
			if option.Configuration != nil {
				continue
			}
			probe := configurationProbe{request: request, runtime: index, model: model, err: workspaceagent.ErrCapabilityUnavailable}
			if option.ModelRef != nil {
				probe.request.ModelRef = *option.ModelRef
			}
			if reader, ok := h.services.Chat.(chatConfigurationRevisionReader); ok {
				probe.revision, probe.err = reader.NativeConfigurationRevision(ctx, p, probe.request)
			}
			jobs = append(jobs, probe)
		}
	}
	return jobs, ctx.Err()
}

func (h *Handler) runtimeConfigurationOptions(ctx context.Context, p iam.Principal, q workspaceagent.NativeConfigurationRequest) (chatRuntimeConfiguration, error) {
	entry := chatRuntimeConfiguration{RuntimeID: q.RuntimeID, AvailableModels: workspaceagent.AvailableModels{Models: []workspaceagent.AvailableModel{}}, Configurations: []chatModelConfiguration{}}
	if machine, _ := executionenvironment.Selected(ctx); machine != "" {
		entry.Configurations = append(entry.Configurations, chatModelConfiguration{})
		return entry, nil
	}
	models, err := h.chatConfigurationModels(ctx, p, q)
	if err != nil {
		return entry, err
	}
	entry.AvailableModels = models
	for _, model := range models.Models {
		ref := model.ModelRef
		entry.Configurations = append(entry.Configurations, chatModelConfiguration{ModelRef: &ref})
	}
	if q.RuntimeID == "qwen" {
		items, err := h.chatSubscriptionModels(ctx, p, q)
		if err != nil {
			return entry, err
		}
		entry.AvailableModels.Models = append(entry.AvailableModels.Models, items...)
		for _, item := range items {
			ref := item.ModelRef
			entry.Configurations = append(entry.Configurations, chatModelConfiguration{ModelRef: &ref, Configuration: qwenSubscriptionConfiguration()})
		}
	}
	return entry, nil
}

func configurationRevisions(jobs []configurationProbe) []string {
	values := make([]string, 0, len(jobs))
	for _, job := range jobs {
		value := job.revision
		if job.err != nil {
			value = "unavailable"
		}
		values = append(values, value)
	}
	return values
}

func (h *Handler) discoverConfigurations(ctx context.Context, p iam.Principal, value chatConfiguration, jobs []configurationProbe) (chatConfiguration, error) {
	var workers sync.WaitGroup
	for _, job := range jobs {
		select {
		case h.configurationCache.probes <- struct{}{}:
		case <-ctx.Done():
			workers.Wait()
			return value, ctx.Err()
		}
		workers.Add(1)
		go func(job configurationProbe) {
			defer workers.Done()
			defer func() { <-h.configurationCache.probes }()
			h.discoverConfiguration(ctx, p, &value.RuntimeConfigurations[job.runtime].Configurations[job.model], job)
		}(job)
	}
	workers.Wait()
	return value, ctx.Err()
}

func (h *Handler) discoverConfiguration(ctx context.Context, p iam.Principal, entry *chatModelConfiguration, job configurationProbe) {
	configuration, err := (*agentbotv1.SessionConfiguration)(nil), job.err
	if err == nil {
		machine, _ := executionenvironment.Selected(ctx)
		configuration, err = h.chatNativeConfiguration(ctx, p, job.request, machine)
	}
	if err != nil || configuration == nil {
		entry.ErrorCode = "unavailable"
		return
	}
	entry.Configuration = configuration
}

func qwenSubscriptionConfiguration() *agentbotv1.SessionConfiguration {
	return &agentbotv1.SessionConfiguration{
		CurrentWorkMode: "default",
		WorkModes:       []agentbotv1.WorkModeOption{{ID: "default", Name: "执行"}},
	}
}
