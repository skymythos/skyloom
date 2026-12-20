package application

import (
	"context"
	"encoding/json"
	"fmt"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func employeeAssignment(directory *employee.Service) func(context.Context, iam.Principal, string, string, string) (chat.EmployeeAssignment, error) {
	return func(ctx context.Context, p iam.Principal, id, ws, project string) (chat.EmployeeAssignment, error) {
		v, err := directory.PrepareExecution(ctx, p, id, employee.ExecutionScope{WorkspaceID: ws, ProjectID: project})
		if err != nil {
			return chat.EmployeeAssignment{}, err
		}
		if v.Lifecycle != employee.Active || v.Readiness.State != employee.Ready {
			return chat.EmployeeAssignment{}, employee.ErrNotReady
		}
		botName := chat.ChannelBotDisplayNameFromContext(ctx)
		rootTitle, sourceName := "SkyBot Root", v.DisplayName
		if botName != "" {
			rootTitle = "「" + botName + "」（Root 协调员工）"
			if v.Kind == employee.Root {
				sourceName = botName
			}
		}
		content := "你仍是本人的 " + rootTitle + "，负责整体交付。本次用户选中了以下稳定员工身份。"
		if v.Kind == employee.Professional {
			if v.Configuration == nil {
				return chat.EmployeeAssignment{}, employee.ErrNotReady
			}
			b, err := json.Marshal(struct {
				EmployeeID string `json:"employeeId"`
			}{v.EmployeeID})
			if err != nil {
				return chat.EmployeeAssignment{}, err
			}
			content += "通过 skymythos_role_ensure_member 只使用 employeeId，取得真实 session 后 skymythos_role_delegate 委派，不逐次要求用户确认。角色不可用时如实说明，不借他人实例。专业员工没有主管权。\n" + string(b)
		} else {
			content += "由 Root 直接承担；需要专业协作时沿原角色工具处理。"
		}
		return chat.EmployeeAssignment{Source: chat.InstructionSource{Kind: "employee_assignment", ID: v.EmployeeID, Name: sourceName, Version: fmt.Sprint(v.Revision), Enabled: true, Content: content}, Root: v.Kind == employee.Root}, nil
	}
}
