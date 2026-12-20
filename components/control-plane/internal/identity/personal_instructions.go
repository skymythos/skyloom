package identity

import (
	"context"
	"math"
	"time"
	"unicode/utf8"
)

const PersonalInstructionsMaxCharacters = 6000
const PersonalInstructionHistoryLimit = 50

// PersonalInstructions 是用户本人拥有的当前 AI 指令快照。revision=0 表示尚未保存；空文本不参与注入。
type PersonalInstructions struct {
	UserID    string    `json:"userId"`
	Text      string    `json:"text"`
	Enabled   bool      `json:"enabled"`
	Revision  uint64    `json:"revision"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// SavePersonalInstructionsInput 只包含用户可编辑内容和 CAS 前置版本；身份由 Principal 决定。
type SavePersonalInstructionsInput struct {
	Text             string `json:"text"`
	Enabled          bool   `json:"enabled"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// GetPersonalInstructions 返回已保存快照，或 revision=0 的空快照；缺失及非 active 用户返回错误。
func (s *Service) GetPersonalInstructions(ctx context.Context, principal Principal) (PersonalInstructions, error) {
	user, err := s.activePersonalInstructionsUser(ctx, principal)
	if err != nil {
		return PersonalInstructions{}, err
	}
	value, err := s.repository.GetPersonalInstructions(ctx, user.ID)
	if err == ErrNotFound {
		return PersonalInstructions{UserID: user.ID}, nil
	}
	return value, err
}

// SavePersonalInstructions 在 expectedRevision 匹配时追加一个不可变版本并更新当前快照。
// 例如首次输入 expectedRevision=0 得 revision=1；重复以 0 写入返回 ErrConflict，内容及历史不变。
// 文本按 Unicode code point 限制到 6000；空文本可保存，但消费方只应注入 enabled 且非空的快照。
func (s *Service) SavePersonalInstructions(ctx context.Context, principal Principal, input SavePersonalInstructionsInput) (PersonalInstructions, error) {
	user, err := s.activePersonalInstructionsUser(ctx, principal)
	if err != nil {
		return PersonalInstructions{}, err
	}
	if !utf8.ValidString(input.Text) || utf8.RuneCountInString(input.Text) > PersonalInstructionsMaxCharacters || input.ExpectedRevision >= math.MaxInt64 {
		return PersonalInstructions{}, ErrInvalid
	}
	return s.repository.SavePersonalInstructions(ctx, PersonalInstructions{
		UserID: user.ID, Text: input.Text, Enabled: input.Enabled, UpdatedAt: s.now().UTC(),
	}, input.ExpectedRevision)
}

// ListPersonalInstructionVersions 返回本人最近 50 条不可变快照，按 revision 从新到旧排序。
// 没有历史时返回空切片；缺失及非 active 用户返回错误。
func (s *Service) ListPersonalInstructionVersions(ctx context.Context, principal Principal) ([]PersonalInstructions, error) {
	user, err := s.activePersonalInstructionsUser(ctx, principal)
	if err != nil {
		return nil, err
	}
	return s.repository.ListPersonalInstructionVersions(ctx, user.ID)
}

func (s *Service) activePersonalInstructionsUser(ctx context.Context, principal Principal) (User, error) {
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
