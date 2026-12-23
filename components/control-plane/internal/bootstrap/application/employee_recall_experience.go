package application

import (
	"context"
	"errors"
	"fmt"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"slices"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	learning "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

func (r *recallProjection) authorizeSource(ctx context.Context, source learning.Source) (learning.ResolvedSource, error) {
	if value, ok := r.resolved[source]; ok {
		return value, nil
	}
	if r.denied[source] {
		return learning.ResolvedSource{}, employee.ErrForbidden
	}
	value, err := r.reader.sources.Resolve(ctx, r.p, source)
	if recallDenied(err) {
		r.denied[source] = true
		return value, employee.ErrForbidden
	}
	if err != nil {
		if errors.Is(err, employee.ErrSourceRuntimeUnavailable) {
			return value, errors.Join(employee.ErrUnavailable, employee.ErrSourceRuntimeUnavailable)
		}
		return value, employee.ErrUnavailable
	}
	r.resolved[source] = value
	return value, nil
}
func (r *recallProjection) evidenceIndex(ctx context.Context, emp string) (map[string]learning.Evidence, error) {
	if value, ok := r.evidence[emp]; ok {
		return value, nil
	}
	values, err := r.reader.learning.RecallEvidence(ctx, r.p, emp)
	if err != nil {
		return nil, err
	}
	out := map[string]learning.Evidence{}
	for _, value := range values {
		out[value.ID] = value
	}
	r.evidence[emp] = out
	return out, nil
}
func unavailableSelection(id string, revision uint64, state string) learning.RecallSelection {
	return learning.RecallSelection{Kind: "experience", ID: id, Revision: revision, Title: "", SourceState: state, Verification: &learning.RecallVerification{State: "not_recorded"}, Sources: []learning.RecallEvidence{}}
}
func (r *recallProjection) experience(ctx context.Context, emp, id string, revision uint64) (learning.RecallSelection, error) {
	key := fmt.Sprintf("%s:%s:%d", emp, id, revision)
	if cached, ok := r.versions[key]; ok {
		return cached, nil
	}
	value, found, err := r.reader.learning.RecallVersion(ctx, r.p, emp, id, revision)
	if err != nil {
		return learning.RecallSelection{}, err
	}
	if !found {
		result := unavailableSelection(id, revision, "not_recorded")
		r.versions[key] = result
		return result, nil
	}
	result, err := r.projectExperience(ctx, emp, value)
	if err != nil {
		return result, err
	}
	r.versions[key] = result
	return result, nil
}
func (r *recallProjection) projectExperience(ctx context.Context, emp string, v learning.StoredExperience) (learning.RecallSelection, error) {
	x := v.Experience
	if err := r.authorizeVersion(ctx, v); recallDenied(err) {
		return unavailableSelection(x.ID, x.Revision, "unavailable"), nil
	} else if err != nil {
		return learning.RecallSelection{}, err
	}
	sources, state, err := r.experienceSources(ctx, emp, v)
	if recallDenied(err) {
		return unavailableSelection(x.ID, x.Revision, "unavailable"), nil
	}
	if err != nil {
		return learning.RecallSelection{}, err
	}
	result := learning.RecallSelection{Kind: "experience", ID: x.ID, Revision: x.Revision, Title: x.Title, Content: x.Content, ExperienceKind: x.Kind, State: x.State, SourceState: state, Reason: "scope_active", Sources: sources}
	result.Verification = &learning.RecallVerification{State: r.verification(v, sources)}
	if result.Verification.State == "validated" {
		result.Verification.ValidationWorkIDs = append([]string(nil), v.ValidationWorks...)
	}
	return result, nil
}
func (r *recallProjection) authorizeVersion(ctx context.Context, v learning.StoredExperience) error {
	if v.Experience.WorkspaceID != "" && !r.p.CanAccessWorkspace(v.Experience.WorkspaceID) {
		return employee.ErrForbidden
	}
	if err := r.authorizeAudience(ctx, v.Experience); err != nil {
		return err
	}
	for _, source := range v.Sources {
		if _, err := r.authorizeSource(ctx, source); err != nil {
			return err
		}
	}
	return nil
}
func (r *recallProjection) experienceSources(ctx context.Context, emp string, v learning.StoredExperience) ([]learning.RecallEvidence, string, error) {
	index, err := r.evidenceIndex(ctx, emp)
	if err != nil {
		return nil, "", err
	}
	sources := []learning.RecallEvidence{}
	state := "available"
	for _, id := range v.Experience.EvidenceIDs {
		evidence, ok := index[id]
		if !ok {
			state = "not_recorded"
			continue
		}
		if _, err = r.authorizeSource(ctx, evidence.Source); err != nil {
			return nil, "", err
		}
		role := "source"
		if slices.Contains(v.ValidationWorks, evidence.WorkID) {
			role = "validation"
		}
		sources = append(sources, learning.RecallEvidence{ID: id, WorkID: evidence.WorkID, Source: evidence.Source, Outcome: evidence.Outcome, TestsExecuted: evidence.TestsExecuted, CapturedAt: recallEvidenceTime(evidence.CapturedAt), Role: role})
	}
	return sources, state, nil
}
func (r *recallProjection) verification(v learning.StoredExperience, sources []learning.RecallEvidence) string {
	if v.Experience.Kind == "instruction" {
		return "instruction"
	}
	if v.LastCommandID != "" && len(v.ValidationWorks) == 0 {
		return "not_recorded"
	}
	if len(v.ValidationWorks) == 0 {
		return "pending"
	}
	if !recallHasSourceWork(sources) {
		return "not_recorded"
	}
	for _, work := range v.ValidationWorks {
		if !r.validValidationWork(work, sources) {
			return "not_recorded"
		}
	}
	return "validated"
}
func recallHasSourceWork(sources []learning.RecallEvidence) bool {
	for _, source := range sources {
		if source.Role == "source" && source.WorkID != "" {
			return true
		}
	}
	return false
}
func (r *recallProjection) validValidationWork(work string, sources []learning.RecallEvidence) bool {
	for _, source := range sources {
		if source.WorkID == work && source.Role == "source" {
			return false
		}
	}
	for _, source := range sources {
		if source.WorkID == work && source.Role == "validation" && validRecallValidation(source, r.resolved[source.Source]) {
			return true
		}
	}
	return false
}
func validRecallValidation(source learning.RecallEvidence, resolved learning.ResolvedSource) bool {
	// 当前 Resolve 只确认引用仍可访问；验证结果使用精确历史版本保存的证据，不能被后续 delivery 改写。
	return source.WorkID == resolved.WorkID && source.Outcome == "success" && source.TestsExecuted
}
func recallEvidenceTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return &value
}

func (r *recallProjection) authorizeAudience(ctx context.Context, v employee.Experience) error {
	if v.AudienceKind != "group" {
		return nil
	}
	authority, ok := r.reader.sources.(interface {
		AuthorizeAudience(context.Context, iam.Principal, string, string) error
	})
	if !ok {
		return employee.ErrUnavailable
	}
	return authority.AuthorizeAudience(ctx, r.p, v.AudienceKind, v.AudienceID)
}
