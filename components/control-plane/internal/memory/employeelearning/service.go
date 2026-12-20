package employeelearning

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

type Config struct {
	RuntimeDisabled        bool
	Records                projectmemory.Backend
	Memory                 store.Store
	Employees              Employees
	Sources                Sources
	Distiller              personalmemory.Distiller
	Publisher              Publisher
	Planner                SemanticPlanner
	Now                    func() time.Time
	AutomaticSkillMinWorks int
	AutomaticRoleMinWorks  int
}
type Service struct{ cfg Config }

func New(cfg Config) (*Service, error) {
	if cfg.Records == nil || cfg.Memory == nil || cfg.Employees == nil || cfg.Sources == nil || cfg.Distiller == nil {
		return nil, employee.ErrInvalid
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.AutomaticSkillMinWorks == 0 {
		cfg.AutomaticSkillMinWorks = 2
	}
	if cfg.AutomaticRoleMinWorks == 0 {
		cfg.AutomaticRoleMinWorks = 3
	}
	if cfg.AutomaticSkillMinWorks < 2 || cfg.AutomaticRoleMinWorks < cfg.AutomaticSkillMinWorks {
		return nil, employee.ErrInvalid
	}
	return &Service{cfg}, nil
}
func stable(parts ...string) string {
	b, _ := json.Marshal(parts)
	v := sha256.Sum256(b)
	return hex.EncodeToString(v[:])
}

// scope 是业务记录命名空间，不能用于 IAM；真实 scope 保留在证据和经验中并逐项核验。
func scope(p iam.Principal, emp, kind string) projectmemory.Scope {
	return projectmemory.Scope{UserID: p.SubjectID, WorkspaceID: kind, ProjectID: stable(emp)}
}
func (s *Service) access(ctx context.Context, p iam.Principal, id string, ws string) error {
	if p.SubjectID == "" || p.IsService() || p.Status != iam.UserActive || ws != "" && !p.CanAccessWorkspace(ws) {
		return employee.ErrForbidden
	}
	_, err := s.cfg.Employees.Get(ctx, p, id, employee.ExecutionScope{WorkspaceID: ws})
	return err
}
func (s *Service) list(ctx context.Context, p iam.Principal, emp, kind string) ([]api.ProjectMemory, error) {
	if kind == "experience" {
		return s.listExperience(ctx, p, emp)
	}
	return s.cfg.Records.ListProjectMemories(ctx, scope(p, emp, kind), true)
}
func (s *Service) save(ctx context.Context, p iam.Principal, emp, kind, id, title, key string, revision uint64, value any) (api.ProjectMemory, error) {
	if kind == "experience" {
		stored, ok := value.(StoredExperience)
		if !ok {
			return api.ProjectMemory{}, employee.ErrInvalid
		}
		return s.saveExperience(ctx, p, emp, id, stored, revision)
	}
	b, err := json.Marshal(value)
	if err != nil {
		return api.ProjectMemory{}, err
	}
	sc := scope(p, emp, kind)
	v, err := s.cfg.Records.ApplyProjectMemory(ctx, projectmemory.Command{Operation: "project.memory.upsert", Scope: sc, ExpectedRevision: revision, IdempotencyKey: stable(kind, key), Memory: api.ProjectMemory{ID: id, ProjectID: sc.ProjectID, Title: title, Content: string(b)}})
	return v, mapError(err)
}
func mapError(err error) error {
	switch {
	case errors.Is(err, projectmemory.ErrConflict):
		return employee.ErrRevisionConflict
	case errors.Is(err, projectmemory.ErrInvalid):
		return employee.ErrInvalid
	case errors.Is(err, projectmemory.ErrNotFound):
		return employee.ErrNotFound
	}
	return err
}

// Capture 先检查真实来源，再幂等记录；失败、取消和未知结果不被计为成功验证。
func (s *Service) Capture(ctx context.Context, p iam.Principal, emp string, source Source) (Evidence, error) {
	return s.capture(ctx, p, emp, source, 0)
}
func (s *Service) capture(ctx context.Context, p iam.Principal, emp string, source Source, attempt int) (Evidence, error) {
	if attempt >= 3 {
		return Evidence{}, employee.ErrRevisionConflict
	}
	if err := s.access(ctx, p, emp, source.WorkspaceID); err != nil {
		return Evidence{}, err
	}
	resolved, err := s.cfg.Sources.Resolve(ctx, p, source)
	if err != nil {
		return Evidence{}, err
	}
	if resolved.Unconfirmed {
		return Evidence{}, employee.ErrNotReady
	}
	if resolved.EmployeeID != "" && resolved.EmployeeID != emp {
		return Evidence{}, employee.ErrForbidden
	}
	if !slices.Contains([]string{"success", "failure", "cancelled", "unknown", "correction"}, resolved.Outcome) {
		return Evidence{}, employee.ErrInvalid
	}
	if err := validateExecutableSource(source, resolved.Executable); err != nil {
		return Evidence{}, err
	}
	fingerprint := sourceFingerprint(emp, source, resolved)
	id := evidenceID(emp, source)
	items, err := s.list(ctx, p, emp, "evidence")
	if err != nil {
		return Evidence{}, err
	}
	for _, v := range items {
		if v.ID == id {
			var old Evidence
			if json.Unmarshal([]byte(v.Content), &old) != nil {
				return Evidence{}, employee.ErrUnavailable
			}
			if old.Fingerprint != fingerprint {
				return Evidence{}, employee.ErrIdempotencyConflict
			}
			return old, nil
		}
	}
	association := "resolved"
	if resolved.WorkID == "" {
		association = "unresolved"
	}
	e := Evidence{Executable: cloneExecutable(resolved.Executable), Fingerprint: fingerprint, WorkAssociation: association, ID: id, EmployeeID: emp, WorkID: resolved.WorkID, Source: source, Outcome: resolved.Outcome, TestsExecuted: resolved.TestsExecuted, CapturedAt: s.cfg.Now().UTC()}
	_, err = s.save(ctx, p, emp, "evidence", id, "工作证据", id, 0, e)
	if errors.Is(err, employee.ErrRevisionConflict) {
		return s.capture(ctx, p, emp, source, attempt+1)
	}
	if err != nil {
		return Evidence{}, err
	}
	return e, nil
}

// Distill 不会把模型候选声明为已验证；候选的下一次真实应用由 ValidateApplication 单独证明。
func (s *Service) Distill(ctx context.Context, p iam.Principal, emp string, e Evidence) error {
	if s.cfg.RuntimeDisabled {
		return personalmemory.ErrMemoryDisabled
	}
	if e.EmployeeID != emp {
		return employee.ErrForbidden
	}
	if err := s.access(ctx, p, emp, e.Source.WorkspaceID); err != nil {
		return err
	}
	r, err := s.cfg.Sources.Resolve(ctx, p, e.Source)
	if err != nil {
		return err
	}
	if r.Unconfirmed {
		return nil
	}
	if !evidenceMatches(emp, e, r) {
		return employee.ErrRevisionConflict
	}
	if strings.TrimSpace(r.Text) == "" {
		return nil
	}
	job := personalmemory.DistillationJob{ID: e.ID, UserID: p.SubjectID, WorkspaceID: e.Source.WorkspaceID, ProjectID: e.Source.ProjectID, EvidenceIDs: []string{e.ID}}
	target := experienceScope(p.SubjectID, emp, employee.ExecutionScope{WorkspaceID: e.Source.WorkspaceID, ProjectID: e.Source.ProjectID, AudienceKind: e.Source.AudienceKind, AudienceID: e.Source.AudienceID})
	drafts, err := s.cfg.Distiller.Distill(ctx, personalmemory.DistillationRequest{TaskExecution: e.Source.TaskID != "" && e.Source.WorkNodeID != "", Target: &target, Metadata: map[string]any{"method_source": executableRevision(r.Executable)}, Job: job, Evidence: []personalmemory.MemoryEvidence{{ID: e.ID, UserID: p.SubjectID, WorkspaceID: e.Source.WorkspaceID, ProjectID: e.Source.ProjectID, ScopeID: e.Source.ConversationID, Title: "员工工作经验", Content: r.Text}}})
	if err != nil {
		return err
	}
	for _, draft := range drafts {
		if strings.TrimSpace(draft.Title) == "" || personalmemory.ValidateMemoryContent(draft.Title, draft.Content) != nil {
			continue
		}
		var saveErr error
		for attempt := 0; attempt < 3; attempt++ {
			saveErr = s.saveDraftExperience(ctx, p, emp, e, draft)
			if !errors.Is(saveErr, employee.ErrRevisionConflict) {
				break
			}
		}
		if saveErr != nil {
			return saveErr
		}
	}
	return nil
}

func (s *Service) saveDraftExperience(ctx context.Context, p iam.Principal, emp string, e Evidence, draft personalmemory.CandidateDraft) error {
	if draft.NativeID == "" {
		return employee.ErrInvalid
	}
	rows, err := s.listExperience(ctx, p, emp)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.ID == draft.NativeID {
			return nil
		}
	}
	value := StoredExperience{Experience: employee.Experience{ID: draft.NativeID, EmployeeID: emp, Title: draft.Title, Content: draft.Content, Kind: "method", State: "candidate", WorkspaceID: e.Source.WorkspaceID, ProjectID: e.Source.ProjectID, AudienceKind: e.Source.AudienceKind, AudienceID: e.Source.AudienceID, EvidenceIDs: []string{e.ID}, Executable: cloneExecutable(e.Executable)}, Sources: []Source{e.Source}}
	_, err = s.saveExperience(ctx, p, emp, draft.NativeID, value, 0)
	return err
}

