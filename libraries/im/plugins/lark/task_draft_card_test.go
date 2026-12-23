package lark

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

func testTaskDraftView() *imgateway.TaskDraftView {
	return &imgateway.TaskDraftView{
		Version: 9, DraftID: "draft-1", Revision: 4, WorkspaceID: "ws-1", State: imgateway.TaskDraftEditing,
		Done: 5, Total: 7, Missing: []string{"Flow 参数 goal"}, Title: "修复登录", Requirement: "登录失败时给出明确提示",
		Knowledge:   imgateway.TaskDraftFieldView{Values: []string{"kb-1"}, Options: []imgateway.TaskDraftOption{{Value: "kb-1", Label: "Handbook"}, {Value: "kb-2", Label: "Runbook"}}, Total: 2},
		Git:         imgateway.TaskDraftFieldView{Current: "GitHub", Values: []string{"github"}, Options: []imgateway.TaskDraftOption{{Value: "github", Label: "GitHub"}, {Value: "gitea", Label: "Gitea", Blocked: true}}, Total: 2},
		Repository:  imgateway.TaskDraftFieldView{Current: "org/app", Values: []string{"https://github.com/org/app.git"}, Options: []imgateway.TaskDraftOption{{Value: "https://github.com/org/app.git", Label: "org/app"}}, Total: 30, Keyword: "app"},
		Branch:      imgateway.TaskDraftFieldView{Current: "main", Values: []string{"main"}, Options: []imgateway.TaskDraftOption{{Value: "main", Label: "main"}, {Value: "dev", Label: "dev"}}, Total: 2},
		Flow:        imgateway.TaskDraftFieldView{Current: "Delivery · v2.0.0", Values: []string{"delivery"}, Options: []imgateway.TaskDraftOption{{Value: "intelligent", Label: "智能编排"}, {Value: "delivery", Label: "Delivery · v2.0.0"}}, Total: 2},
		FlowVersion: imgateway.TaskDraftFieldView{Current: "2.0.0", Values: []string{"2.0.0"}, Options: []imgateway.TaskDraftOption{{Value: "2.0.0", Label: "2.0.0（latest）"}}, Total: 1},
		Model:       imgateway.TaskDraftFieldView{Values: []string{"gw-a/claude"}, Options: []imgateway.TaskDraftOption{{Value: "gw-a/claude", Label: "claude · Gateway A"}}, Total: 1},
		Inputs: []imgateway.TaskDraftInputView{
			{Name: "goal", Type: "string", Required: true},
			{Name: "repository", Type: "string", Required: true, ReadOnly: true, Value: "org/app"},
			{Name: "notes", Type: "markdown", Value: "# 备注"},
			{Name: "dry-run", Type: "boolean", Value: "true"},
			{Name: "retries", Type: "integer"},
		},
		Cleared: []string{"基础分支"}, Notes: []string{"已默认选中基础分支 main。"},
		Summary: []string{"任务名：修复登录", "执行目标：沙盒池"},
	}
}

func renderTestTaskDraft(t *testing.T, view *imgateway.TaskDraftView) (string, []map[string]any) {
	t.Helper()
	card, err := renderPlatformReply(imgateway.Reply{ID: "task-draft:1", View: &imgateway.ConversationView{TaskDraft: view}})
	if err != nil || len(card) > platformCardLimitBytes {
		t.Fatalf("render bytes=%d err=%v", len(card), err)
	}
	var document any
	if err := json.Unmarshal([]byte(card), &document); err != nil {
		t.Fatal(err)
	}
	var nodes []map[string]any
	var walk func(any)
	walk = func(node any) {
		switch value := node.(type) {
		case map[string]any:
			if _, ok := value["tag"]; ok {
				nodes = append(nodes, value)
			}
			for _, child := range value {
				walk(child)
			}
		case []any:
			for _, child := range value {
				walk(child)
			}
		}
	}
	walk(document)
	return card, nodes
}

func taskDraftCallbacks(nodes []map[string]any) map[string]map[string]any {
	callbacks := map[string]map[string]any{}
	for _, node := range nodes {
		behaviors, _ := node["behaviors"].([]any)
		for _, behavior := range behaviors {
			value := behavior.(map[string]any)["value"].(map[string]any)
			key := value["action"].(string)
			if field, ok := value["control"].(map[string]any)["field"].(string); ok && value["action"] != "task_draft_text" && value["action"] != "task_draft_inputs" {
				key += ":" + field
			}
			callbacks[key] = value
		}
	}
	return callbacks
}

