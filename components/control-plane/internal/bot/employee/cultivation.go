package employee

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const (
	CultivationMaterialMarkdown  = "markdown"
	CultivationMaterialLark      = "lark"
	CultivationMaterialKnowledge = "knowledge"

	CultivationTargetRole  = "role"
	CultivationTargetSkill = "skill"

	cultivationMaxMaterials = 40
	cultivationMaxMaterial  = 1 << 20
	cultivationMaxBody      = 2 << 20
	cultivationMaxChange    = 64 << 10
	cultivationMaxGuidance  = 16 << 10
)

// CultivationMaterial 只描述资料来源。在线引用不携带正文，服务端在准备和校验时按当前权限读取。
type CultivationMaterial struct {
	ID                string `json:"id"`
	Kind              string `json:"kind"`
	Name              string `json:"name"`
	Content           string `json:"content,omitempty"`
	URL               string `json:"url,omitempty"`
	KnowledgeBaseID   string `json:"knowledgeBaseId,omitempty"`
	DocumentID        string `json:"documentId,omitempty"`
	Available         bool   `json:"available"`
	UnavailableReason string `json:"unavailableReason,omitempty"`
}

// CultivationChange 是待审阅的角色或 Skill 改进；编辑后必须重新校验，应用只采用已选且已校验项。
type CultivationChange struct {
	ID               string         `json:"id"`
	Target           string         `json:"target"`
	Title            string         `json:"title"`
	Before           string         `json:"before"`
	After            string         `json:"after"`
	SkillID          string         `json:"skillId,omitempty"`
	Skill            *CapabilityRef `json:"skill,omitempty"`
	Remove           bool           `json:"remove,omitempty"`
	Tools            []string       `json:"tools,omitempty"`
	Sources          []string       `json:"sources"`
	Selected         bool           `json:"selected"`
	Verified         bool           `json:"verified"`
	ValidationErrors []string       `json:"validationErrors,omitempty"`
}

// Cultivation 是 employee + authoringWorkspace 范围内的培养草稿，不参与执行快照。
type Cultivation struct {
	EmployeeID           string                `json:"employeeId"`
	Revision             uint64                `json:"revision"`
	BaseEmployeeRevision uint64                `json:"baseEmployeeRevision"`
	Materials            []CultivationMaterial `json:"materials"`
	Guidance             string                `json:"guidance"`
	Changes              []CultivationChange   `json:"changes"`
	// AuthoringWorkspaceID 仅用于持久化归属审计，不返回给浏览器。
	AuthoringWorkspaceID string `json:"-"`
}

type CultivationSaveRequest struct {
	EmployeeID       string                `json:"employeeId"`
	ExpectedRevision uint64                `json:"expectedRevision"`
	Materials        []CultivationMaterial `json:"materials"`
	Guidance         string                `json:"guidance"`
	ExecutionScope
}

type CultivationPrepareRequest struct {
	EmployeeID               string `json:"employeeId"`
	ExpectedRevision         uint64 `json:"expectedRevision"`
	ExpectedEmployeeRevision uint64 `json:"expectedEmployeeRevision"`
	ExecutionScope
}

type CultivationEditRequest struct {
	EmployeeID       string              `json:"employeeId"`
	ExpectedRevision uint64              `json:"expectedRevision"`
	Changes          []CultivationChange `json:"changes"`
	ExecutionScope
}

// CultivationProposeRequest 直接提出角色 Prompt 或 Skill 引用建议，不经过模型规划。
// expectedEmployeeRevision 固定建议所基于的员工配置，草稿 CAS 由 expectedRevision 单独保护。
type CultivationProposeRequest struct {
	EmployeeID               string                `json:"employeeId"`
	ExpectedRevision         uint64                `json:"expectedRevision"`
	ExpectedEmployeeRevision uint64                `json:"expectedEmployeeRevision"`
	Changes                  []CultivationProposal `json:"changes"`
	ExecutionScope
}

// CultivationProposal 描述一条待检查的新建议。Skill 非空时表示引入或（Remove）取消一条
// 精确 Skill 引用；After 非空时表示直接给出正文。Tools 只是来源记录，不参与依赖校验。
type CultivationProposal struct {
	Target   string         `json:"target"`
	Title    string         `json:"title,omitempty"`
	After    string         `json:"after,omitempty"`
	Skill    *CapabilityRef `json:"skill,omitempty"`
	SkillID  string         `json:"skillId,omitempty"`
	Remove   bool           `json:"remove,omitempty"`
	Tools    []string       `json:"tools,omitempty"`
	Sources  []string       `json:"sources,omitempty"`
	Selected *bool          `json:"selected,omitempty"`
}