func (s *Service) experiences(ctx context.Context, p iam.Principal, q employee.ExperienceQuery, history bool) ([]StoredExperience, error) {
	if err := s.audience(ctx, p, q.ExecutionScope); err != nil {
		return nil, err
	}
	if q.Scope != "" && q.Scope != "personal" && q.Scope != "workspace" && q.Scope != "project" {
		return nil, employee.ErrInvalid
	}
	if err := s.access(ctx, p, q.EmployeeID, q.WorkspaceID); err != nil {
		return nil, err
	}
	if q.EntryID != "" {
		var err error
		q.EntryID, err = s.experienceID(ctx, p, q.EmployeeID, q.EntryID, q.ExecutionScope)
		if err != nil {
			return nil, err
		}
	}
	items, err := s.list(ctx, p, q.EmployeeID, "experience")
	if err != nil {
		return nil, err
	}
	return s.filterExperience(ctx, p, q, history, items)
}

func (s *Service) filterExperience(ctx context.Context, p iam.Principal, q employee.ExperienceQuery, history bool, items []api.ProjectMemory) ([]StoredExperience, error) {
	out := []StoredExperience{}
	for _, item := range items {
		var value StoredExperience
		if json.Unmarshal([]byte(item.Content), &value) != nil {
			return nil, employee.ErrUnavailable
		}
		value.Experience.Revision = item.Revision
		if !matchesExperienceOwner(p, q, value) || !matchesExperienceQuery(q, value, history) {
			continue
		}
		available, err := s.experienceSourcesAvailable(ctx, p, value.Sources)
		if err != nil {
			return nil, err
		}
		if !available {
			continue
		}
		value, err = s.revalidateDiagnostic(ctx, p, value)
		if err != nil {
			return nil, err
		}
		if q.State == "" || q.State == value.Experience.State {
			value.Experience.PrivateSource = hasPrivatePublicationEvidence(value.Sources)
			out = append(out, value)
		}
	}
	return out, nil
}
func matchesExperienceOwner(p iam.Principal, q employee.ExperienceQuery, v StoredExperience) bool {
	x := v.Experience
	return audienceMatches(x.AudienceKind, x.AudienceID, q.AudienceKind, q.AudienceID) && x.EmployeeID == q.EmployeeID && (x.WorkspaceID == "" || p.CanAccessWorkspace(x.WorkspaceID))
}
func matchesExperienceQuery(q employee.ExperienceQuery, v StoredExperience, history bool) bool {
	x := v.Experience
	if !matchesExperienceLocation(q, x) {
		return false
	}
	if q.EntryID != "" && x.ID != q.EntryID || q.Kind != "" && x.Kind != q.Kind {
		return false
	}
	return history || !v.Excluded || q.State == "excluded"
}
func matchesExperienceLocation(q employee.ExperienceQuery, x employee.Experience) bool {
	if q.WorkspaceID != "" && x.WorkspaceID != "" && x.WorkspaceID != q.WorkspaceID {
		return false
	}
	if q.ProjectID != "" && x.ProjectID != "" && x.ProjectID != q.ProjectID {
		return false
	}
	return matchesExperienceLevel(q.Scope, x)
}
func matchesExperienceLevel(scope string, x employee.Experience) bool {
	switch scope {
	case "personal":
		return x.WorkspaceID == "" && x.ProjectID == ""
	case "workspace":
		return x.WorkspaceID != "" && x.ProjectID == ""
	case "project":
		return x.ProjectID != ""
	default:
		return true
	}
}
func (s *Service) experienceSourcesAvailable(ctx context.Context, p iam.Principal, sources []Source) (bool, error) {
	for _, source := range sources {
		resolved, err := s.cfg.Sources.Resolve(ctx, p, source)
		if err != nil {
			if errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) {
				return false, nil
			}
			return false, err
		}
		if resolved.Unconfirmed {
			return false, nil
		}
	}
	return true, nil
}