func TestRenderTaskDraftEditingCardBlocksAndCallbacks(t *testing.T) {
	card, nodes := renderTestTaskDraft(t, testTaskDraftView())
	callbacks := taskDraftCallbacks(nodes)
	for _, action := range []string{"task_draft_text", "task_draft_knowledge", "task_draft_select:git", "task_draft_select:repo", "task_draft_search:repo", "task_draft_select:branch", "task_draft_search:branch", "task_draft_select:flow", "task_draft_select:version", "task_draft_inputs", "task_draft_select:model", "task_draft_run", "task_draft_refresh", "task_draft_discard"} {
		value, ok := callbacks[action]
		if !ok {
			t.Fatalf("missing callback %s in %s", action, card)
		}
		control := value["control"].(map[string]any)
		if value["replyId"] != "task-draft:1" || control["draftId"] != "draft-1" || control["revision"] != float64(4) || control["viewVersion"] != float64(9) {
			t.Fatalf("%s value = %#v", action, value)
		}
	}
	if got := callbacks["task_draft_text"]["control"].(map[string]any)["field"]; got != "title,requirement" {
		t.Fatalf("text fields = %v", got)
	}
	if got := callbacks["task_draft_inputs"]["control"].(map[string]any)["field"]; got != "param_0,param_2,param_3,param_4" {
		t.Fatalf("input fields = %v", got)
	}
	names := map[string]map[string]any{}
	tags := map[string]int{}
	for _, node := range nodes {
		tags[node["tag"].(string)]++
		if name, ok := node["name"].(string); ok {
			if _, duplicated := names[name]; duplicated {
				t.Fatalf("duplicated component name %q", name)
			}
			names[name] = node
		}
	}
	if tags["form"] != 5 || tags["select_static"] != 7 || tags["multi_select_static"] != 1 {
		t.Fatalf("tags = %v", tags)
	}
	if names["requirement"]["input_type"] != "multiline_text" || names["requirement"]["default_value"] != "登录失败时给出明确提示" || names["title"]["default_value"] != "修复登录" {
		t.Fatalf("text inputs = %#v %#v", names["title"], names["requirement"])
	}
	if names["param_2"]["input_type"] != "multiline_text" || names["param_3"]["tag"] != "select_static" || names["param_3"]["initial_option"] != "true" || names["param_4"]["tag"] != "input" || names["param_4"]["input_type"] != nil {
		t.Fatalf("flow inputs = %#v %#v %#v", names["param_2"], names["param_3"], names["param_4"])
	}
	if _, ok := names["param_1"]; ok || !strings.Contains(card, "随代码仓库自动填入：org/app") {
		t.Fatal("repository input must be read-only")
	}
	if !reflect.DeepEqual(names["kb"]["selected_values"], []any{"kb-1"}) || names["keyword_repo"]["default_value"] != "app" {
		t.Fatalf("kb/search = %#v %#v", names["kb"], names["keyword_repo"])
	}
	for _, want := range []string{"沙盒池", "已级联清空：基础分支", "Gitea（需先在 Console 配置）", "显示 1/30 项（匹配“app”）", `"disabled":true`, `"initial_option":"github"`, "丢弃草稿？"} {
		if !strings.Contains(card, want) {
			t.Fatalf("missing %q in %s", want, card)
		}
	}
}

