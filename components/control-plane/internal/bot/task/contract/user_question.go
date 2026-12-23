package taskcontract

import (
	"context"

	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// TaskQuestionService 只提交持久答案，不承诺运行端已消费；执行回执由 Question.WaitState/DeliveryState 表达。
type TaskQuestionService interface {
	ListTaskQuestions(context.Context, string, string) ([]uq.Question, error)
	RespondTaskQuestion(context.Context, TaskQuestionResponse) (uq.Question, error)
}

// TaskQuestionResponse 将答案绑定到用户看到的执行尝试；旧代次输入必须由运行端原子拒绝。
type TaskQuestionResponse struct {
	WorkspaceID                 string
	TaskID                      string
	RequestedByUserID           string
	WorkNodeID                  string
	Attempt                     uint32
	ExpectedExecutionGeneration uint64
	uq.RespondRequest
}
