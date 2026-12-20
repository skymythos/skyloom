package imgateway

// validAssistantControl 限定按钮只能引用已展示提案，不能提交新的执行参数。
func validAssistantControl(action string, control *ControlAction) bool {
	if action != "assistant_confirm" && action != "assistant_cancel" {
		return false
	}
	unused := control.Text + control.QuestionID + control.DraftID + control.Field
	return control.Value != "" && len(control.Value) <= 200 && control.Revision > 0 && unused == "" && control.MemberRevision == 0 && control.QuestionRevision == 0 && control.ViewVersion == 0 && len(control.Values)+len(control.Answers)+len(control.Inputs) == 0
}
