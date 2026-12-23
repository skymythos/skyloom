package nativereport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func digest(body []byte) string { sum := sha256.Sum256(body); return hex.EncodeToString(sum[:]) }

// Publish 固定本次显式交付的正文，不读取私人文件目录，也不新增模型执行。
func (s *Service) Publish(ctx context.Context, scope Scope, input Input) (Version, error) {
	input.Markdown += materialAppendix(input.Materials)
	if err := validate(scope, input); err != nil {
		return Version{}, err
	}
	if !imgateway.IsLarkProvider(scope.Provider) {
		// 版本号尚未分配，使用 int64 最大值预留完整标题空间。
		if _, err := TextMessage(input.Title, 1<<63-1, input.Markdown); err != nil {
			return Version{}, err
		}
	}
	if err := s.Authorize(ctx, scope); err != nil {
		return Version{}, err
	}
	body := []byte(input.Markdown)
	hash := digest(body)
	key := fmt.Sprintf("org/work-reports/%s/%s", scope.RootID, hash)
	if err := s.storeBody(ctx, scope, key, body, hash); err != nil {
		return Version{}, err
	}
	v, err := s.Store.Create(ctx, scope, input, key, hash)
	if err != nil {
		return Version{}, err
	}
	return s.deliver(ctx, v)
}

func (s *Service) Retry(ctx context.Context, id string) (Version, error) {
	v, err := s.Store.Get(ctx, id)
	if err != nil {
		return Version{}, err
	}
	return s.deliver(ctx, v)
}

func (s *Service) deliver(ctx context.Context, v Version) (result Version, finalErr error) {
	if err := s.Authorize(ctx, v.Scope); err != nil {
		return v, err
	}
	defer func() { result, finalErr = s.failure(ctx, result, finalErr) }()
	if v.State == "queued" {
		return v, nil
	}
	if v.State == "creating_unknown" {
		return v, ErrUnknown
	}
	if !imgateway.IsLarkProvider(v.Scope.Provider) {
		seq, err := s.Queue(ctx, v)
		if err != nil {
			return v, err
		}
		return s.Store.Advance(ctx, v.ID, "generated", "queued", "", "", seq)
	}
	native, err := s.Connect(ctx, v.Scope, v.Connection)
	if err != nil {
		return v, err
	}
	if v.State == "generated" {
		v, err = s.create(ctx, native, v)
		if err != nil {
			return v, err
		}
	}
	if err = s.Authorize(ctx, v.Scope); err != nil {
		return v, err
	}
	if err = native.EnsureRead(ctx, v); err != nil {
		return v, err
	}
	seq, err := s.Queue(ctx, v)
	if err != nil {
		return v, err
	}
	return s.Store.Advance(ctx, v.ID, "document_created", "queued", v.DocumentID, v.URL, seq)
}

func (s *Service) failure(ctx context.Context, v Version, err error) (Version, error) {
	if err == nil || v.ID == "" || v.State == "creating_unknown" || v.State == "queued" {
		return v, err
	}
	code := "report.publish_pending"
	if v.State == "generated" {
		code = "report.connection_unavailable"
	}
	if errors.Is(err, ErrPermission) {
		code = "report.group_read_permission_unverified"
	}
	if errors.Is(err, ErrCapabilities) {
		code = "report.mcp_capabilities_unavailable"
	}
	if errors.Is(err, ErrDocumentSize) {
		code = "report.document_payload_too_large"
	}
	if errors.Is(err, ErrMessageSize) {
		code = "report.message_payload_too_large"
	}
	result, saveErr := s.Store.Failure(context.WithoutCancel(ctx), v.ID, code)
	if saveErr != nil {
		return v, errors.Join(err, saveErr)
	}
	return result, err
}

func (s *Service) create(ctx context.Context, native Native, v Version) (Version, error) {
	body, err := s.Bodies.Get(ctx, v.BodyKey, 512<<10)
	if err != nil || digest(body) != v.Digest {
		return v, ErrConflict
	}
	if err = native.Validate(v, string(body)); err != nil {
		return v, err
	}
	v, err = s.Store.Advance(ctx, v.ID, "generated", "creating_unknown", "", "", 0)
	if err != nil {
		return v, err
	}
	doc, err := native.Create(ctx, v, string(body))
	if err != nil {
		return v, ErrUnknown
	}
	return s.Store.Advance(ctx, v.ID, "creating_unknown", "document_created", doc.ID, doc.URL, 0)
}

func validate(s Scope, i Input) error {
	if !imgateway.SupportsGroupCollection(s.Provider) || !present(s.RootID, s.OwnerID, s.GroupID, s.TopicID, s.ExternalChatID, s.InstallationID) || s.RequirementRevision < 1 {
		return ErrInvalid
	}
	if !validContent(i) {
		return ErrInvalid
	}
	if imgateway.IsLarkProvider(s.Provider) && !present(i.Connection.AssetID, i.Connection.Version, i.Connection.EnvironmentID) {
		return ErrInvalid
	}
	return nil
}

func present(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}

func validContent(i Input) bool {
	return present(i.CommandID, i.Title, i.Markdown) && len(i.CommandID) <= 200 && len(i.Title) <= 300 && len(i.Summary) <= 4000 && len(i.Markdown) <= 512<<10
}