func TestRenderTaskDraftConfirmAndClosedStates(t *testing.T) {
	view := testTaskDraftView()
	view.State, view.Missing = imgateway.TaskDraftConfirming, nil
	card, nodes := renderTestTaskDraft(t, view)
	callbacks := taskDraftCallbacks(nodes)
	if len(callbacks) != 2 || callbacks["task_draft_confirm"]["control"].(map[string]any)["revision"] != float64(4) || callbacks["task_draft_back"] == nil {
		t.Fatalf("confirm callbacks = %v", callbacks)
	}
	if !strings.Contains(card, "请确认创建任务（草稿修订 4）") || !strings.Contains(card, "任务草稿") || !strings.Contains(card, "执行目标：沙盒池") || strings.Contains(card, `"tag":"form"`) {
		t.Fatalf("confirm card = %s", card)
	}
	for state, want := range map[string]string{imgateway.TaskDraftSubmitted: "已创建任务 **task-9**", imgateway.TaskDraftDiscarded: "草稿已丢弃"} {
		closed := &imgateway.TaskDraftView{Version: 10, DraftID: "draft-1", Revision: 4, State: state, TaskID: "task-9"}
		card, nodes := renderTestTaskDraft(t, closed)
		if len(taskDraftCallbacks(nodes)) != 0 || !strings.Contains(card, want) {
			t.Fatalf("%s card = %s", state, card)
		}
	}
	moved := &imgateway.TaskDraftView{Version: 10, DraftID: "draft-1", Revision: 4, State: imgateway.TaskDraftSubmitted, TaskID: "task-9", Notice: "会话当前不在该任务，发送 /task task-9 切换查看。"}
	if card, _ := renderTestTaskDraft(t, moved); !strings.Contains(card, "/task task-9") || strings.Contains(card, "会话已切换") {
		t.Fatalf("submitted notice card = %s", card)
	}
}

func TestRenderTaskDraftCreatingAndFailedStates(t *testing.T) {
	view := testTaskDraftView()
	view.State, view.Missing = imgateway.TaskDraftCreating, nil
	card, nodes := renderTestTaskDraft(t, view)
	if len(taskDraftCallbacks(nodes)) != 0 || !strings.Contains(card, "创建中 · 修订 4") || !strings.Contains(card, "正在创建任务（草稿修订 4）") || !strings.Contains(card, "执行目标：沙盒池") || strings.Contains(card, `"tag":"form"`) {
		t.Fatalf("creating card = %s", card)
	}

	view.State, view.Notice = imgateway.TaskDraftFailed, "所选模型已被策略禁用，请在 Fusion Console 检查后返回修改。"
	card, nodes = renderTestTaskDraft(t, view)
	callbacks := taskDraftCallbacks(nodes)
	if len(callbacks) != 2 || callbacks["task_draft_back"] == nil || callbacks["task_draft_discard"] == nil || callbacks["task_draft_back"]["control"].(map[string]any)["revision"] != float64(4) {
		t.Fatalf("failed callbacks = %v", callbacks)
	}
	for _, want := range []string{"创建未成功 · 修订 4", `"template":"red"`, "**原因** · 所选模型已被策略禁用", "丢弃草稿？"} {
		if !strings.Contains(card, want) {
			t.Fatalf("missing %q in %s", want, card)
		}
	}

	view.Summary = []string{strings.Repeat("很长的摘要", 4000)}
	view.Notice = strings.Repeat("原因", 4000)
	_, nodes = renderTestTaskDraft(t, view)
	if callbacks := taskDraftCallbacks(nodes); callbacks["task_draft_back"] == nil || callbacks["task_draft_discard"] == nil {
		t.Fatalf("truncated failed card dropped actions: %v", callbacks)
	}
}

func TestRenderTaskDraftTimedOutStateAllowsReconfirm(t *testing.T) {
	view := testTaskDraftView()
	view.State, view.Missing, view.Notice = imgateway.TaskDraftTimedOut, nil, "30 分钟内未能确认 Task 是否已创建。请先在 Fusion Console 核对。"
	card, nodes := renderTestTaskDraft(t, view)
	callbacks := taskDraftCallbacks(nodes)
	if len(callbacks) != 3 || callbacks["task_draft_confirm"]["control"].(map[string]any)["revision"] != float64(4) || callbacks["task_draft_back"] == nil || callbacks["task_draft_discard"] == nil {
		t.Fatalf("timed out callbacks = %v", callbacks)
	}
	for _, want := range []string{"结果未确认 · 修订 4", `"template":"orange"`, "任务创建结果未确认（草稿修订 4）", "**请先核对** · 30 分钟内", "重新确认创建？", "可能产生重复任务"} {
		if !strings.Contains(card, want) {
			t.Fatalf("missing %q in %s", want, card)
		}
	}
	view.Summary, view.Notice = []string{strings.Repeat("很长的摘要", 4000)}, strings.Repeat("核对", 4000)
	if _, nodes := renderTestTaskDraft(t, view); len(taskDraftCallbacks(nodes)) != 3 {
		t.Fatal("truncated timed out card dropped actions")
	}
}

