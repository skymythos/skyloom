package employee

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

const (
	feedbackContentLimit = 4000
	feedbackPageLimit    = 100
)

// Feedback 是员工使用者提交的私人反馈；它不改变员工配置、修订号或市场共享快照。
type Feedback struct {
	ID               string    `json:"id"`
	EmployeeID       string    `json:"employeeId"`
	SourceEmployeeID string    `json:"sourceEmployeeId,omitempty"`
	AuthorUserID     string    `json:"authorUserId"`
	WorkspaceID      string    `json:"workspaceId,omitempty"`
	Content          string    `json:"content"`
	WorkRecordID     string    `json:"workRecordId,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
}

type FeedbackPage struct {
	Items []Feedback
	Total int
}

type FeedbackSubmitRequest struct {
	EmployeeID   string `json:"employeeId"`
	Content      string `json:"content"`
	WorkRecordID string `json:"workRecordId,omitempty"`
	ExecutionScope
}

type FeedbackQuery struct {
	EmployeeID string
	ExecutionScope
	Page int
	Size int
}

// FeedbackStore 以作者和幂等键隔离提交；列表按员工及作者过滤，不跨员工泄露。
type FeedbackStore interface {
	SaveFeedback(context.Context, string, string, string, Feedback) (Feedback, error)
	ListFeedback(context.Context, string, string, int, int) ([]Feedback, int, error)
}

// SharedEmployeeStore 把市场雇佣实例映射回归属创作员工；缺失时反馈只留在雇佣实例上。
type SharedEmployeeStore interface {
	FindSharedEmployee(context.Context, string, string) (Instance, error)
}

// FeedbackWorkRecordReader 在工作记录所属领域重新核对来源授权，不能只信任浏览器传入的 ID。
type FeedbackWorkRecordReader interface {
	FeedbackWorkRecord(context.Context, iam.Principal, string, string, ExecutionScope) (WorkRecord, error)
}

// SubmitFeedback 只写入反馈行；反馈既不修改员工也不授予维护权。
func (s *Service) SubmitFeedback(ctx context.Context, p iam.Principal, key string, request FeedbackSubmitRequest) (Feedback, error) {
	if err := s.access(p, request.ExecutionScope); err != nil {
		return Feedback{}, err
	}
	if !validFeedbackSubmit(key, request) {
		return Feedback{}, ErrInvalid
	}
	value, err := s.getVisible(ctx, p, strings.TrimSpace(request.EmployeeID))
	if err != nil {
		return Feedback{}, err
	}
	if !feedbackEmployee(value) {
		return Feedback{}, ErrForbidden
	}
	workspaceID, err := s.feedbackWorkspace(p, request.ExecutionScope, value)
	if err != nil {
		return Feedback{}, err
	}
	recordID := strings.TrimSpace(request.WorkRecordID)
	if err := s.verifyFeedbackWorkRecord(ctx, p, value.EmployeeID, recordID, request.ExecutionScope); err != nil {
		return Feedback{}, err
	}
	sourceID, err := s.feedbackSourceEmployee(ctx, value)
	if err != nil {
		return Feedback{}, err
	}
	if s.feedback == nil {
		return Feedback{}, ErrUnavailable
	}
	feedback := Feedback{
		ID: uuid.NewString(), EmployeeID: value.EmployeeID, SourceEmployeeID: sourceID,
		AuthorUserID: p.SubjectID, WorkspaceID: workspaceID, Content: strings.TrimSpace(request.Content),
		WorkRecordID: recordID, CreatedAt: s.now().UTC(),
	}
	fingerprint := feedbackFingerprint(value.EmployeeID, workspaceID, feedback.Content, recordID)
	return s.feedback.SaveFeedback(ctx, p.SubjectID, key, fingerprint, feedback)
}

func validFeedbackSubmit(key string, request FeedbackSubmitRequest) bool {
	content := strings.TrimSpace(request.Content)
	return strings.TrimSpace(key) != "" && content != "" && len(content) <= feedbackContentLimit && strings.TrimSpace(request.EmployeeID) != ""
}

func feedbackEmployee(value Instance) bool {
	return value.Kind == Professional && value.Lifecycle == Active
}

func (s *Service) feedbackWorkspace(p iam.Principal, scope ExecutionScope, value Instance) (string, error) {
	if scope.WorkspaceID != "" {
		if !p.CanAccessWorkspace(scope.WorkspaceID) {
			return "", ErrForbidden
		}
		return scope.WorkspaceID, nil
	}
	return value.AuthoringWorkspaceID, nil
}

func (s *Service) verifyFeedbackWorkRecord(ctx context.Context, p iam.Principal, employeeID, recordID string, scope ExecutionScope) error {
	if recordID == "" {
		return nil
	}
	if s.feedbackRecords == nil {
		return ErrUnavailable
	}
	_, err := s.feedbackRecords.FeedbackWorkRecord(ctx, p, employeeID, recordID, scope)
	return err
}

// feedbackSourceEmployee 解析反馈的归属创作员工；解析不到时保留空值，不猜测来源。
func (s *Service) feedbackSourceEmployee(ctx context.Context, value Instance) (string, error) {
	if value.SourceEmployeeID != "" && value.SourceEmployeeID != value.EmployeeID {
		return value.SourceEmployeeID, nil
	}
	if value.SourceAssetID == "" {
		return "", nil
	}
	store, ok := s.store.(SharedEmployeeStore)
	if !ok {
		return "", nil
	}
	found, err := store.FindSharedEmployee(ctx, value.SourceAssetID, value.SourceVersion)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if found.EmployeeID == "" || found.EmployeeID == value.EmployeeID {
		return "", nil
	}
	return found.EmployeeID, nil
}

// FeedbackList 让归属维护者读取该员工收到的反馈；其他可见调用者只能读取自己提交的反馈。
func (s *Service) FeedbackList(ctx context.Context, p iam.Principal, query FeedbackQuery) (FeedbackPage, error) {
	if err := s.access(p, query.ExecutionScope); err != nil {
		return FeedbackPage{}, err
	}
	employeeID := strings.TrimSpace(query.EmployeeID)
	if !validFeedbackQuery(employeeID, query.Size) {
		return FeedbackPage{}, ErrInvalid
	}
	value, err := s.getVisible(ctx, p, employeeID)
	if err != nil {
		return FeedbackPage{}, err
	}
	if s.feedback == nil {
		return FeedbackPage{}, ErrUnavailable
	}
	page, size := feedbackPage(query.Page, query.Size)
	items, total, err := s.feedback.ListFeedback(ctx, employeeID, feedbackAuthor(p, value), page, size)
	if err != nil {
		return FeedbackPage{}, err
	}
	if items == nil {
		items = []Feedback{}
	}
	return FeedbackPage{Items: items, Total: total}, nil
}

func validFeedbackQuery(employeeID string, size int) bool {
	return employeeID != "" && size >= 0 && size <= feedbackPageLimit
}

func feedbackPage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size == 0 {
		size = 20
	}
	return page, size
}

// feedbackAuthor 为空表示归属维护者读取该员工收到的全部反馈。
func feedbackAuthor(p iam.Principal, value Instance) string {
	if canMaintain(p, value) {
		return ""
	}
	return p.SubjectID
}

func feedbackFingerprint(employeeID, workspaceID, content, recordID string) string {
	raw, _ := json.Marshal([]string{employeeID, workspaceID, content, recordID})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// SetFeedbackRecords 在员工学习服务构造后接入工作记录校验；重复设置返回 ErrInvalid。
func (s *Service) SetFeedbackRecords(reader FeedbackWorkRecordReader) error {
	if reader == nil || s.feedbackRecords != nil {
		return ErrInvalid
	}
	s.feedbackRecords = reader
	return nil
}