type CultivationVerifyRequest struct {
	EmployeeID       string `json:"employeeId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	ExecutionScope
}

type CultivationApplyRequest struct {
	EmployeeID               string `json:"employeeId"`
	ExpectedRevision         uint64 `json:"expectedRevision"`
	ExpectedEmployeeRevision uint64 `json:"expectedEmployeeRevision"`
	ExecutionScope
}

// CultivationCommandStore 以 employee 为锁粒度保存培养草稿；owner 和 Workspace 成员共享同一 CAS。
type CultivationCommandStore interface {
	Load(context.Context, string) (Cultivation, error)
	Transaction(context.Context, string, func(CultivationTransaction) error) error
}

type CultivationReceipt struct {
	Action      string
	Fingerprint string
	Result      Cultivation
}

type CultivationTransaction interface {
	Load() (Cultivation, error)
	Save(Cultivation, uint64) error
	Receipt(string) (CultivationReceipt, error)
	SaveReceipt(string, CultivationReceipt) error
}

// CultivationTarget 返回当前可维护员工和已保存草稿；没有草稿时返回 revision 0 的空状态。
func (s *Service) cultivationTarget(ctx context.Context, p iam.Principal, id string, scope ExecutionScope) (Instance, Cultivation, error) {
	if err := s.access(p, scope); err != nil {
		return Instance{}, Cultivation{}, err
	}
	value, err := s.getVisible(ctx, p, id)
	if err != nil {
		return Instance{}, Cultivation{}, err
	}
	if value.Kind != Professional {
		return Instance{}, Cultivation{}, ErrInvalid
	}
	if value.Configuration == nil {
		return Instance{}, Cultivation{}, ErrNotReady
	}
	if !canMaintain(p, value) {
		return Instance{}, Cultivation{}, employeeDefinitionDenied(value)
	}
	if s.cultivation == nil {
		return Instance{}, Cultivation{}, ErrUnavailable
	}
	state, err := s.cultivation.Load(ctx, id)
	if errors.Is(err, ErrNotFound) {
		state = Cultivation{EmployeeID: id, BaseEmployeeRevision: value.Revision, Materials: []CultivationMaterial{}, Changes: []CultivationChange{}}
		err = nil
	}
	if err != nil {
		return Instance{}, Cultivation{}, err
	}
	state = normalizeCultivation(state)
	state.EmployeeID, state.AuthoringWorkspaceID = id, value.AuthoringWorkspaceID
	return value, state, nil
}

// CultivationGet 读取草稿并刷新在线材料可用性；正文仍只对 markdown 返回。
func (s *Service) CultivationGet(ctx context.Context, p iam.Principal, id string, scope ExecutionScope) (Cultivation, error) {
	_, state, err := s.cultivationTarget(ctx, p, id, scope)
	if err != nil {
		return Cultivation{}, err
	}
	state.Materials = s.resolveMaterials(ctx, p, state.Materials, scope)
	return normalizeCultivation(state), nil
}

// CultivationSave 整批替换资料与带教说明；只允许 markdown 正文回传，在线引用保留为授权引用。
func (s *Service) CultivationSave(ctx context.Context, p iam.Principal, key string, request CultivationSaveRequest) (Cultivation, error) {
	value, _, err := s.cultivationTarget(ctx, p, request.EmployeeID, request.ExecutionScope)
	if err != nil {
		return Cultivation{}, err
	}
	materials, err := normalizeMaterials(request.Materials)
	if err != nil {
		return Cultivation{}, err
	}
	if utf8.RuneCountInString(request.Guidance) > cultivationMaxGuidance {
		return Cultivation{}, ErrInvalid
	}
	if replay, ok, e := s.cultivationReplay(ctx, p, key, "save", request); e != nil || ok {
		return replay, e
	}
	return s.cultivationCommand(ctx, p, key, "save", request, request.ExpectedRevision, func(tx CultivationTransaction) (Cultivation, error) {
		current, err := loadCultivationFor(tx, value, value.Revision)
		if err != nil {
			return Cultivation{}, err
		}
		current.Materials, current.Guidance = materials, strings.TrimSpace(request.Guidance)
		current.Revision++
		return current, tx.Save(current, request.ExpectedRevision)
	})
}

// CultivationEdit 只按 id 合并可编辑字段；内容变化立即清除旧校验结果。
func (s *Service) CultivationEdit(ctx context.Context, p iam.Principal, key string, request CultivationEditRequest) (Cultivation, error) {
	value, _, err := s.cultivationTarget(ctx, p, request.EmployeeID, request.ExecutionScope)
	if err != nil {
		return Cultivation{}, err
	}
	if replay, ok, e := s.cultivationReplay(ctx, p, key, "edit", request); e != nil || ok {
		return replay, e
	}
	return s.cultivationCommand(ctx, p, key, "edit", request, request.ExpectedRevision, func(tx CultivationTransaction) (Cultivation, error) {
		current, err := loadCultivationFor(tx, value, value.Revision)
		if err != nil {
			return Cultivation{}, err
		}
		index := make(map[string]int, len(current.Changes))
		for i := range current.Changes {
			index[current.Changes[i].ID] = i
		}
		for _, edit := range request.Changes {
			at, ok := index[edit.ID]
			if !ok {
				return Cultivation{}, ErrInvalid
			}
			if err := applyCultivationEdit(&current.Changes[at], edit); err != nil {
				return Cultivation{}, err
			}
		}
		current.Revision++
		return current, tx.Save(current, request.ExpectedRevision)
	})
}

// applyCultivationEdit 只合并用户可编辑字段；正文或标题变化立即清除旧校验结果。
// tools 只是来源记录，不进入员工配置，也不单独改变依赖校验结论。
func applyCultivationEdit(change *CultivationChange, edit CultivationChange) error {
	if strings.TrimSpace(edit.Title) != "" && edit.Title != change.Title {
		change.Title = strings.TrimSpace(edit.Title)
		resetCultivationVerification(change)
	}
	if edit.After != change.After {
		if !validCultivationText(edit.After) {
			return ErrInvalid
		}
		change.After = edit.After
		resetCultivationVerification(change)
	}
	if edit.Tools != nil {
		change.Tools = uniqueCultivationValues(edit.Tools, 20, 120)
	}
	change.Selected = edit.Selected
	return nil
}

// loadCultivationFor 在加载草稿时恢复草稿归属 Workspace，供持久化审计使用。
func loadCultivationFor(tx CultivationTransaction, value Instance, employeeRevision uint64) (Cultivation, error) {
	state, err := loadCultivation(tx, value.EmployeeID, employeeRevision)
	if err != nil {
		return Cultivation{}, err
	}
	state.AuthoringWorkspaceID = value.AuthoringWorkspaceID
	return state, nil
}

func loadCultivation(tx CultivationTransaction, employeeID string, employeeRevision uint64) (Cultivation, error) {
	state, err := tx.Load()
	if errors.Is(err, ErrNotFound) {
		return Cultivation{EmployeeID: employeeID, BaseEmployeeRevision: employeeRevision, Materials: []CultivationMaterial{}, Changes: []CultivationChange{}}, nil
	}
	return normalizeCultivation(state), err
}

func (s *Service) cultivationCommand(ctx context.Context, p iam.Principal, key, action string, input any, expectedRevision uint64, run func(CultivationTransaction) (Cultivation, error)) (Cultivation, error) {
	if strings.TrimSpace(key) == "" || len(key) > 200 || s.cultivation == nil {
		return Cultivation{}, ErrInvalid
	}
	fingerprint, err := cultivationFingerprint(p, input)
	if err != nil {
		return Cultivation{}, err
	}
	var result Cultivation
	err = s.cultivation.Transaction(ctx, inputEmployeeID(input), func(tx CultivationTransaction) error {
		return runCultivationCommand(tx, key, action, fingerprint, expectedRevision, run, &result)
	})
	return result, err
}

// runCultivationCommand 先复用幂等回执，再在事务内检查草稿 CAS 后执行并保存回执。
func runCultivationCommand(tx CultivationTransaction, key, action, fingerprint string, expectedRevision uint64, run func(CultivationTransaction) (Cultivation, error), result *Cultivation) error {
	receipt, err := tx.Receipt(key)
	if err == nil {
		if receipt.Action != action || receipt.Fingerprint != fingerprint {
			return ErrIdempotencyConflict
		}
		*result = receipt.Result
		return nil
	}
	if !errors.Is(err, ErrNotFound) {
		return err
	}
	current, err := tx.Load()
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if current.Revision != expectedRevision {
		return ErrRevisionConflict
	}
	value, err := run(tx)
	if err != nil {
		return err
	}
	*result = value
	return tx.SaveReceipt(key, CultivationReceipt{Action: action, Fingerprint: fingerprint, Result: value})
}

// cultivationReplay 在昂贵读取或模型调用前复用同一幂等命令的结果，避免重试再次消耗模型。
func (s *Service) cultivationReplay(ctx context.Context, p iam.Principal, key, action string, input any) (Cultivation, bool, error) {
	if strings.TrimSpace(key) == "" || len(key) > 200 || s.cultivation == nil {
		return Cultivation{}, false, ErrInvalid
	}
	fingerprint, err := cultivationFingerprint(p, input)
	if err != nil {
		return Cultivation{}, false, err
	}
	var result Cultivation
	found := false
	err = s.cultivation.Transaction(ctx, inputEmployeeID(input), func(tx CultivationTransaction) error {
		receipt, err := tx.Receipt(key)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if receipt.Action != action || receipt.Fingerprint != fingerprint {
			return ErrIdempotencyConflict
		}
		result, found = receipt.Result, true
		return nil
	})
	return result, found, err
}

func cultivationFingerprint(p iam.Principal, input any) (string, error) {
	raw, err := json.Marshal(struct {
		Caller string
		Input  any
	}{p.SubjectID, input})
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:]), nil
}

func inputEmployeeID(input any) string {
	switch value := input.(type) {
	case CultivationSaveRequest:
		return value.EmployeeID
	case CultivationEditRequest:
		return value.EmployeeID
	case CultivationProposeRequest:
		return value.EmployeeID
	case CultivationPrepareRequest:
		return value.EmployeeID
	case CultivationVerifyRequest:
		return value.EmployeeID
	case CultivationApplyRequest:
		return value.EmployeeID
	}
	return ""
}

func normalizeCultivation(state Cultivation) Cultivation {
	if state.Materials == nil {
		state.Materials = []CultivationMaterial{}
	}
	if state.Changes == nil {
		state.Changes = []CultivationChange{}
	}
	for i := range state.Changes {
		if state.Changes[i].Sources == nil {
			state.Changes[i].Sources = []string{}
		}
	}
	return state
}

func normalizeMaterials(values []CultivationMaterial) ([]CultivationMaterial, error) {
	if len(values) > cultivationMaxMaterials {
		return nil, ErrInvalid
	}
	seen := map[string]bool{}
	body := 0
	out := make([]CultivationMaterial, 0, len(values))
	for _, value := range values {
		value.ID, value.Name = strings.TrimSpace(value.ID), strings.TrimSpace(value.Name)
		value.Content, value.URL = strings.TrimSpace(value.Content), strings.TrimSpace(value.URL)
		value.Available, value.UnavailableReason = false, ""
		if value.ID == "" || value.Name == "" || utf8.RuneCountInString(value.Name) > 120 || seen[value.ID] {
			return nil, ErrInvalid
		}
		seen[value.ID] = true
		size, err := normalizeMaterial(value)
		if err != nil {
			return nil, err
		}
		body += size
		out = append(out, value)
	}
	if body > cultivationMaxBody {
		return nil, ErrInvalid
	}
	return out, nil
}

// normalizeMaterial 按来源类型校验互斥字段；markdown 返回正文字节数用于总预算。
func normalizeMaterial(value CultivationMaterial) (int, error) {
	switch value.Kind {
	case CultivationMaterialMarkdown:
		return normalizeMarkdownMaterial(value)
	case CultivationMaterialLark:
		return 0, requireLarkMaterial(value)
	case CultivationMaterialKnowledge:
		return 0, requireKnowledgeMaterial(value)
	default:
		return 0, ErrInvalid
	}
}

func normalizeMarkdownMaterial(value CultivationMaterial) (int, error) {
	if value.Content == "" || len(value.Content) > cultivationMaxMaterial || value.URL != "" || value.KnowledgeBaseID != "" || value.DocumentID != "" {
		return 0, ErrInvalid
	}
	return len(value.Content), nil
}

func requireLarkMaterial(value CultivationMaterial) error {
	if value.URL == "" || value.Content != "" || value.KnowledgeBaseID != "" || value.DocumentID != "" {
		return ErrInvalid
	}
	return nil
}

func requireKnowledgeMaterial(value CultivationMaterial) error {
	if value.KnowledgeBaseID == "" || value.DocumentID == "" || value.Content != "" || value.URL != "" {
		return ErrInvalid
	}
	return nil
}

func resetCultivationVerification(change *CultivationChange) {
	change.Verified = false
	change.ValidationErrors = nil
}

func validCultivationText(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= cultivationMaxChange && !strings.ContainsRune(value, '\x00')
}

func cultivationChangeID(target, title, after string) string {
	hash := sha256.Sum256([]byte(target + "\x00" + title + "\x00" + after))
	return "chg_" + hex.EncodeToString(hash[:12])
}
