// Package nativereport 保存 Work 的固定报告版本，独立确认原生文档权限和群投递。
package nativereport

import (
	"context"
	"encoding/json"
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"time"
)

var (
	ErrInvalid      = errors.New("report.invalid")
	ErrConflict     = errors.New("report.conflict")
	ErrForbidden    = errors.New("report.forbidden")
	ErrUnknown      = errors.New("report.document_creation_unknown")
	ErrPermission   = errors.New("report.group_read_permission_unverified")
	ErrCapabilities = errors.New("report.mcp_capabilities_unavailable")
	ErrDocumentSize = errors.New("report.document_payload_too_large")
	ErrMessageSize  = errors.New("report.message_payload_too_large")
)

type Connection struct {
	AssetID       string `json:"assetId"`
	Version       string `json:"version"`
	EnvironmentID string `json:"environmentId"`
}

// Scope 只由当前 Work 和原始群执行回执恢复，模型不能选择任意发布群。
type Scope struct {
	MaterialInputID, MaterialDigest                            string
	RootID, OwnerID, WorkspaceID, GroupID, TopicID, EmployeeID string
	InvocationID, SnapshotID                                   string
	CutoffSeq                                                  int64
	Provider, InstallationID, ExternalChatID                   string
	APIDomain                                                  string
	RequirementRevision                                        int64
	MaterialRevision                                           int64
}

type Input struct {
	Citations  []gc.MaterialCitation `json:"citations,omitempty"`
	Materials  *gc.MaterialSummary   `json:"-"`
	CommandID  string                `json:"commandId"`
	Title      string                `json:"title"`
	Summary    string                `json:"summary"`
	Markdown   string                `json:"markdown"`
	Connection Connection            `json:"connection"`
}

type Version struct {
	Materials           *gc.MaterialSummary `json:"materials,omitempty"`
	ID                  string              `json:"id"`
	RootID              string              `json:"rootId"`
	Number              int64               `json:"version"`
	RequirementRevision int64               `json:"requirementRevision"`
	Title               string              `json:"title"`
	Summary             string              `json:"summary"`
	Digest              string              `json:"digest"`
	BodyKey             string              `json:"-"`
	Scope               Scope               `json:"-"`
	Connection          Connection          `json:"-"`
	State               string              `json:"state"`
	DocumentID          string              `json:"documentId,omitempty"`
	URL                 string              `json:"url,omitempty"`
	DeliverySeq         int64               `json:"-"`
	DeliveryState       string              `json:"deliveryState,omitempty"`
	FailureCode         string              `json:"failureCode,omitempty"`
	CreatedAt           time.Time           `json:"createdAt"`
}

type Bodies interface {
	Put(context.Context, string, []byte, string) (string, error)
	Get(context.Context, string, int64) ([]byte, error)
}

type Store interface {
	Create(context.Context, Scope, Input, string, string) (Version, error)
	Get(context.Context, string) (Version, error)
	Advance(context.Context, string, string, string, string, string, int64) (Version, error)
	Failure(context.Context, string, string) (Version, error)
}

type Caller interface {
	Call(context.Context, string, any) (json.RawMessage, error)
}

type Document struct{ ID, URL string }

type Native interface {
	Validate(Version, string) error
	Create(context.Context, Version, string) (Document, error)
	EnsureRead(context.Context, Version) error
}

type Service struct {
	Store     Store
	Bodies    Bodies
	Authorize func(context.Context, Scope) error
	Connect   func(context.Context, Scope, Connection) (Native, error)
	Queue     func(context.Context, Version) (int64, error)
}