func (s *Service) Experience(ctx context.Context, p iam.Principal, q employee.ExperienceQuery) (employee.ExperiencePage, error) {
	return s.pageExperience(ctx, p, q)
}

func (s *Service) CorrectExperience(ctx context.Context, p iam.Principal, key string, q employee.CorrectExperienceRequest) (employee.Experience, error) {
	if err := s.audience(ctx, p, q.ExecutionScope); err != nil {
		return employee.Experience{}, err
	}
	if key == "" || strings.TrimSpace(q.Title) == "" || personalmemory.ValidateMemoryContent(q.Title, q.Content) != nil || q.ProjectID != "" && q.WorkspaceID == "" {
		return employee.Experience{}, employee.ErrInvalid
	}
	if e := s.access(ctx, p, q.EmployeeID, q.WorkspaceID); e != nil {
		return employee.Experience{}, e
	}
	id := q.EntryID
	if id == "" {
		id = stable(q.EmployeeID, "instruction", key)
	}
	return s.commitExperience(ctx, p, q.EmployeeID, id, "correct", key, q, q.ExpectedRevision, q.ExecutionScope, func(v *StoredExperience, _ time.Time) error {
		if v.Excluded {
			return employee.ErrNotFound
		}
		if v.Experience.ID != "" && (v.Experience.WorkspaceID != q.WorkspaceID || v.Experience.ProjectID != q.ProjectID || !audienceMatches(v.Experience.AudienceKind, v.Experience.AudienceID, q.AudienceKind, q.AudienceID)) {
			return employee.ErrForbidden
		}
		if v.Experience.ID == "" {
			v.Experience = employee.Experience{ID: id, EmployeeID: q.EmployeeID, Kind: "instruction", WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, AudienceKind: q.AudienceKind, AudienceID: q.AudienceID, EvidenceIDs: []string{}}
			v.Sources = []Source{}
		}
		v.Experience.Title = q.Title
		v.Experience.Content = q.Content
		v.Experience.State = "active"
		if v.Experience.Executable != nil {
			v.Experience.State = "candidate"
		}
		v.ValidationWorks = nil
		v.DiagnosticValidations = nil
		v.Experience.Generalized = false
		return nil
	})
}
func (s *Service) ExcludeExperience(ctx context.Context, p iam.Principal, key string, q employee.ExcludeExperienceRequest) (employee.Experience, error) {
	if err := s.audience(ctx, p, q.ExecutionScope); err != nil {
		return employee.Experience{}, err
	}
	if q.EntryID == "" || q.ExpectedRevision == 0 {
		return employee.Experience{}, employee.ErrInvalid
	}
	if e := s.access(ctx, p, q.EmployeeID, q.WorkspaceID); e != nil {
		return employee.Experience{}, e
	}
	return s.commitExperience(ctx, p, q.EmployeeID, q.EntryID, "exclude", key, q, q.ExpectedRevision, q.ExecutionScope, func(v *StoredExperience, _ time.Time) error {
		if v.Experience.ID == "" {
			return employee.ErrNotFound
		}
		if q.SourceRef != "" && !slices.Contains(v.Experience.EvidenceIDs, q.SourceRef) {
			return employee.ErrInvalid
		}
		v.Excluded = true
		v.Experience.State = "excluded"
		return nil
	})
}

