package diagnosticexecution

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

// Service 通过私有正文存储与持久元数据共同受理；授权故障始终失败关闭。
type Service struct {
	Repository Repository
	Bodies     BodyStore
	Authorize  func(context.Context, Scope) error
	Retention  time.Duration
	Now        func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) allowed(ctx context.Context, scope Scope) error {
	if s == nil || s.Repository == nil || s.Bodies == nil || s.Authorize == nil {
		return ErrDenied
	}
	if !validScope(scope) {
		return ErrDenied
	}
	if err := s.Authorize(ctx, scope); err != nil {
		return ErrDenied
	}
	return nil
}

// Accept 在返回 ACK 前持久保存正文和元数据；ACK 丢失时原记录可按相同摘要恢复。
func (s *Service) Accept(ctx context.Context, request sandboxdiagnostic.Request, artifact sandboxdiagnostic.ExecutionArtifact) (sandboxdiagnostic.Receipt, error) {
	scope := ScopeOf(request)
	if err := s.allowed(ctx, scope); err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	record, err := validateArtifact(scope, artifact)
	if err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	if artifact.Phase == "terminal" {
		if err = s.validateTerminal(ctx, scope, record); err != nil {
			return sandboxdiagnostic.Receipt{}, err
		}
	}
	receipt, err := s.accept(ctx, scope, artifact, record.State)
	if err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	if err = s.allowed(ctx, scope); err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	if err = s.current(ctx, receipt); err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	return sandboxdiagnostic.Receipt{Digest: receipt.Digest}, nil
}

func (s *Service) accept(ctx context.Context, scope Scope, artifact sandboxdiagnostic.ExecutionArtifact, state string) (Receipt, error) {
	id := receiptID(scope, artifact.ExecutionID, artifact.Phase)
	existing, err := s.Repository.Get(ctx, id)
	if err == nil {
		if existing.State == "revoked" || !existing.ExpiresAt.After(s.now()) {
			return Receipt{}, ErrDenied
		}
		if existing.Digest != artifact.Digest {
			return Receipt{}, ErrConflict
		}
		return s.writeBody(ctx, existing, artifact.Body)
	}
	if !errors.Is(err, ErrNotFound) {
		return Receipt{}, err
	}
	retention, err := retentionPeriod(s.Retention)
	if err != nil {
		return Receipt{}, err
	}
	ref := "org/diagnostic-executions/" + id + "/" + artifact.Digest + ".json"
	now := s.now()
	pending := "none"
	if artifact.Phase == "terminal" {
		pending = "pending"
	}
	receipt, err := s.Repository.Insert(ctx, Receipt{ID: id, Scope: scope, ExecutionID: artifact.ExecutionID, Phase: artifact.Phase, Digest: artifact.Digest, BodyRef: ref, State: state, CreatedAt: now, ExpiresAt: now.Add(retention), LearningState: pending})
	if err != nil {
		return Receipt{}, err
	}
	return s.writeBody(ctx, receipt, artifact.Body)
}

func (s *Service) writeBody(ctx context.Context, receipt Receipt, body []byte) (Receipt, error) {
	// 先预留唯一摘要和对象引用，上传或进程中断后仍可恢复，也不会遗留无治理引用的冲突对象。
	if receipt.Ready {
		return receipt, nil
	}
	uploadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	digest, err := s.Bodies.Put(uploadCtx, receipt.BodyRef, body, "application/json")
	if err != nil {
		return Receipt{}, err
	}
	if digest != receipt.Digest {
		return Receipt{}, ErrConflict
	}
	if err = s.allowed(ctx, receipt.Scope); err != nil {
		return Receipt{}, err
	}
	return s.Repository.MarkReady(ctx, receipt.ID, receipt.Digest, s.now())
}

func (s *Service) validateTerminal(ctx context.Context, scope Scope, terminal codemode.Record) error {
	_, body, err := s.Read(ctx, scope, terminal.ID, "accepted")
	if err != nil {
		return err
	}
	var accepted codemode.Record
	if json.Unmarshal(body, &accepted) != nil {
		return ErrInvalid
	}
	if accepted.Request.Code != terminal.Request.Code || string(accepted.Request.Input) != string(terminal.Request.Input) || accepted.Identity != terminal.Identity || accepted.RuntimeDigest != terminal.RuntimeDigest || accepted.SDKVersion != terminal.SDKVersion || !accepted.AcceptedAt.Equal(terminal.AcceptedAt) {
		return ErrConflict
	}
	return nil
}

func receiptID(scope Scope, executionID, phase string) string {
	raw, _ := json.Marshal(struct {
		Scope              Scope
		ExecutionID, Phase string
	}{scope, executionID, phase})
	return digestBytes(raw)
}

func digestBytes(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Read 每次重新授权、校验摘要；对象键不通过外部 API 暴露。
func (s *Service) Read(ctx context.Context, scope Scope, executionID, phase string) (Receipt, []byte, error) {
	if err := s.allowed(ctx, scope); err != nil {
		return Receipt{}, nil, err
	}
	receipt, err := s.Repository.Get(ctx, receiptID(scope, executionID, phase))
	if err != nil {
		return Receipt{}, nil, err
	}
	if !readableReceipt(receipt, scope, s.now()) {
		return Receipt{}, nil, ErrDenied
	}
	body, err := s.Bodies.Get(ctx, receipt.BodyRef, MaxBodyBytes)
	if err != nil {
		return Receipt{}, nil, err
	}
	if digestBytes(body) != receipt.Digest {
		return Receipt{}, nil, fmt.Errorf("%w: stored body digest", ErrConflict)
	}
	if err = s.allowed(ctx, scope); err != nil {
		return Receipt{}, nil, err
	}
	if err = s.current(ctx, receipt); err != nil {
		return Receipt{}, nil, err
	}
	return receipt, body, nil
}

func (s *Service) current(ctx context.Context, receipt Receipt) error {
	current, err := s.Repository.Get(ctx, receipt.ID)
	if err != nil {
		return err
	}
	if current.State == "revoked" || current.Digest != receipt.Digest || !current.ExpiresAt.After(s.now()) {
		return ErrDenied
	}
	return nil
}

// List 仅返回一个完整授权范围的有界元数据，不读取正文。
func (s *Service) List(ctx context.Context, scope Scope, executionID string, limit int) ([]Receipt, error) {
	if err := s.allowed(ctx, scope); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	receipts, err := s.Repository.List(ctx, scope, executionID, limit)
	if err != nil {
		return nil, err
	}
	visible := make([]Receipt, 0, len(receipts))
	for _, receipt := range receipts {
		if receipt.Scope == scope && receipt.State != "revoked" && receipt.ExpiresAt.After(s.now()) {
			visible = append(visible, receipt)
		}
	}
	if err = s.allowed(ctx, scope); err != nil {
		return nil, err
	}
	return visible, nil
}
