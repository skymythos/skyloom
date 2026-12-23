// Package planningquality 判定规划修正是否取得可验证进展；它不发起模型请求或持久化。
package planningquality

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const PolicyVersion = "repair-policy/v1"

type Severity string

const (
	SeverityAdvisory Severity = "advisory"
	SeverityBlocking Severity = "blocking"
)

type Status string

const (
	StatusActive            Status = "active"
	StatusBlockedNoProgress Status = "blocked_no_progress"
)

// Finding 的身份只依赖稳定定位字段。描述、label 和候选摘要不参与身份计算。
// MissingEvidenceRefs 由独立诊断产生；证据是否有效须由调用方先检查。
type Finding struct {
	RuleID              string   `json:"ruleId"`
	RequirementID       string   `json:"requirementId,omitempty"`
	NodeKey             string   `json:"nodeKey,omitempty"`
	FieldPath           string   `json:"fieldPath"`
	EvidenceSubject     string   `json:"evidenceSubject"`
	Severity            Severity `json:"severity"`
	MissingEvidenceRefs []string `json:"missingEvidenceRefs,omitempty"`
}

// ID 返回规范化身份。输入缺少稳定定位字段时返回错误，避免将不同缺陷合并。
func (f Finding) ID() (string, error) {
	parts := []string{strings.TrimSpace(f.RuleID), strings.TrimSpace(f.RequirementID), strings.TrimSpace(f.NodeKey), strings.TrimSpace(f.FieldPath), strings.TrimSpace(f.EvidenceSubject)}
	if parts[0] == "" || (parts[1] == "" && parts[2] == "") || parts[3] == "" || parts[4] == "" {
		return "", errors.New("finding requires rule, requirement or node, field path, and evidence subject")
	}
	encoded, _ := json.Marshal(parts) // []string 不会序列化失败。
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// RepairStep 保留每次修正的输入、重检结果与判据；包括失败步骤，供恢复和审计。
type RepairStep struct {
	BeforeRevision      string   `json:"beforeRevision"`
	AfterRevision       string   `json:"afterRevision"`
	TargetFindingIDs    []string `json:"targetFindingIds"`
	RemainingFindingIDs []string `json:"remainingFindingIds"`
	// ResolvedEvidence 记录独立重检中消失的 finding ID；外部证据引用单列于 NewEvidenceRefs。
	ResolvedEvidence    []string `json:"resolvedEvidence"`
	NewEvidenceRefs     []string `json:"newEvidenceRefs"`
	PolicyVersion       string   `json:"policyVersion"`
	Progress            bool     `json:"progress"`
	RepeatedFingerprint bool     `json:"repeatedFingerprint"`
}

// State 是调用方需原样持久化的检查点。Apply 返回深拷贝，不修改输入。
type State struct {
	Revision             string         `json:"revision"`
	Status               Status         `json:"status"`
	CurrentFindings      []Finding      `json:"currentFindings"`
	VerifiedEvidenceRefs []string       `json:"verifiedEvidenceRefs"`
	SeenFingerprints     []string       `json:"seenFingerprints"`
	ResolvedFindingIDs   []string       `json:"resolvedFindingIds"`
	RecurrenceCount      map[string]int `json:"recurrenceCount"`
	NoProgressCount      int            `json:"noProgressCount"`
	Steps                []RepairStep   `json:"steps"`
}

// Observation 必须由独立重检构造；VerifiedEvidenceRefs 只放已经核验的引用。
// 纯状态模块无法自行证明外部证据真实，也不接受生成器自评作为核验。
type Observation struct {
	BeforeRevision       string
	AfterRevision        string
	TargetFindingIDs     []string
	Findings             []Finding
	VerifiedEvidenceRefs []string
}

type Decision struct {
	Progress bool
	Blocked  bool
	Reason   string
}

// NewState 建立可序列化的初始检查点；初始 finding 必须具备稳定身份。
func NewState(revision string, findings []Finding, verifiedEvidenceRefs []string) (State, error) {
	if strings.TrimSpace(revision) == "" {
		return State{}, errors.New("revision is required")
	}
	if _, err := indexFindings(findings); err != nil {
		return State{}, err
	}
	state := State{Revision: revision, Status: StatusActive, CurrentFindings: cloneFindings(findings), VerifiedEvidenceRefs: unique(verifiedEvidenceRefs), RecurrenceCount: map[string]int{}, Steps: []RepairStep{}}
	state.SeenFingerprints = []string{fingerprint(findings, state.VerifiedEvidenceRefs)}
	return state, nil
}

// Apply 按原子修正后的独立重检推进状态；无待修缺陷时允许空目标的候选复验。
// 修正连续两次无进展、同一缺陷第二次复发或非空缺陷/证据状态振荡时阻塞。
// 调用方负责持久化返回状态并执行 fencing。
func Apply(previous State, observed Observation) (State, Decision, error) {
	if previous.Status != StatusActive {
		return State{}, Decision{}, fmt.Errorf("cannot repair state %q", previous.Status)
	}
	if previous.Revision == "" || observed.BeforeRevision != previous.Revision || observed.AfterRevision == "" || observed.AfterRevision == observed.BeforeRevision {
		return State{}, Decision{}, errors.New("repair revision mismatch or unchanged revision")
	}
	before, err := indexFindings(previous.CurrentFindings)
	if err != nil {
		return State{}, Decision{}, err
	}
	after, err := indexFindings(observed.Findings)
	if err != nil {
		return State{}, Decision{}, err
	}
	validatedCandidateEdit := len(before) == 0 && len(observed.TargetFindingIDs) == 0
	if len(observed.TargetFindingIDs) == 0 && !validatedCandidateEdit {
		return State{}, Decision{}, errors.New("target finding is required")
	}
	for _, id := range observed.TargetFindingIDs {
		if _, ok := before[id]; !ok {
			return State{}, Decision{}, fmt.Errorf("unknown target finding %q", id)
		}
	}
	if len(unique(observed.TargetFindingIDs)) != len(observed.TargetFindingIDs) {
		return State{}, Decision{}, errors.New("duplicate target finding")
	}
	knownEvidence := unique(previous.VerifiedEvidenceRefs)
	verified := unique(observed.VerifiedEvidenceRefs)
	for _, ref := range knownEvidence {
		if !slices.Contains(verified, ref) {
			return State{}, Decision{}, fmt.Errorf("verified evidence %q disappeared", ref)
		}
	}
	state := cloneState(previous)
	step := RepairStep{BeforeRevision: previous.Revision, AfterRevision: observed.AfterRevision, TargetFindingIDs: slices.Clone(observed.TargetFindingIDs), PolicyVersion: PolicyVersion}
	state.Revision = observed.AfterRevision
	state.CurrentFindings = cloneFindings(observed.Findings)
	state.VerifiedEvidenceRefs = verified
	for id := range after {
		step.RemainingFindingIDs = append(step.RemainingFindingIDs, id)
	}
	slices.Sort(step.RemainingFindingIDs)
	for id := range before {
		if _, remains := after[id]; !remains {
			step.ResolvedEvidence = append(step.ResolvedEvidence, id)
		}
	}
	slices.Sort(step.ResolvedEvidence)
	for _, ref := range verified {
		if !slices.Contains(knownEvidence, ref) {
			step.NewEvidenceRefs = append(step.NewEvidenceRefs, ref)
		}
	}
	slices.Sort(step.NewEvidenceRefs)
	for _, id := range step.ResolvedEvidence {
		if !slices.Contains(state.ResolvedFindingIDs, id) {
			state.ResolvedFindingIDs = append(state.ResolvedFindingIDs, id)
		}
	}
	slices.Sort(state.ResolvedFindingIDs)
	for id := range after {
		if _, existed := before[id]; !existed && slices.Contains(previous.ResolvedFindingIDs, id) {
			state.RecurrenceCount[id]++
		}
	}
	resolvedTarget := false
	for _, id := range observed.TargetFindingIDs {
		if _, remains := after[id]; !remains && !introducedBlocking(before, after) {
			resolvedTarget = true
		}
		for _, ref := range before[id].MissingEvidenceRefs {
			if slices.Contains(step.NewEvidenceRefs, ref) {
				step.Progress = true
			}
		}
	}
	if resolvedTarget {
		step.Progress = true
	}
	fp := fingerprint(observed.Findings, verified)
	// 连续相同状态按无进展计数；只有离开后再回到旧状态才是振荡。
	if len(previous.SeenFingerprints) > 1 {
		step.RepeatedFingerprint = slices.Contains(previous.SeenFingerprints[:len(previous.SeenFingerprints)-1], fp)
	}
	if step.RepeatedFingerprint && !validatedCandidateEdit && len(after) > 0 {
		step.Progress = false
	}
	state.SeenFingerprints = append(state.SeenFingerprints, fp)
	if validatedCandidateEdit {
		// 无待修缺陷时只是再次校验候选，不能把正常编辑计为修正失败。
		state.NoProgressCount = 0
	} else if step.Progress {
		state.NoProgressCount = 0
	} else {
		state.NoProgressCount++
	}
	state.Steps = append(state.Steps, step)
	decision := Decision{Progress: step.Progress}
	for _, count := range state.RecurrenceCount {
		if count >= 2 {
			decision.Reason = "finding_recurred_twice"
		}
	}
	if step.RepeatedFingerprint && !validatedCandidateEdit && len(after) > 0 {
		decision.Reason = "repeated_fingerprint"
	}
	if state.NoProgressCount >= 2 && decision.Reason == "" {
		decision.Reason = "two_steps_without_progress"
	}
	if decision.Reason != "" {
		state.Status, decision.Blocked = StatusBlockedNoProgress, true
	}
	return state, decision, nil
}

func introducedBlocking(before, after map[string]Finding) bool {
	for id, finding := range after {
		if _, existed := before[id]; !existed && finding.Severity == SeverityBlocking {
			return true
		}
	}
	return false
}

func indexFindings(findings []Finding) (map[string]Finding, error) {
	result := make(map[string]Finding, len(findings))
	for _, finding := range findings {
		if finding.Severity != SeverityAdvisory && finding.Severity != SeverityBlocking {
			return nil, fmt.Errorf("invalid severity %q", finding.Severity)
		}
		id, err := finding.ID()
		if err != nil {
			return nil, err
		}
		if _, exists := result[id]; exists {
			return nil, fmt.Errorf("duplicate finding %q", id)
		}
		result[id] = finding
	}
	return result, nil
}

func fingerprint(findings []Finding, evidenceRefs []string) string {
	ids := make([]string, 0, len(findings))
	for _, finding := range findings {
		id, _ := finding.ID()
		ids = append(ids, id+":"+string(finding.Severity))
	}
	slices.Sort(ids)
	refs := unique(evidenceRefs)
	slices.Sort(refs)
	encoded, _ := json.Marshal([][]string{ids, refs})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func unique(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value != "" && !slices.Contains(result, value) {
			result = append(result, value)
		}
	}
	return result
}

func cloneFindings(findings []Finding) []Finding {
	result := slices.Clone(findings)
	for i := range result {
		result[i].MissingEvidenceRefs = slices.Clone(result[i].MissingEvidenceRefs)
	}
	return result
}

func cloneState(state State) State {
	state.CurrentFindings = cloneFindings(state.CurrentFindings)
	state.VerifiedEvidenceRefs = slices.Clone(state.VerifiedEvidenceRefs)
	state.SeenFingerprints = slices.Clone(state.SeenFingerprints)
	state.ResolvedFindingIDs = slices.Clone(state.ResolvedFindingIDs)
	counts := make(map[string]int, len(state.RecurrenceCount))
	for id, count := range state.RecurrenceCount {
		counts[id] = count
	}
	state.RecurrenceCount = counts
	state.Steps = slices.Clone(state.Steps)
	for i := range state.Steps {
		state.Steps[i].TargetFindingIDs = slices.Clone(state.Steps[i].TargetFindingIDs)
		state.Steps[i].RemainingFindingIDs = slices.Clone(state.Steps[i].RemainingFindingIDs)
		state.Steps[i].ResolvedEvidence = slices.Clone(state.Steps[i].ResolvedEvidence)
		state.Steps[i].NewEvidenceRefs = slices.Clone(state.Steps[i].NewEvidenceRefs)
	}
	return state
}