// ValidateApplication 仅供可信执行回执消费者使用；loaded 而未 applied 时不修改候选。
func (s *Service) ValidateApplication(ctx context.Context, p iam.Principal, emp, id string, revision uint64, e Evidence, applied bool) error {
	if !applied {
		return nil
	}
	return s.validateApplication(ctx, p, emp, id, revision, revision, e)
}

func (s *Service) validateApplication(ctx context.Context, p iam.Principal, emp, id string, revision, proofRevision uint64, e Evidence) error {
	if e.EmployeeID != emp {
		return employee.ErrForbidden
	}
	r, err := s.cfg.Sources.Resolve(ctx, p, e.Source)
	if err != nil {
		return err
	}
	if !evidenceMatches(emp, e, r) {
		return employee.ErrRevisionConflict
	}
	v, err := s.applicationHead(ctx, p, emp, id, revision, e.Source)
	if err != nil {
		return err
	}
	method, err := s.applicationMethodRevision(ctx, p, emp, v, proofRevision)
	if err != nil {
		return err
	}
	if err := s.verifyApplication(ctx, p, method, e, r); err != nil {
		return err
	}
	if err := s.independentApplicationWork(ctx, p, v, e); err != nil {
		return err
	}
	return s.commitApplication(ctx, p, emp, id, revision, proofRevision, e, v)
}

