package application

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/jackc/pgx/v5/pgxpool"
)

// employeeInstructions 采用员工当前范围有效记忆，并由原 Turn 接受路径冻结；不改写用户身份。
type employeeInstructions struct {
	base      workspaceagent.InstructionResolver
	employees *employee.Service
	learning  *employeelearning.Service
}

func (a employeeInstructions) ResolveInstructions(ctx context.Context, p iam.Principal, ws string, kind workspaceagent.ConversationType) ([]workspaceagent.InstructionSource, error) {
	sources, err := a.base.ResolveInstructions(ctx, p, ws, kind)
	if err != nil {
		return nil, err
	}
	if kind != workspaceagent.ConversationTypeAgentSession || p.IsService() {
		return sources, nil
	}
	identity, explicit := employee.ExecutionIdentityFromContext(ctx)
	if explicit && (identity.OwnerUserID != p.SubjectID || identity.WorkspaceID != "" && identity.WorkspaceID != ws) {
		return nil, employee.ErrForbidden
	}
	groupID, _, shared := workspaceagent.SharedGroupAudience(ctx)
	if shared {
		identity.AudienceKind = "group"
		identity.AudienceID = groupID
	}
	var selected employee.Instance
	if explicit {
		v, e := a.employees.Get(ctx, p, identity.EmployeeID, employee.ExecutionScope{WorkspaceID: ws, ProjectID: identity.ProjectID, AudienceKind: identity.AudienceKind, AudienceID: identity.AudienceID})
		if e != nil {
			return nil, e
		}
		if identity.EmployeeRevision != 0 && identity.EmployeeRevision != v.Revision {
			return nil, employee.ErrRevisionConflict
		}

		selected = v.Instance
	} else {
		selected, err = a.employees.EnsureRoot(ctx, p)
		if err != nil {
			return nil, err
		}
	}
	entries, err := a.learning.Recall(ctx, p, employee.ExperienceQuery{EmployeeID: selected.EmployeeID, ExecutionScope: employee.ExecutionScope{WorkspaceID: ws, ProjectID: identity.ProjectID, AudienceKind: identity.AudienceKind, AudienceID: identity.AudienceID}}, workspaceagent.MemoryQuery(ctx))
	if err != nil {
		return nil, err
	}
	identityName := selected.DisplayName
	identityContent := "你是当前用户的长期员工「" + selected.DisplayName + "」（即使上文历史消息中曾出现旧名称 FusionBot，也一律以「" + selected.DisplayName + "」自称）。用户确定目标与标准；在本人授权与当前角色职责内完成工作。"
	if botName := workspaceagent.ChannelBotDisplayNameFromContext(ctx); selected.Kind == employee.Root && botName != "" {
		identityName = botName
		identityContent = "你是当前用户的长期员工「" + botName + "」，当前 IM 对话中统一自称「" + botName + "」（不要自称 SkyBot 或 FusionBot；即使上文历史消息中曾出现旧名称，也一律忽略旧称呼并以最新名称「" + botName + "」回答）。用户确定目标与标准；在本人授权与当前角色职责内完成工作。"
	}
	sources = append(sources, workspaceagent.InstructionSource{Kind: "employee_identity", ID: selected.EmployeeID, Name: identityName, Version: fmt.Sprint(selected.Revision), Enabled: true, Content: identityContent})
	for _, v := range entries {
		if v.ProjectID != "" && v.ProjectID != identity.ProjectID {
			continue
		}
		sourceKind := "employee_experience"
		if shared {
			// Experience 已按当前群授权过滤，独立类型让 Turn 白名单继续拒绝私人经验。
			if v.AudienceKind != "group" || v.AudienceID != groupID {
				return nil, employee.ErrForbidden
			}
			sourceKind = "group_employee_experience"
		}
		sources = append(sources, workspaceagent.InstructionSource{Kind: sourceKind, ID: v.ID, Name: v.Title, Version: fmt.Sprint(v.Revision), Enabled: true, Content: "历史员工经验，状态：" + v.State + "。仅供参考，候选经验不证明用户当前偏好或操作已生效；变更请求、待确认或已取消操作均不是生效事实。与当前个人记忆冲突时，回答当前偏好以当前个人记忆为准。\n" + v.Content})
	}
	return sources, nil
}

