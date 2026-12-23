package application

import (
	"context"
	"encoding/json"
	"errors"
	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise/larkcli"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type taskCLIAuthorizer interface {
	AuthorizeTaskCLI(context.Context, string, runnerv1.TaskCLIRequest) (identity.Principal, string, error)
}

type taskCLIHandler struct {
	lifetime context.Context
	tasks    taskCLIAuthorizer
	resolver *larkcli.Resolver
}

func (h taskCLIHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	bearer, request, err := decodeTaskCLIRequest(w, r)
	if err != nil {
		http.Error(w, "invalid CLI execution request", http.StatusBadRequest)
		return
	}
	if h.tasks == nil || h.lifetime == nil {
		http.Error(w, "CLI unavailable", http.StatusServiceUnavailable)
		return
	}
	principal, selected, err := h.tasks.AuthorizeTaskCLI(r.Context(), bearer, request)
	if err != nil {
		http.Error(w, "CLI execution unauthorized", http.StatusForbidden)
		return
	}
	connections, closeLease, err := h.issueTaskCLI(bearer, request, principal, selected)
	if err != nil {
		http.Error(w, "CLI execution unauthorized", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(connections); err != nil {
		closeLease()
	}
}

func decodeTaskCLIRequest(w http.ResponseWriter, r *http.Request) (string, runnerv1.TaskCLIRequest, error) {
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var request runnerv1.TaskCLIRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if !ok || strings.TrimSpace(bearer) == "" || decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || !request.Valid() {
		return "", request, errors.New("invalid CLI request")
	}
	return bearer, request, nil
}

// issueTaskCLI 把异步租约交给应用生命周期，每次使用仍校验原 Runner 和当前执行代次。
func (h taskCLIHandler) issueTaskCLI(bearer string, request runnerv1.TaskCLIRequest, principal identity.Principal, selected string) ([]agentbot.LarkCLIConnection, func(), error) {
	if h.resolver == nil {
		if selected != "" {
			return nil, nil, enterprise.ErrProviderUnavailable
		}
		return []agentbot.LarkCLIConnection{}, func() {}, nil
	}
	authorize := func(ctx context.Context) error {
		current, connection, authErr := h.tasks.AuthorizeTaskCLI(ctx, bearer, request)
		if authErr != nil {
			return authErr
		}
		if connection != selected || current.SubjectID != principal.SubjectID || !slices.Equal(current.Memberships, principal.Memberships) {
			return enterprise.ErrForbidden
		}
		return nil
	}
	return h.resolver.OpenExecution(h.lifetime, principal, larkcli.Scope{WorkspaceID: request.WorkspaceID, ExecutionID: request.TaskID + ":" + request.WorkNodeID, ConnectionID: selected}, 24*time.Hour, authorize)
}