func TestRenderTaskDraftLongRequirementIsPreviewOnly(t *testing.T) {
	view := testTaskDraftView()
	view.Requirement = strings.Repeat("需", taskDraftInputLimit+1)
	card, nodes := renderTestTaskDraft(t, view)
	if strings.Contains(card, strings.Repeat("需", taskDraftInputLimit)) || !strings.Contains(card, "共 1001 字") {
		t.Fatal("long requirement must be previewed, not prefilled")
	}
	if got := taskDraftCallbacks(nodes)["task_draft_text"]["control"].(map[string]any)["field"]; got != "title" {
		t.Fatalf("text form must omit requirement, fields = %v", got)
	}
}

func TestRenderTaskDraftTruncatesToCardLimitAndKeepsActions(t *testing.T) {
	view := testTaskDraftView()
	view.Requirement = strings.Repeat("长需求", 5000)
	long := strings.Repeat("很长的候选名称", 30)
	fields := []*imgateway.TaskDraftFieldView{&view.Knowledge, &view.Git, &view.Repository, &view.Branch, &view.Flow, &view.FlowVersion, &view.Model}
	for _, field := range fields {
		field.Options = nil
		for i := 0; i < 50; i++ {
			field.Options = append(field.Options, imgateway.TaskDraftOption{Value: fmt.Sprintf("value-%d", i), Label: fmt.Sprintf("%s-%d", long, i)})
		}
		field.Values, field.Total = []string{"value-49"}, 50
	}
	view.Notice = strings.Repeat("提示", 2000)
	card, nodes := renderTestTaskDraft(t, view)
	callbacks := taskDraftCallbacks(nodes)
	for _, action := range []string{"task_draft_run", "task_draft_refresh", "task_draft_discard"} {
		if callbacks[action] == nil {
			t.Fatalf("truncation dropped %s", action)
		}
	}
	for _, node := range nodes {
		if node["tag"] == "select_static" && node["initial_option"] == nil && node["name"] == nil {
			t.Fatalf("truncation dropped current selection: %#v", node)
		}
	}
	if !strings.Contains(card, "卡片显示") {
		t.Fatalf("missing truncation hint in %d bytes", len(card))
	}
	again, _ := renderTestTaskDraft(t, view)
	if again != card {
		t.Fatal("truncation must be deterministic")
	}
}

func TestRenderTaskDraftCardNeverCarriesCredentials(t *testing.T) {
	card, _ := renderTestTaskDraft(t, testTaskDraftView())
	for _, forbidden := range []string{"token", "secret", "apiKey", "password"} {
		if strings.Contains(strings.ToLower(card), strings.ToLower(forbidden)) {
			t.Fatalf("card leaks %q", forbidden)
		}
	}
}

