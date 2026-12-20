package llmgateway

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/credentialdelivery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway/keymanagement"
)

func (job keyReconciliation) label(d keyDelivery) string {
	id := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%d", job.installation, d.gatewayID, d.subjectID, d.generation)))
	if job.config.Provider == "apigo" && job.config.MemberID != "" {
		return fmt.Sprintf("fu-%s-%x", d.subjectID, id[:12])
	}
	return fmt.Sprintf("fu-%x", id[:13])
}

func (job keyReconciliation) acquireGrant(ctx context.Context, backend keymanagement.Backend, d *keyDelivery, email string) (credentialdelivery.Grant, bool, error) {
	if err := job.registry.authorizePersonalCredentials(ctx, d.subjectID); err != nil {
		return credentialdelivery.Grant{}, false, err
	}
	if err := job.prepareProvision(ctx, backend, d); err != nil {
		return credentialdelivery.Grant{}, false, err
	}
	if d.credentialRevision > 0 && !d.replacing {
		return credentialdelivery.Grant{}, false, job.restore(ctx, backend, d)
	}
	if err := job.registry.CheckManagedGateway(ctx, d.gatewayID, job.config.inferenceURL); err != nil {
		return credentialdelivery.Grant{}, false, err
	}
	if d.ciphertext == "" {
		if err := job.prepareDelivery(ctx, backend, d, email); err != nil || d.ciphertext == "" {
			return credentialdelivery.Grant{}, false, err
		}
	}
	secret, err := job.registry.keys.Unwrap(ctx, d.keyVersion, d.ciphertext, job.secretAAD(*d))
	if err != nil {
		return credentialdelivery.Grant{}, false, ErrSecretUnavailable
	}
	return credentialdelivery.Grant{KeyID: d.keyID, Secret: string(secret), Generation: d.generation}, true, nil
}

func (job keyReconciliation) prepareProvision(ctx context.Context, backend keymanagement.Backend, d *keyDelivery) error {
	if job.config.Provider == "apigo" && d.suspended && d.ciphertext != "" {
		if err := job.adoptSuspendedApiGoDelivery(ctx, d); err != nil {
			return err
		}
	}
	if err := job.checkLocalCredential(ctx, backend, d); err != nil {
		return err
	}
	if job.config.Provider == "apigo" && job.config.Enabled && d.suspended && d.credentialRevision > 0 {
		return job.beginApiGoReplacement(ctx, d)
	}
	return nil
}

