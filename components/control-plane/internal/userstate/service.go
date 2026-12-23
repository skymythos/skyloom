// Package userstate 拥有按用户与工作区隔离的资源偏好及通知状态。
package userstate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrInvalid   = errors.New("invalid workspace experience value")
	ErrForbidden = errors.New("workspace experience operation forbidden")
	ErrConflict  = errors.New("workspace experience revision conflict")
	ErrNotFound  = errors.New("workspace experience state not found")
)
var resourceKindPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type ResourceState struct {
	UserID       string     `json:"userId"`
	WorkspaceID  string     `json:"workspaceId"`
	Kind         string     `json:"kind"`
	ResourceID   string     `json:"resourceId"`
	Favorite     bool       `json:"favorite"`
	Installed    bool       `json:"installed"`
	LastOpenedAt *time.Time `json:"lastOpenedAt,omitempty"`
	Revision     uint64     `json:"revision"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

type SaveResourceStateRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	Kind             string `json:"kind"`
	ResourceID       string `json:"resourceId"`
	Favorite         bool   `json:"favorite"`
	Installed        bool   `json:"installed"`
	MarkOpened       bool   `json:"markOpened"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type Notification struct {
	ID          string              `json:"id"`
	UserID      string              `json:"userId"`
	WorkspaceID string              `json:"workspaceId"`
	SourceKey   string              `json:"sourceKey,omitempty"`
	Target      *NotificationTarget `json:"target,omitempty"`
	Kind        string              `json:"kind"`
	Title       string              `json:"title"`
	Detail      string              `json:"detail"`
	Link        string              `json:"link,omitempty"`
	ReadAt      *time.Time          `json:"readAt,omitempty"`
	CreatedAt   time.Time           `json:"createdAt"`
}

// NotificationTarget 是站内通知指向的工作区内业务对象；空值表示存量通知仅使用 Link 定位。
type NotificationTarget struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
}

type CreateNotificationRequest struct {
	UserID      string
	WorkspaceID string
	SourceKey   string
	Target      *NotificationTarget
	Kind        string
	Title       string
	Detail      string
	Link        string
}

type Repository interface {
	ListResourceStates(context.Context, string, string, string) ([]ResourceState, error)
	GetResourceState(context.Context, string, string, string, string) (ResourceState, error)
	SaveResourceState(context.Context, ResourceState, uint64) (ResourceState, error)
	ListNotifications(context.Context, string, string) ([]Notification, error)
	UpsertNotification(context.Context, Notification) (Notification, error)
	MarkNotificationsRead(context.Context, string, string, []string, time.Time) error
}
type Service struct {
	repository Repository
	now        func() time.Time
}

func New(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository, now: time.Now}, nil
}
func allowed(principal identity.Principal, workspaceID string) bool {
	return principal.SubjectID != "" && (principal.HasRole(identity.RoleSystemAdmin) || principal.CanAccessWorkspace(workspaceID))
}
func (s *Service) ListResourceStates(ctx context.Context, principal identity.Principal, workspaceID, kind string) ([]ResourceState, error) {
	workspaceID, kind = strings.TrimSpace(workspaceID), strings.TrimSpace(kind)
	if !allowed(principal, workspaceID) {
		return nil, ErrForbidden
	}
	if !resourceKindPattern.MatchString(kind) {
		return nil, ErrInvalid
	}
	return s.repository.ListResourceStates(ctx, principal.SubjectID, workspaceID, kind)
}
func (s *Service) SaveResourceState(ctx context.Context, principal identity.Principal, request SaveResourceStateRequest) (ResourceState, error) {
	request.WorkspaceID, request.Kind, request.ResourceID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.Kind), strings.TrimSpace(request.ResourceID)
	if !allowed(principal, request.WorkspaceID) {
		return ResourceState{}, ErrForbidden
	}
	if !resourceKindPattern.MatchString(request.Kind) || request.ResourceID == "" || len(request.ResourceID) > 240 {
		return ResourceState{}, ErrInvalid
	}
	now := s.now().UTC()
	value := ResourceState{UserID: principal.SubjectID, WorkspaceID: request.WorkspaceID, Kind: request.Kind, ResourceID: request.ResourceID, Favorite: request.Favorite, Installed: request.Installed, UpdatedAt: now}
	current, err := s.repository.GetResourceState(ctx, principal.SubjectID, request.WorkspaceID, request.Kind, request.ResourceID)
	if err == nil {
		value.LastOpenedAt = current.LastOpenedAt
	} else if !errors.Is(err, ErrNotFound) {
		return ResourceState{}, err
	} else if request.ExpectedRevision != 0 {
		return ResourceState{}, ErrConflict
	}
	if request.MarkOpened {
		value.LastOpenedAt = &now
	}
	return s.repository.SaveResourceState(ctx, value, request.ExpectedRevision)
}
func (s *Service) ListNotifications(ctx context.Context, principal identity.Principal, workspaceID string) ([]Notification, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if !allowed(principal, workspaceID) {
		return nil, ErrForbidden
	}
	return s.repository.ListNotifications(ctx, principal.SubjectID, workspaceID)
}
func (s *Service) MarkNotificationsRead(ctx context.Context, principal identity.Principal, workspaceID string, ids []string) error {
	workspaceID = strings.TrimSpace(workspaceID)
	if !allowed(principal, workspaceID) {
		return ErrForbidden
	}
	return s.repository.MarkNotificationsRead(ctx, principal.SubjectID, workspaceID, ids, s.now().UTC())
}
// CreateNotification 持久写入站内通知，返回实际保存的记录。
// 同一 user/workspace/sourceKey 重投时更新内容并返回首次 ID、CreatedAt 和 ReadAt；
// sourceKey 为空时每次创建独立通知，错误时不返回未持久化的新 ID。
func (s *Service) CreateNotification(ctx context.Context, request CreateNotificationRequest) (Notification, error) {
	request.UserID = strings.TrimSpace(request.UserID)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.Kind = strings.TrimSpace(request.Kind)
	request.Title = strings.TrimSpace(request.Title)
	request.SourceKey = strings.TrimSpace(request.SourceKey)
	if request.UserID == "" || request.WorkspaceID == "" || request.Title == "" || !resourceKindPattern.MatchString(request.Kind) {
		return Notification{}, ErrInvalid
	}
	if len(request.SourceKey) > 240 {
		return Notification{}, ErrInvalid
	}
	if request.Target != nil {
		target := *request.Target
		target.Kind = strings.TrimSpace(target.Kind)
		target.ID = strings.TrimSpace(target.ID)
		target.WorkspaceID = strings.TrimSpace(target.WorkspaceID)
		if !resourceKindPattern.MatchString(target.Kind) || target.ID == "" || len(target.ID) > 240 || target.WorkspaceID != request.WorkspaceID {
			return Notification{}, ErrInvalid
		}
		request.Target = &target
	}
	bytes := make([]byte, 10)
	if _, err := rand.Read(bytes); err != nil {
		return Notification{}, err
	}
	value := Notification{ID: "notification-" + hex.EncodeToString(bytes), UserID: request.UserID, WorkspaceID: request.WorkspaceID, SourceKey: request.SourceKey, Target: request.Target, Kind: request.Kind, Title: request.Title, Detail: strings.TrimSpace(request.Detail), Link: strings.TrimSpace(request.Link), CreatedAt: s.now().UTC()}
	return s.repository.UpsertNotification(ctx, value)
}