func TestDecodeTaskDraftCardActions(t *testing.T) {
	control := func(extra map[string]interface{}) map[string]interface{} {
		value := map[string]interface{}{"draftId": "draft-1", "revision": float64(4), "viewVersion": float64(9)}
		for key, item := range extra {
			value[key] = item
		}
		return value
	}
	payload := func(action string, extra map[string]interface{}) channeltypes.CardActionPayload {
		return channeltypes.CardActionPayload{Value: map[string]interface{}{"action": action, "replyId": "task-draft:1", "control": control(extra)}}
	}
	selectRepo := payload("task_draft_select", map[string]interface{}{"field": "repo"})
	selectRepo.Option = "https://github.com/org/app.git"
	knowledge := payload("task_draft_knowledge", nil)
	knowledge.FormValue = map[string]interface{}{"kb": []interface{}{"kb-2", "kb-1"}, "submit_task_draft_knowledge": ""}
	clearedKnowledge := payload("task_draft_knowledge", nil)
	clearedKnowledge.FormValue = map[string]interface{}{}
	text := payload("task_draft_text", map[string]interface{}{"field": "title,requirement"})
	text.FormValue = map[string]interface{}{"title": "新标题", "requirement": "新需求", "submit_task_draft_text": ""}
	search := payload("task_draft_search", map[string]interface{}{"field": "branch"})
	search.FormValue = map[string]interface{}{"keyword_branch": " rel "}
	undeclared := payload("task_draft_text", map[string]interface{}{"field": "title"})
	undeclared.FormValue = map[string]interface{}{"title": "新标题", "requirement": "未声明"}
	nonString := payload("task_draft_inputs", map[string]interface{}{"field": "param_0"})
	nonString.FormValue = map[string]interface{}{"param_0": []interface{}{"x"}}
	optionOnForm := payload("task_draft_text", map[string]interface{}{"field": "title"})
	optionOnForm.Option = "x"
	for _, test := range []struct {
		name    string
		payload channeltypes.CardActionPayload
		want    *imgateway.ControlAction
	}{
		{"select", selectRepo, &imgateway.ControlAction{DraftID: "draft-1", Revision: 4, ViewVersion: 9, Field: "repo", Value: "https://github.com/org/app.git"}},
		{"knowledge sorted", knowledge, &imgateway.ControlAction{DraftID: "draft-1", Revision: 4, ViewVersion: 9, Values: []string{"kb-1", "kb-2"}}},
		{"knowledge cleared", clearedKnowledge, &imgateway.ControlAction{DraftID: "draft-1", Revision: 4, ViewVersion: 9}},
		{"text form", text, &imgateway.ControlAction{DraftID: "draft-1", Revision: 4, ViewVersion: 9, Field: "title,requirement", Inputs: map[string]string{"title": "新标题", "requirement": "新需求"}}},
		{"search", search, &imgateway.ControlAction{DraftID: "draft-1", Revision: 4, ViewVersion: 9, Field: "branch", Inputs: map[string]string{"keyword": "rel"}}},
		{"undeclared field ignored", undeclared, &imgateway.ControlAction{DraftID: "draft-1", Revision: 4, ViewVersion: 9, Field: "title", Inputs: map[string]string{"title": "新标题"}}},
		{"run", payload("task_draft_run", nil), &imgateway.ControlAction{DraftID: "draft-1", Revision: 4, ViewVersion: 9}},
		{"missing draft", channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "task_draft_run", "replyId": "r", "control": map[string]interface{}{"revision": float64(4)}}}, nil},
		{"missing revision", channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "task_draft_run", "replyId": "r", "control": map[string]interface{}{"draftId": "d"}}}, nil},
		{"select without option", payload("task_draft_select", map[string]interface{}{"field": "repo"}), nil},
		{"select unknown field", func() channeltypes.CardActionPayload {
			p := payload("task_draft_select", map[string]interface{}{"field": "title"})
			p.Option = "x"
			return p
		}(), nil},
		{"non-string form value", nonString, nil},
		{"option on form", optionOnForm, nil},
		{"draft keys on other controls", channeltypes.CardActionPayload{Value: map[string]interface{}{"action": "control_refresh", "replyId": "r", "control": map[string]interface{}{"revision": float64(1), "draftId": "d"}}}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, ok := decodeCardAction(test.payload)
			if test.want == nil {
				if ok {
					t.Fatalf("accepted %#v", got)
				}
				return
			}
			if !ok || !reflect.DeepEqual(got.Control, test.want) {
				t.Fatalf("decode = %#v ok=%v, want %#v", got.Control, ok, test.want)
			}
		})
	}
}

func TestTaskDraftActionRejectionToastShowsBusinessMessage(t *testing.T) {
	if got := cardActionToastContent(&imgateway.ActionRejection{Message: "任务名不能为空。"}); got != "任务名不能为空。" {
		t.Fatalf("toast = %q", got)
	}
	if got := cardActionToastContent(imgateway.ErrInvalid); !strings.Contains(got, "输入内容不符合要求") {
		t.Fatalf("toast = %q", got)
	}
}

func FuzzTaskDraftTextAndPreviewHelpers(f *testing.F) {
	f.Add("修复登录超时\n详细日志", "search", 120)
	f.Add("   ", "", 0)
	f.Add(strings.Repeat("ab中", 200), "foo*bar_[1]", -1)

	f.Fuzz(func(t *testing.T, value, keyword string, textBudget int) {
		if textBudget > 4096 {
			textBudget = 4096
		}
		budget := taskDraftBudget{text: textBudget}
		_ = taskDraftEditable(value, budget)
		_ = taskDraftKeywordHint(keyword)
		outText := taskDraftText(value, budget)
		outPreview := taskDraftPreview(value, budget)
		if !utf8.ValidString(value) {
			return
		}
		if !utf8.ValidString(outText) {
			t.Fatalf("taskDraftText produced invalid UTF-8 from valid input")
		}
		if !utf8.ValidString(outPreview) {
			t.Fatalf("taskDraftPreview produced invalid UTF-8 from valid input")
		}
	})
}
