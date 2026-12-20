package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"io"
	"net/http"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (s *Service) ReadAgentSessionConfiguration(ctx context.Context, p iam.Principal, value agentbotv1.ConfigurationRequest) (*agentbotv1.SessionConfiguration, error) {
	if err := authorize(p, value.WorkspaceID, value.ConversationID); err != nil {
		return nil, err
	}
	if machine, _ := executionenvironment.Selected(ctx); machine != "" || value.LocalCLI != nil {
		return nil, ErrUnavailable
	}
	if s.guard != nil {
		request := api.Request{Operation: "configuration", WorkspaceID: value.WorkspaceID, ConversationID: value.ConversationID, ProjectID: value.ProjectID}
		if err := s.guard.ValidateConversation(ctx, p, request); err != nil {
			return nil, err
		}
	}
	if !s.configurationReady(value) {
		return nil, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	access, err := s.scopedRuntime(ctx, p, workspaceRuntimeRequest(value.WorkspaceID, value.ConversationID))
	defer access.release()
	if err != nil {
		return nil, err
	}
	model, closeModel, err := s.agentSessionModels.Open(ctx, value.WorkspaceID, value.ConversationID, value.RequestID, value.Model)
	if err != nil || closeModel == nil {
		return nil, ErrUnavailable
	}
	defer closeModel()
	value.Model, value.RuntimeGeneration = model, access.Generation
	request, err := agentRequest(ctx, p, access.RuntimeEndpoint, agentbotv1.ConfigurationPath, value)
	if err != nil {
		return nil, err
	}
	response, err := configurationHTTP(s.client, request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	var result agentbotv1.SessionConfiguration
	if err = decodeConfiguration(response, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func configurationHTTP(original *http.Client, request *http.Request) (*http.Response, error) {
	client := *original
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return nil, ErrUnavailable
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, agentHTTPError(response.StatusCode)
	}
	return response, nil
}
func decodeConfiguration(response *http.Response, result *agentbotv1.SessionConfiguration) error {
	data, err := io.ReadAll(io.LimitReader(response.Body, (256<<10)+1))
	if err != nil || len(data) > 256<<10 {
		return ErrUnavailable
	}
	return decodeConfigurationData(data, result)
}

func decodeConfigurationData(data []byte, result *agentbotv1.SessionConfiguration) error {
	if len(data) > 256<<10 {
		return ErrUnavailable
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(result) != nil || decoder.Decode(new(any)) != io.EOF {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) configurationReady(value agentbotv1.ConfigurationRequest) bool {
	return value.RequestID != "" && value.RuntimeID != "" && s.agentSessionModels != nil
}
