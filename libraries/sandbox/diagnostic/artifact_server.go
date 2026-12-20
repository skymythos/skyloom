package sandboxdiagnostic

import (
	"context"
	"encoding/json"
	"net/http"
)

const (
	artifactListMethod = "fusion/diagnosticArtifacts/list"
	artifactReadMethod = "fusion/diagnosticArtifacts/read"
	artifactAckMethod  = "fusion/diagnosticArtifacts/ack"
)

type artifactParams struct {
	Request  Request     `json:"request"`
	Cursor   string      `json:"cursor,omitempty"`
	Artifact ArtifactRef `json:"artifact,omitzero"`
	Offset   int         `json:"offset,omitempty"`
	Limit    int         `json:"limit,omitempty"`
	Receipt  Receipt     `json:"receipt,omitzero"`
}

// NewHandlerWithArtifacts 保持标准 A2A 方法，追加内部窄采集扩展；nil Provider 使采集失败关闭。
func NewHandlerWithArtifacts(executor Executor, authorize func(context.Context, Request) error, provider ArtifactProvider) http.Handler {
	return &handler{executor: executor, authorize: authorize, artifacts: provider, tasks: make(map[string]*execution)}
}

func (h *handler) artifactOperation(r *http.Request, id, method string, raw json.RawMessage) (any, *RPCError) {
	var params artifactParams
	if json.Unmarshal(raw, &params) != nil || params.Request.DelegationID != id || !validArtifactScope(params.Request) {
		return nil, &RPCError{-32602, "invalid diagnostic artifact parameters"}
	}
	if h.artifacts == nil || !h.allowed(r, params.Request) {
		return nil, &RPCError{-32001, "diagnostic artifact access denied"}
	}
	result, err := h.invokeArtifactOperation(r.Context(), method, params)
	if err != nil {
		// 存储错误可能包含原始记录或本地路径，不能进入协议错误。
		return nil, &RPCError{-32001, "diagnostic artifact operation failed"}
	}
	return result, nil
}

func validArtifactScope(request Request) bool {
	return validateIdentifiers([]string{request.DelegationID, request.ContextID, request.UserID, request.Target.Kind, request.Target.ID, request.Target.WorkspaceID}) == nil &&
		request.Model == nil && request.Queries == nil && len(request.Methods) == 0 && request.Question == "" && len(request.History) == 0
}

func (h *handler) invokeArtifactOperation(ctx context.Context, method string, params artifactParams) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch method {
	case artifactListMethod:
		return h.listArtifacts(ctx, params)
	case artifactReadMethod:
		return h.readArtifact(ctx, params)
	default:
		return h.acknowledgeArtifact(ctx, params)
	}
}

func (h *handler) listArtifacts(ctx context.Context, params artifactParams) (ArtifactPage, error) {
	if len(params.Cursor) > 1024 {
		return ArtifactPage{}, errInvalidArtifact
	}
	page, err := h.artifacts.List(ctx, params.Request, params.Cursor)
	if err != nil {
		return ArtifactPage{}, err
	}
	if len(page.Artifacts) > MaxArtifactPageSize || len(page.NextCursor) > 1024 {
		return ArtifactPage{}, errInvalidArtifact
	}
	for _, ref := range page.Artifacts {
		if !validArtifactRef(ref) {
			return ArtifactPage{}, errInvalidArtifact
		}
	}
	return page, nil
}

func (h *handler) readArtifact(ctx context.Context, params artifactParams) (ArtifactChunk, error) {
	if !validArtifactRef(params.Artifact) || params.Offset < 0 || params.Offset >= params.Artifact.Size || params.Limit < 1 || params.Limit > MaxArtifactChunkBytes {
		return ArtifactChunk{}, errInvalidArtifact
	}
	chunk, err := h.artifacts.Read(ctx, params.Request, params.Artifact, params.Offset, params.Limit)
	if err != nil || !validArtifactChunk(chunk, params.Artifact, params.Offset, params.Limit) {
		return ArtifactChunk{}, errInvalidArtifact
	}
	return chunk, nil
}

func (h *handler) acknowledgeArtifact(ctx context.Context, params artifactParams) (Receipt, error) {
	if !validArtifactRef(params.Artifact) || params.Receipt.Digest != params.Artifact.Digest {
		return Receipt{}, errInvalidArtifact
	}
	if err := h.artifacts.Acknowledge(ctx, params.Request, params.Artifact, params.Receipt); err != nil {
		return Receipt{}, err
	}
	return params.Receipt, nil
}

func validArtifactChunk(chunk ArtifactChunk, ref ArtifactRef, offset, limit int) bool {
	end := offset + len(chunk.Data)
	return chunk.ArtifactRef == ref && chunk.Offset == offset && len(chunk.Data) > 0 && len(chunk.Data) <= limit &&
		end <= ref.Size && chunk.EOF == (end == ref.Size)
}