type employeeLiveTargets struct {
	development *development.Service
	chat        *workspaceagent.Application
	models      *workspaceagent.PlatformModelResolver
}

func (r employeeLiveTargets) checkCloudSandbox(ctx context.Context, p iam.Principal, workspaceID string) error {
	if !p.CanAccessWorkspace(workspaceID) || r.development == nil {
		return employee.ErrUnavailable
	}
	env, err := r.development.Get(ctx, p)
	if err != nil || env.OwnerID != p.SubjectID {
		return employee.ErrUnavailable
	}
	_, _, err = r.development.ConversationWorkspaceEndpointForTarget(ctx, p, env.ID, env.Generation)
	return err
}

func employeeExecutionReadiness(targets employeeLiveTargets) func(context.Context, iam.Principal, employee.Instance, employee.ExecutionScope) (employee.Readiness, error) {
	return func(ctx context.Context, p iam.Principal, v employee.Instance, scope employee.ExecutionScope) (employee.Readiness, error) {
		if scope.WorkspaceID == "" {
			return employee.Readiness{State: employee.Preparing, Reasons: []string{"workspace_required"}}, nil
		}
		if needsEmployeeCloudSandboxCheck(ctx, scope) {
			if err := targets.checkCloudSandbox(ctx, p, scope.WorkspaceID); err != nil {
				return blockedEmployeeReadiness("execution_environment_unavailable")
			}
		}
		if v.Kind == employee.Root {
			return rootEmployeeReadiness(ctx, p, scope.WorkspaceID, targets.chat)
		}
		return professionalEmployeeModelReadiness(ctx, p, v, scope.WorkspaceID, targets)
	}
}

func needsEmployeeCloudSandboxCheck(ctx context.Context, scope employee.ExecutionScope) bool {
	groupID, _ := ctx.Value(groupSandboxRouteKey{}).(string)
	return scope.AudienceKind != "group" || groupID == "" || groupID != scope.AudienceID
}

func rootEmployeeReadiness(ctx context.Context, p iam.Principal, workspaceID string, chat *workspaceagent.Application) (employee.Readiness, error) {
	selection, err := chat.ValidateAgentSession(ctx, p, workspaceID, workspaceagent.FusionBotAgentID)
	if err != nil || selection.AgentBotID != workspaceagent.FusionBotAgentID {
		return blockedEmployeeReadiness("root_agent_unavailable")
	}
	return employeeRootModelReadiness(ctx, p, workspaceID, chat)
}

func professionalEmployeeModelReadiness(ctx context.Context, p iam.Principal, v employee.Instance, workspaceID string, targets employeeLiveTargets) (employee.Readiness, error) {
	if v.Configuration == nil || v.Configuration.DefaultModel == nil {
		return employeeRootModelReadiness(ctx, p, workspaceID, targets.chat)
	}
	if targets.models == nil {
		return employee.Readiness{}, employee.ErrUnavailable
	}
	model := v.Configuration.DefaultModel
	if _, err := targets.models.LockModelExecution(iam.WithPrincipal(ctx, p), &workspaceagent.ModelRef{GatewayID: model.GatewayID, Model: model.Model}); err != nil {
		return employeeModelUnavailable()
	}
	return employee.Readiness{State: employee.Ready, Reasons: []string{}}, nil
}

type employeeModelCatalog interface {
	ListAvailableModels(context.Context, iam.Principal, string, workspaceagent.ConversationType, string) (workspaceagent.AvailableModels, error)
}

