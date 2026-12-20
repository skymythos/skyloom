package personalmemory

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

// processEvidence 使用原业务 Outbox 的重试；只存来源引用和交付结果，不另建提炼队列。
func (r *StoreRepository) processEvidence(ctx context.Context, s *service, evidence MemoryEvidence, job DistillationJob) error {
	recStore := r.records
	scoped := &StoreRepository{store: r.store, records: recStore}
	var previous DistillationJob
	_, err := scoped.record(ctx, job.UserID, "deliveries", job.ID, &previous)
	if err == nil && previous.State == DistillationSucceeded {
		if !sameDeliveryEvidence(previous, evidence.ID) {
			return ErrRevisionConflict
		}
		return nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	evidence, err = r.prepareEvidence(ctx, s, evidence, job)
	if err != nil {
		return err
	}
	target := personalScope(job.UserID)
	if job.ProjectID != "" {
		target = projectmemory.StoreScope(projectmemory.Scope{UserID: job.UserID, WorkspaceID: job.WorkspaceID, ProjectID: job.ProjectID})
	}
	drafts, err := s.engine.Distill(ctx, DistillationRequest{Target: &target, Job: job, Evidence: []MemoryEvidence{evidence}})
	if err != nil {
		return err
	}
	for _, draft := range drafts {
		job.ResultRefs = append(job.ResultRefs, DistillationResultRef{ID: draft.NativeID, Title: draft.Title, Revision: draft.NativeRevision, ProjectID: job.ProjectID})
	}
	job.State, job.UpdatedAt = DistillationSucceeded, s.now()
	_, err = scoped.saveRecord(ctx, job.UserID, "deliveries", job.ID, job, 0)
	return err

}

func (r *StoreRepository) GetEvidence(ctx context.Context, user, id string) (MemoryEvidence, error) {
	var value MemoryEvidence
	_, err := r.record(ctx, user, "sources", id, &value)
	value.UserID = user
	return value, err
}

func (r *StoreRepository) prepareEvidence(ctx context.Context, s *service, evidence MemoryEvidence, job DistillationJob) (MemoryEvidence, error) {
	evidence.Source.WorkspaceID = job.WorkspaceID
	reference := evidence
	reference.Content = ""
	existing, sourceErr := r.GetEvidence(ctx, job.UserID, evidence.ID)
	if sourceErr == nil && existing.SHA256 != evidence.SHA256 {
		return evidence, ErrRevisionConflict
	}
	if sourceErr != nil && !errors.Is(sourceErr, ErrNotFound) {
		return evidence, sourceErr
	}
	if errors.Is(sourceErr, ErrNotFound) {
		if _, err := r.saveRecord(ctx, job.UserID, "sources", evidence.ID, reference, 0); err != nil {
			return evidence, err
		}
	}
	if evidence.Source.Kind == "conversation_ref" {
		if s.sourceLoader == nil {
			return evidence, ErrInvalid
		}
		var err error
		evidence.Content, err = s.sourceLoader.LoadEvidence(ctx, evidence)
		if err != nil {
			return evidence, err
		}
	}
	return evidence, nil
}

func sameDeliveryEvidence(job DistillationJob, id string) bool {
	return len(job.EvidenceIDs) == 1 && job.EvidenceIDs[0] == id
}
