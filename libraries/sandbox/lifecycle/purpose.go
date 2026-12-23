package sandbox

import (
	"errors"
	"fmt"
	"strings"
)

// PurposeAgentRun 是一个 Fusion Agents 编排 Run 的执行 Sandbox。它属于一个工作区，
// 没有仓库和持久工作区。AgentRun 标识它所属的 Run 和实例序号。
const PurposeAgentRun Purpose = "agent-run"

// AgentRunBinding 标识 agent-run Sandbox 所属的 Run 和实例序号。
// 实例序号（incarnation）在一个 Run 内从 1 开始严格递增：每个新 Sandbox 加 1。
type AgentRunBinding struct {
	RunID       string `json:"runId"`
	Incarnation uint64 `json:"incarnation"`
}

// purpose 返回 spec 的用途。空值是 task。
func (spec SandboxSpec) purpose() Purpose {
	if spec.Purpose == "" {
		return PurposeTask
	}
	return spec.Purpose
}

// validatePurpose 按用途检查身份、仓库、持久工作区和 Run 绑定。
func (spec SandboxSpec) validatePurpose() error {
	if spec.purpose() != PurposeAgentRun && spec.AgentRun != nil {
		return errors.New("only agent-run sandboxes declare an agent run binding")
	}
	switch spec.purpose() {
	case PurposeTask:
		return spec.validateTaskPurpose()
	case PurposeDevelopment:
		return spec.validateDevelopmentPurpose()
	case PurposeGroup:
		return spec.validateGroupPurpose()
	case PurposeAgentRun:
		return spec.validateAgentRunPurpose()
	}
	return errors.New("sandbox purpose is invalid")
}

func (spec SandboxSpec) validateTaskPurpose() error {
	if !validOpaqueIdentity(spec.WorkspaceID) || spec.OwnerID != "" {
		return errors.New("task sandbox requires a workspace ID and must not declare an owner ID")
	}
	if spec.PersistentWorkspace != nil {
		return errors.New("persistent workspace is supported only for development sandboxes")
	}
	if err := validateRepositoryPlan(spec.Bootstrap.Repository); err != nil {
		return fmt.Errorf("bootstrap plan: %w", err)
	}
	return nil
}

func (spec SandboxSpec) validateDevelopmentPurpose() error {
	if !validOpaqueIdentity(spec.OwnerID) || spec.WorkspaceID != "" {
		return errors.New("development sandbox requires an owner ID and must not declare a workspace ID")
	}
	if declaresRepository(spec.Bootstrap.Repository) {
		return errors.New("development sandbox must not declare a repository")
	}
	if spec.PersistentWorkspace != nil {
		return spec.PersistentWorkspace.Validate()
	}
	return nil
}

// validateAgentRunPurpose 要求工作区和 Run 绑定，拒绝所有者、仓库和持久工作区。
// Run 的结果在对象存储和控制面，所以 Sandbox 只有临时卷。
func (spec SandboxSpec) validateAgentRunPurpose() error {
	if !validOpaqueIdentity(spec.WorkspaceID) || spec.OwnerID != "" {
		return errors.New("agent-run sandbox requires a workspace ID and must not declare an owner ID")
	}
	if spec.AgentRun == nil || !validLabelValue(spec.AgentRun.RunID) || spec.AgentRun.Incarnation == 0 {
		return errors.New("agent-run sandbox requires a run ID and a positive incarnation")
	}
	if !validLabelValue(spec.WorkspaceID) {
		return errors.New("agent-run sandbox workspace ID must be a Kubernetes label value")
	}
	if declaresRepository(spec.Bootstrap.Repository) || spec.PersistentWorkspace != nil {
		return errors.New("agent-run sandbox must not declare a repository or a persistent workspace")
	}
	return nil
}

func declaresRepository(repository RepositoryPlan) bool {
	return repository.URL != "" || repository.BaseBranch != "" || repository.BaseRevision != "" || repository.GitLease != nil
}

// validationBootstrap 返回用于 BootstrapPlan.Validate 的副本。只有 task 有仓库，
// 其他用途用一个固定的占位仓库通过仓库检查。
func (spec SandboxSpec) validationBootstrap() BootstrapPlan {
	bootstrap := spec.Bootstrap
	if spec.purpose() != PurposeTask {
		bootstrap.Repository = RepositoryPlan{URL: "https://invalid.example/repository.git", BaseBranch: "unused", BaseRevision: strings.Repeat("0", 40)}
	}
	return bootstrap
}

// validLabelValue 报告 value 能否作为 Kubernetes 标签值：1 到 63 个字符，字母或数字开头和结尾，
// 中间只有字母、数字、-、_ 和 .。
func validLabelValue(value string) bool {
	if value == "" || len(value) > 63 || !alphanumeric(value[0]) || !alphanumeric(value[len(value)-1]) {
		return false
	}
	for i := 0; i < len(value); i++ {
		if !alphanumeric(value[i]) && value[i] != '-' && value[i] != '_' && value[i] != '.' {
			return false
		}
	}
	return true
}

func alphanumeric(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}
