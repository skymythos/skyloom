package llmgateway

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway/keymanagement"
)

var errMissingApiGoMember = errors.New("ApiGo member is missing, ambiguous or no longer matches the delivery")

func (job keyReconciliation) canReplayCreation() bool {
	return job.config.Provider == "custom" || job.config.Provider == "apigo"
}

func (job keyReconciliation) bindApiGoMember(ctx context.Context, backend *keymanagement.ApiGoClient, d *keyDelivery, email string) (*keymanagement.ApiGoClient, error) {
	// 创建结果可能已在远端提交，重放必须沿用原成员与请求内容。
	if d.attempted && d.remoteMemberID != "" {
		return backend.ForMember(d.remoteMemberID), nil
	}
	memberID := job.config.MemberID
	var err error
	if memberID == "" {
		memberID, err = backend.ResolveMember(ctx, email)
	}
	switch {
	case errors.Is(err, keymanagement.ErrNotFound), errors.Is(err, keymanagement.ErrAmbiguous), errors.Is(err, keymanagement.ErrInvalid):
		return nil, errMissingApiGoMember
	case err != nil:
		return nil, err
	case d.memberBindingConflict(memberID):
		return nil, errMissingApiGoMember
	}
	if d.remoteMemberID != memberID {
		d.remoteMemberID = memberID
		if err := job.store.saveKeyDelivery(ctx, *d); err != nil {
			return nil, err
		}
	}
	return backend.ForMember(memberID), nil
}

func (d keyDelivery) memberBindingConflict(memberID string) bool {
	return d.remoteMemberID != "" && d.remoteMemberID != memberID && (d.credentialRevision > 0 || d.keyID != "")
}

// ApiGo 的工作区接口只能停用 Key。恢复账号时签发新 Key，并保留上次交付的版本用来 CAS。
func (job keyReconciliation) beginApiGoReplacement(ctx context.Context, d *keyDelivery) error {
	next := keyDelivery{
		gatewayID: d.gatewayID, subjectID: d.subjectID, remoteMemberID: d.remoteMemberID,
		generation: d.generation + 1, credentialRevision: d.credentialRevision, replacing: true,
	}
	if err := job.store.saveKeyDelivery(ctx, next); err != nil {
		return err
	}
	*d = next
	return nil
}

func (job keyReconciliation) disableForSuspension(ctx context.Context, backend keymanagement.Backend, d *keyDelivery) error {
	if job.config.Provider != "apigo" {
		return backend.SetEnabled(ctx, d.keyID, false)
	}
	// 停用响应可能丢失。恢复账号后必须先完成停用，再发下一代 Key。
	if !d.suspending {
		d.suspending = true
		if err := job.store.saveKeyDelivery(ctx, *d); err != nil {
			return err
		}
	}
	err := backend.SetEnabled(ctx, d.keyID, false)
	if !errors.Is(err, keymanagement.ErrNotFound) {
		return err
	}
	key, err := backend.Find(ctx, job.label(*d))
	if err != nil {
		return err
	}
	if key.ID != d.keyID || key.Enabled {
		return keymanagement.ErrOutcomeUnknown
	}
	return nil
}

// 个人凭据可能已写入，但交付回执还停留在暂存状态。仅认领精确匹配的 Key。
func (job keyReconciliation) adoptSuspendedApiGoDelivery(ctx context.Context, d *keyDelivery) error {
	current, err := job.registry.repository.GetCredential(ctx, d.subjectID, d.gatewayID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if checkManagedRevision(current.Revision, current.Configured, d.credentialRevision) == nil {
		return nil
	}
	value, err := job.registry.managedGatewaySnapshot(ctx, d.gatewayID, job.config.inferenceURL)
	if err != nil {
		return err
	}
	secret, err := job.registry.keys.Unwrap(ctx, d.keyVersion, d.ciphertext, job.secretAAD(*d))
	if err != nil {
		return ErrSecretUnavailable
	}
	matched, err := job.registry.existingManagedCurrent(ctx, value, current, SetCredentialRequest{
		GatewayID: d.gatewayID, APIKey: string(secret), ExpectedRevision: d.credentialRevision,
	})
	if err != nil {
		return err
	}
	if matched {
		d.credentialRevision = current.Revision
	}
	return nil
}