func (job keyReconciliation) checkLocalCredential(ctx context.Context, backend keymanagement.Backend, d *keyDelivery) error {
	head, err := job.registry.repository.GetCredential(ctx, d.subjectID, d.gatewayID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	// 本地写入后回执丢失时，暂存密文让 EnsureManagedCurrent 认领同一份 Key。
	if head.Revision == d.credentialRevision || d.ciphertext != "" {
		return nil
	}
	if !d.hasRemoteAttempt() {
		return ErrRevisionConflict
	}
	return errors.Join(ErrRevisionConflict, job.suspend(ctx, backend, d))
}

func (job keyReconciliation) restore(ctx context.Context, backend keymanagement.Backend, d *keyDelivery) error {
	if !d.suspended || !job.config.Enabled {
		return nil
	}
	if err := backend.SetEnabled(ctx, d.keyID, true); err != nil {
		return err
	}
	d.suspended = false
	return nil
}

func (job keyReconciliation) prepareDelivery(ctx context.Context, backend keymanagement.Backend, d *keyDelivery, email string) error {
	if d.suspended {
		if err := job.resetAttempt(ctx, d); err != nil {
			return err
		}
	}
	if d.retiring {
		return job.retire(ctx, backend, d)
	}
	if apiGo, ok := backend.(*keymanagement.ApiGoClient); ok {
		bound, err := job.bindApiGoMember(ctx, apiGo, d, email)
		if err != nil {
			return err
		}
		backend = bound
	}
	key, err := backend.Find(ctx, job.label(*d))
	if errors.Is(err, keymanagement.ErrNotFound) {
		return job.create(ctx, backend, d)
	}
	if err != nil {
		return err
	}
	if d.keyID != "" && d.keyID != key.ID {
		return keymanagement.ErrAmbiguous
	}
	d.keyID = key.ID
	return job.recover(ctx, backend, d, key)
}

func (job keyReconciliation) create(ctx context.Context, backend keymanagement.Backend, d *keyDelivery) error {
	previouslyAttempted := d.attempted
	if previouslyAttempted && !job.canReplayCreation() {
		return keymanagement.ErrOutcomeUnknown
	}
	d.attempted = true
	if err := job.store.saveKeyDelivery(ctx, *d); err != nil {
		return err
	}
	key, err := backend.Create(ctx, job.label(*d))
	if err != nil {
		if errors.Is(err, keymanagement.ErrInvalid) || errors.Is(err, keymanagement.ErrUnauthenticated) {
			d.attempted = previouslyAttempted
		}
		return err
	}
	if key.ID == "" {
		// New API 回应创建成功后只确认动作，由下一次按稳定名称定位和读取。
		return nil
	}
	d.keyID = key.ID
	return job.stage(ctx, d, key)
}

func (job keyReconciliation) recover(ctx context.Context, backend keymanagement.Backend, d *keyDelivery, key keymanagement.Key) error {
	if !key.Enabled {
		// 该凭据尚未交付。人工停用可见时保留冲突，避免覆盖上游决定。
		return ErrRevisionConflict
	}
	if job.canReplayCreation() {
		replayed, err := backend.Create(ctx, job.label(*d))
		if err != nil {
			return err
		}
		if key.ID != replayed.ID {
			return keymanagement.ErrAmbiguous
		}
		return job.stage(ctx, d, replayed)
	}
	if reader := job.revealer(backend); reader != nil {
		secret, err := reader.Reveal(ctx, key.ID)
		if err != nil {
			return err
		}
		key.Secret = secret
		return job.stage(ctx, d, key)
	}
	return job.retire(ctx, backend, d)
}

func (job keyReconciliation) revealer(backend keymanagement.Backend) keymanagement.Revealer {
	switch job.config.Provider {
	case "new-api", "one-api":
		reader, _ := backend.(keymanagement.Revealer)
		return reader
	default:
		return nil
	}
}

// retire 先持久记录停用意图。请求超时或进程退出后继续停用已确认的旧 Key。
func (job keyReconciliation) retire(ctx context.Context, backend keymanagement.Backend, d *keyDelivery) error {
	d.retiring = true
	if err := job.store.saveKeyDelivery(ctx, *d); err != nil {
		return err
	}
	if err := backend.SetEnabled(ctx, d.keyID, false); err != nil && !errors.Is(err, keymanagement.ErrNotFound) {
		return err
	}
	return job.resetAttempt(ctx, d)
}

func (job keyReconciliation) stage(ctx context.Context, d *keyDelivery, key keymanagement.Key) error {
	if !key.Enabled || !validManagedSecret(key.Secret) {
		return keymanagement.ErrOutcomeUnknown
	}
	ciphertext, err := job.registry.keys.Wrap(ctx, []byte(key.Secret), job.secretAAD(*d))
	if err != nil {
		return err
	}
	d.ciphertext, d.keyVersion = ciphertext, job.registry.keys.Version()
	return job.store.saveKeyDelivery(ctx, *d)
}

func (job keyReconciliation) suspend(ctx context.Context, backend keymanagement.Backend, d *keyDelivery) error {
	if d.suspended {
		return nil
	}
	if d.keyID == "" && d.attempted {
		key, err := backend.Find(ctx, job.label(*d))
		if errors.Is(err, keymanagement.ErrNotFound) {
			return keymanagement.ErrOutcomeUnknown
		}
		if err != nil {
			return err
		}
		d.keyID = key.ID
	}
	if d.keyID != "" {
		err := job.disableForSuspension(ctx, backend, d)
		if err != nil && !errors.Is(err, keymanagement.ErrNotFound) {
			return err
		}
	}
	d.suspended, d.suspending = true, false
	// ApiGo 换发前需要确认暂存 Key 是否已交付，才能安全更新个人凭据。
	if job.config.Provider != "apigo" {
		d.ciphertext, d.keyVersion = "", ""
	}
	return nil
}

func (job keyReconciliation) resetAttempt(ctx context.Context, d *keyDelivery) error {
	next := keyDelivery{gatewayID: d.gatewayID, subjectID: d.subjectID, remoteMemberID: d.remoteMemberID, generation: d.generation + 1}
	if err := job.store.saveKeyDelivery(ctx, next); err != nil {
		return err
	}
	*d = next
	return nil
}

func (job keyReconciliation) secretAAD(d keyDelivery) []byte {
	return []byte(fmt.Sprintf("llm-key-delivery\x00%s\x00%s\x00%s", d.gatewayID, d.subjectID, d.keyID))
}