type authorizedEvidence struct {
	Evidence Evidence
	Source   ResolvedSource
}

func (s *Service) Evidence(ctx context.Context, p iam.Principal, emp string) ([]Evidence, error) {
	items, _, err := s.authorizedEvidence(ctx, p, emp, nil, false)
	if err != nil {
		return nil, err
	}
	return evidenceValues(items), nil
}

// ReadableEvidence 读取当前可访问的工作证据，跳过个人 Sandbox 离线导致的不可读会话来源。
func (s *Service) ReadableEvidence(ctx context.Context, p iam.Principal, emp string) ([]Evidence, error) {
	items, _, err := s.authorizedEvidence(ctx, p, emp, nil, true)
	if err != nil {
		return nil, err
	}
	return evidenceValues(items), nil
}

func evidenceValues(items []authorizedEvidence) []Evidence {
	out := make([]Evidence, 0, len(items))
	for _, item := range items {
		out = append(out, item.Evidence)
	}
	return out
}

// authorizedEvidence 复用来源鉴权结果，展示正文只在本次读取中存在，不写入证据。
func (s *Service) authorizedEvidence(ctx context.Context, p iam.Principal, emp string, scope *employee.ExecutionScope, skipOfflineRuntime bool) ([]authorizedEvidence, bool, error) {
	if err := s.access(ctx, p, emp, ""); err != nil {
		return nil, false, err
	}
	items, err := s.list(ctx, p, emp, "evidence")
	if err != nil {
		return nil, false, err
	}
	out := []authorizedEvidence{}
	runtimeUnavailable := false
	for _, item := range items {
		resolved, keep, offline, itemErr := s.resolveEvidenceItem(ctx, p, emp, item, scope, skipOfflineRuntime)
		if itemErr != nil {
			return nil, false, itemErr
		}
		if offline {
			runtimeUnavailable = true
			continue
		}
		if keep {
			out = append(out, resolved)
		}
	}
	return out, runtimeUnavailable, nil
}