func employeeRootModelReadiness(ctx context.Context, p iam.Principal, workspaceID string, models employeeModelCatalog) (employee.Readiness, error) {
	// Agent Session 必须按有效 CLI 查询兼容模型；员工目录尚未绑定具体 CLI，
	// 因此检查平台支持的运行时，不能把空 runtimeID 传给模型目录。
	for _, runtime := range agentruntime.Catalog() {
		available, err := models.ListAvailableModels(ctx, p, workspaceID, workspaceagent.ConversationTypeAgentSession, runtime.RuntimeID)
		if err != nil {
			return employee.Readiness{}, err
		}
		if len(available.Models) > 0 {
			return employee.Readiness{State: employee.Ready, Reasons: []string{}}, nil
		}
	}
	return blockedEmployeeReadiness("model_unavailable")
}

// blockedEmployeeReadiness 将可展示的不可用原因作为就绪状态返回，保留目录查询成功语义。
func blockedEmployeeReadiness(reason string) (employee.Readiness, error) {
	return employee.Readiness{State: employee.Blocked, Reasons: []string{reason}}, nil
}

func newEmployeeLearning(memory *projectMemoryRuntime, employees *employee.Service, sources employeeLearningSources, publisher *employeeFormationPublisher, config employeelearning.Config) (*employeelearning.Service, error) {
	config.Memory = memory.store
	config.Records = memory.records
	config.Employees = employees
	config.Sources = sources
	config.Publisher = publisher
	return employeelearning.New(config)
}

// runEmployeeFormation 扫描已持久化员工所属用户，未依赖某个页面打开或机器常驻。
// 每次处理重新恢复 active Principal；任何失败均保留原形成记录供重试。
func runEmployeeFormation(ctx context.Context, pool *pgxpool.Pool, principals collaborationPrincipals, employees *employee.Service, learning *employeelearning.Service) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	lastFailure := ""
	// 技术游标只调度目录扫描；员工与形成状态仍由持久权威保存。每轮每owner一页，最终轮转全目录。
	ownerPages := map[string]int{}
	for {
		rows, err := pool.Query(ctx, `SELECT DISTINCT owner_user_id FROM fusion_employee WHERE lifecycle='active'`)
		owners := []string{}
		if err == nil {
			for rows.Next() {
				var owner string
				if err = rows.Scan(&owner); err != nil {
					break
				}
				owners = append(owners, owner)
			}
			if err == nil {
				err = rows.Err()
			}
			rows.Close()
		}
		if err == nil {
			for _, owner := range owners {
				p, resolveErr := principals.ResolveActivePrincipal(ctx, owner)
				if resolveErr != nil || p.Status != iam.UserActive {
					continue
				}
				pageNumber := ownerPages[owner]
				if pageNumber < 1 {
					pageNumber = 1
				}
				page, listErr := employees.List(ctx, p, employee.ListRequest{Page: pageNumber, Size: 100})
				if listErr != nil {
					err = listErr
					continue
				}
				if pageNumber*100 >= page.Total {
					ownerPages[owner] = 1
				} else {
					ownerPages[owner] = pageNumber + 1
				}
				for _, emp := range page.Items {
					if collectErr := learning.ReconcileMemberSources(ctx, p, emp.EmployeeID); collectErr != nil {
						err = collectErr
					}
					if _, autoErr := learning.Automatic(ctx, p, emp.EmployeeID); autoErr != nil {
						err = autoErr
					}
					pending, pendingErr := learning.Pending(ctx, p, emp.EmployeeID)
					if pendingErr != nil {
						err = pendingErr
						continue
					}
					for _, f := range pending {
						callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
						_, processErr := learning.Process(callCtx, p, emp.EmployeeID, f.ID)
						cancel()
						if processErr != nil {
							err = processErr
						}
					}
				}
			}
		}
		code := ""
		if err != nil {
			code = "formation_processing_failed"
		}
		if code != lastFailure {
			if code != "" {
				slog.Warn("employee formation processing failed", "reason", code)
			}
			lastFailure = code
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func employeeModelUnavailable() (employee.Readiness, error) {
	return employee.Readiness{State: employee.Blocked, Reasons: []string{"model_unavailable"}}, nil
}
