package identity

import (
	"context"
	"errors"
	"strings"
)

type SaveAccountProfileInput struct {
	Profile                AccountProfile `json:"profile"`
	ChatDetailMode         *string        `json:"-"`
	GitCloneTimeoutMinutes *int           `json:"-"`
	ExpectedRevision       uint64         `json:"expectedRevision"`
	ExpectedUserRevision   uint64         `json:"expectedUserRevision"`
}

func (s *Service) GetAccountProfile(ctx context.Context, principal Principal) (AccountProfile, error) {
	if principal.SubjectID == "" {
		return AccountProfile{}, ErrForbidden
	}
	user, err := s.repository.FindUserByID(ctx, principal.SubjectID)
	if err != nil {
		return AccountProfile{}, err
	}
	value, err := s.repository.GetAccountProfile(ctx, user.ID)
	if err == ErrNotFound {
		return AccountProfile{UserID: user.ID, DisplayName: user.DisplayName, Timezone: "Asia/Shanghai", Language: "zh-CN", Theme: "light", ChatDetailMode: ChatDetailModeVerbose, TaskNotifications: true, ApprovalNotifications: true, UserRevision: user.Revision, UpdatedAt: user.UpdatedAt}, nil
	}
	if err != nil {
		return AccountProfile{}, err
	}
	value.ChatDetailMode = NormalizeChatDetailMode(value.ChatDetailMode)
	value.UserRevision = user.Revision
	return value, nil
}

func (s *Service) SaveAccountProfile(ctx context.Context, principal Principal, input SaveAccountProfileInput) (AccountProfile, error) {
	if principal.SubjectID == "" {
		return AccountProfile{}, ErrForbidden
	}
	if input.GitCloneTimeoutMinutes != nil && (*input.GitCloneTimeoutMinutes < 0 || *input.GitCloneTimeoutMinutes > 1440) {
		return AccountProfile{}, ErrInvalid
	}
	if input.ChatDetailMode != nil && !validChatDetailMode(*input.ChatDetailMode) {
		return AccountProfile{}, ErrInvalid
	}
	value := input.Profile
	if input.ChatDetailMode == nil && value.ChatDetailMode != "" && !validChatDetailMode(value.ChatDetailMode) {
		return AccountProfile{}, ErrInvalid
	}
	value.UserID = principal.SubjectID
	value.DisplayName, value.Title, value.Department, value.EmployeeID, value.Manager, value.Timezone = strings.TrimSpace(value.DisplayName), strings.TrimSpace(value.Title), strings.TrimSpace(value.Department), strings.TrimSpace(value.EmployeeID), strings.TrimSpace(value.Manager), strings.TrimSpace(value.Timezone)
	if value.DisplayName == "" || len(value.DisplayName) > 120 || len(value.Title) > 120 || len(value.Department) > 120 || len(value.EmployeeID) > 80 || len(value.Manager) > 120 || value.Timezone == "" || len(value.Timezone) > 80 || value.Language != "zh-CN" && value.Language != "en" || value.Theme != "light" && value.Theme != "dark" && value.Theme != "system" {
		return AccountProfile{}, ErrInvalid
	}
	value.UpdatedAt = s.now().UTC()
	var saved AccountProfile
	err := s.repository.WithTx(ctx, func(repo Repository) error {
		user, err := repo.FindUserByID(ctx, principal.SubjectID)
		if err != nil {
			return err
		}
		if user.Revision != input.ExpectedUserRevision {
			return ErrConflict
		}
		// 旧客户端省略字段时在事务中保留旧值；显式传值时以显式输入为准。
		var previous AccountProfile
		if input.GitCloneTimeoutMinutes == nil || input.ChatDetailMode == nil {
			readPrev, readErr := repo.GetAccountProfile(ctx, principal.SubjectID)
			if readErr != nil && !errors.Is(readErr, ErrNotFound) {
				return readErr
			}
			previous = readPrev
		}
		if input.GitCloneTimeoutMinutes == nil {
			value.GitCloneTimeoutMinutes = previous.GitCloneTimeoutMinutes
		} else {
			value.GitCloneTimeoutMinutes = *input.GitCloneTimeoutMinutes
		}
		if input.ChatDetailMode != nil {
			value.ChatDetailMode = *input.ChatDetailMode
		} else if previous.ChatDetailMode != "" {
			value.ChatDetailMode = previous.ChatDetailMode
		} else {
			value.ChatDetailMode = NormalizeChatDetailMode(value.ChatDetailMode)
		}
		user.DisplayName, user.UpdatedAt = value.DisplayName, value.UpdatedAt
		user, err = repo.SaveUser(ctx, user, input.ExpectedUserRevision)
		if err != nil {
			return err
		}
		saved, err = repo.SaveAccountProfile(ctx, value, input.ExpectedRevision)
		if err != nil {
			return err
		}
		saved.UserRevision = user.Revision
		return nil
	})
	return saved, err
}