func (s *Service) resolveEvidenceItem(ctx context.Context, p iam.Principal, emp string, item api.ProjectMemory, scope *employee.ExecutionScope, skipOfflineRuntime bool) (authorizedEvidence, bool, bool, error) {
	v, err := decodeEvidence(item, emp)
	if err != nil {
		return authorizedEvidence{}, false, false, err
	}
	resolved, er := s.cfg.Sources.Resolve(ctx, p, v.Source)
	if er == nil {
		return authorizedEvidence{Evidence: v, Source: ResolvedSource{Title: resolved.Title, SourceTitle: resolved.SourceTitle, SourceUserName: resolved.SourceUserName, SourceMessageID: resolved.SourceMessageID}}, true, false, nil
	}
	if errors.Is(er, employee.ErrForbidden) || errors.Is(er, employee.ErrNotFound) {
		return authorizedEvidence{}, false, false, nil
	}
	if skipOfflineRuntime && errors.Is(er, employee.ErrSourceRuntimeUnavailable) {
		return authorizedEvidence{}, false, scope == nil || recordInScope(v, *scope), nil
	}
	return authorizedEvidence{}, false, false, er
}

func decodeEvidence(item api.ProjectMemory, emp string) (Evidence, error) {
	var v Evidence
	if json.Unmarshal([]byte(item.Content), &v) != nil {
		return Evidence{}, employee.ErrUnavailable
	}
	if v.EmployeeID != emp {
		return Evidence{}, employee.ErrForbidden
	}
	return v, nil
}
func (s *Service) WorkRecords(ctx context.Context, p iam.Principal, q employee.WorkRecordsQuery) (employee.WorkRecordsPage, error) {
	items, runtimeUnavailable, err := s.authorizedEvidence(ctx, p, q.EmployeeID, &q.ExecutionScope, true)
	if err != nil {
		return employee.WorkRecordsPage{}, err
	}
	out := employee.WorkRecordsPage{Items: []employee.WorkRecord{}}
	if runtimeUnavailable {
		out.UnavailableSources = []string{employee.PersonalSandboxSource}
	}
	for _, item := range items {
		if !recordInScope(item.Evidence, q.ExecutionScope) {
			continue
		}
		record := evidenceWorkRecord(item.Evidence)
		record.Title, record.SourceTitle = item.Source.Title, item.Source.SourceTitle
		record.SourceUserName, record.SourceMessageID = item.Source.SourceUserName, item.Source.SourceMessageID
		out.Items = append(out.Items, record)
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].UpdatedAt.After(out.Items[j].UpdatedAt) })
	out.Total = len(out.Items)
	size := q.Size
	if size <= 0 {
		size = 20
	}
	if size > 100 {
		return out, employee.ErrInvalid
	}
	start := max(0, q.Page-1) * size
	start = min(start, len(out.Items))
	out.Items = out.Items[start:min(start+size, len(out.Items))]
	return out, nil
}

// FeedbackWorkRecord 在反馈提交时按当前授权重新读取单条真实工作记录。
func (s *Service) FeedbackWorkRecord(ctx context.Context, p iam.Principal, employeeID, recordID string, scope employee.ExecutionScope) (employee.WorkRecord, error) {
	if recordID == "" {
		return employee.WorkRecord{}, employee.ErrInvalid
	}
	items, runtimeUnavailable, err := s.authorizedEvidence(ctx, p, employeeID, &scope, true)
	if err != nil {
		return employee.WorkRecord{}, err
	}
	var found *employee.WorkRecord
	for _, item := range items {
		if !recordInScope(item.Evidence, scope) {
			continue
		}
		record := evidenceWorkRecord(item.Evidence)
		if record.EvidenceID != recordID && record.WorkID != recordID {
			continue
		}
		if found == nil || record.UpdatedAt.After(found.UpdatedAt) {
			copy := record
			found = &copy
		}
	}
	if found == nil {
		if runtimeUnavailable {
			return employee.WorkRecord{}, errors.Join(employee.ErrUnavailable, employee.ErrSourceRuntimeUnavailable)
		}
		return employee.WorkRecord{}, employee.ErrNotFound
	}
	return *found, nil
}

