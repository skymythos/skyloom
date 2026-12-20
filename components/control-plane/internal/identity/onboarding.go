package identity

import (
	"context"
	"errors"
	"math"
	"time"
)

// OnboardingVersion 是当前首次使用流程的版本；偏好不授予任何运行或配置权限。
const OnboardingVersion = 1

// AccountOnboarding 是账户级流程偏好，revision=0 表示从未保存。
type AccountOnboarding struct {
	UserID         string    `json:"-"`
	Version        int       `json:"version"`
	Revision       uint64    `json:"revision"`
	SetupCompleted bool      `json:"setupCompleted"`
	TourCompleted  bool      `json:"tourCompleted"`
	TourDismissed  bool      `json:"tourDismissed"`
	UpdatedAt      time.Time `json:"-"`
}

// SaveAccountOnboardingInput 用动作表达流程进度；身份和版本由服务端决定。
type SaveAccountOnboardingInput struct {
	Action           string `json:"action"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// GetAccountOnboarding 返回本人流程状态；没有记录时返回 version=1、revision=0。
func (s *Service) GetAccountOnboarding(ctx context.Context, principal Principal) (AccountOnboarding, error) {
	user, err := s.onboardingUser(ctx, principal)
	if err != nil {
		return AccountOnboarding{}, err
	}
	value, err := s.repository.GetAccountOnboarding(ctx, user.ID)
	if errors.Is(err, ErrNotFound) {
		return AccountOnboarding{UserID: user.ID, Version: OnboardingVersion}, nil
	}
	return value, err
}

// SaveAccountOnboarding 在 CAS 匹配时单调记录进度；重复动作使用当前 revision 不新增版本。
// 旧 revision 始终冲突；导览完成或跳过要求 setupCompleted，不检查外部配置就绪。
func (s *Service) SaveAccountOnboarding(ctx context.Context, principal Principal, input SaveAccountOnboardingInput) (AccountOnboarding, error) {
	if input.ExpectedRevision >= math.MaxInt64 {
		return AccountOnboarding{}, ErrInvalid
	}
	current, err := s.GetAccountOnboarding(ctx, principal)
	if err != nil {
		return AccountOnboarding{}, err
	}
	next, err := advanceOnboarding(current, input.Action)
	if err != nil {
		return AccountOnboarding{}, err
	}
	if current.Revision != input.ExpectedRevision {
		return AccountOnboarding{}, ErrConflict
	}
	if current == next {
		return current, nil
	}
	next.UpdatedAt = s.now().UTC()
	return s.repository.SaveAccountOnboarding(ctx, next, input.ExpectedRevision)
}

func advanceOnboarding(value AccountOnboarding, action string) (AccountOnboarding, error) {
	if value.Version != OnboardingVersion {
		return AccountOnboarding{}, ErrInvalid
	}
	switch action {
	case "complete-setup":
		value.SetupCompleted = true
	case "complete-tour":
		if !value.SetupCompleted {
			return AccountOnboarding{}, ErrInvalid
		}
		value.TourCompleted = true
	case "dismiss-tour":
		if !value.SetupCompleted {
			return AccountOnboarding{}, ErrInvalid
		}
		value.TourDismissed = true
	default:
		return AccountOnboarding{}, ErrInvalid
	}
	return value, nil
}

func (s *Service) onboardingUser(ctx context.Context, principal Principal) (User, error) {
	if principal.SubjectID == "" {
		return User{}, ErrForbidden
	}
	user, err := s.repository.FindUserByID(ctx, principal.SubjectID)
	if err != nil {
		return User{}, err
	}
	if user.Status != UserActive || user.IsService() {
		return User{}, ErrForbidden
	}
	return user, nil
}
