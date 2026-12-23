package application

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

// employeeLearningCopier 延迟绑定员工学习服务：员工目录先构造，文件记忆依赖员工目录，复制端口最后注入。
type employeeLearningCopier struct{ learning *employeelearning.Service }

func (c *employeeLearningCopier) CopyLearning(ctx context.Context, p iam.Principal, source, target string) error {
	if c.learning == nil {
		return employee.ErrUnavailable
	}
	return c.learning.CopyLearning(ctx, p, source, target)
}