func recordInScope(v Evidence, scope employee.ExecutionScope) bool {
	if !audienceMatches(v.Source.AudienceKind, v.Source.AudienceID, scope.AudienceKind, scope.AudienceID) {
		return false
	}
	return (scope.WorkspaceID == "" || v.Source.WorkspaceID == scope.WorkspaceID) && (scope.ProjectID == "" || v.Source.ProjectID == scope.ProjectID)
}

func evidenceWorkRecord(v Evidence) employee.WorkRecord {
	return employee.WorkRecord{DiagnosticExecutionID: v.Source.DiagnosticExecutionID, DiagnosticDelegationID: v.Source.DiagnosticDelegationID, EvidenceID: v.ID, DelegationID: v.Source.DelegationID, WorkID: v.WorkID, TaskID: v.Source.TaskID, WorkspaceID: v.Source.WorkspaceID, ConversationID: v.Source.ConversationID, TurnID: v.Source.TurnID, Outcome: v.Outcome, AudienceKind: v.Source.AudienceKind, AudienceID: v.Source.AudienceID, UpdatedAt: v.CapturedAt}
}

var _ employee.LearningPort = (*Service)(nil)
var _ employee.WorkRecordsPort = (*Service)(nil)

func audienceMatches(kind, id, requestedKind, requestedID string) bool {
	if kind == "group" || requestedKind == "group" {
		return kind == "group" && requestedKind == "group" && id != "" && id == requestedID
	}
	return id == "" && requestedID == ""
}
func (s *Service) audience(ctx context.Context, p iam.Principal, scope employee.ExecutionScope) error {
	if scope.AudienceKind != "" && scope.AudienceKind != "personal" && scope.AudienceKind != "group" || scope.AudienceKind == "group" && scope.AudienceID == "" {
		return employee.ErrInvalid
	}
	if scope.AudienceKind != "group" {
		if scope.AudienceID != "" {
			return employee.ErrInvalid
		}
		return nil
	}
	authorizer, ok := s.cfg.Sources.(interface {
		AuthorizeAudience(context.Context, iam.Principal, string, string) error
	})
	if !ok {
		return employee.ErrUnavailable
	}
	return authorizer.AuthorizeAudience(ctx, p, scope.AudienceKind, scope.AudienceID)
}

// 交付判定可以晚于Turn到达；幂等内容核对稳定来源与正文，当前tested状态每次单独读取。
func sourceFingerprint(emp string, source Source, resolved ResolvedSource) string {
	resolved.TestsExecuted = false
	raw, _ := json.Marshal(resolved)
	sourceRaw, _ := json.Marshal(source)
	return stable(emp, string(raw), string(sourceRaw), source.WorkspaceID, source.ProjectID, source.ConversationID, source.TurnID, source.AudienceKind, source.AudienceID)
}

// 仅方法抽象可泛化；明显携带来源地址或scope标识的正文仍保留原scope待更正，不复制业务定位信息。
func projectNeutralMethod(v employee.Experience, sources []Source, next Source) bool {
	if v.Kind != "method" {
		return false
	}
	text := v.Title + "\n" + v.Content
	for _, source := range append(append([]Source(nil), sources...), next) {
		for _, id := range []string{source.WorkspaceID, source.ProjectID, source.ConversationID, source.TurnID} {
			if len(id) >= 4 && strings.Contains(text, id) {
				return false
			}
		}
	}
	return true
}
