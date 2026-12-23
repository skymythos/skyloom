package sandboxdiagnostics

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func PersistedReport(request sandboxdiagnostic.Request, evidence []sandboxdiagnostic.Evidence) sandboxdiagnostic.Report {
	report := sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "completed", Evidence: evidence,
		Text:        "目标现场不可用，或请求指定的是历史执行范围。本次只读取了控制面已保存的证据，未进入原 Sandbox。请根据 evidence 分析状态与失败记录；这些记录不能证明当前文件、进程或历史网络传输的具体原因。",
		Limitations: []string{"没有原 Sandbox 的实时文件、进程和 Git 现场证据。", "诊断未创建、恢复或重试业务运行时。", "克隆回执没有环境代次，不能当作指定代次的现场证明；工具轨迹仅包含有限页元数据。"},
	}
	if len(evidence) == 0 {
		report.Limitations = append(report.Limitations, "该范围没有可用的持久化取证记录。")
	}
	return BoundReport(report)
}

func FailedReport(request sandboxdiagnostic.Request, evidence []sandboxdiagnostic.Evidence) sandboxdiagnostic.Report {
	// 现场失败时仍会在调用方合并持久证据，不能用此处的空切片推断没有记录。
	report := sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "failed", Evidence: evidence,
		Text:        "未能完成经过身份验证的 Sandbox 现场诊断。以下仅提供控制面此前保存的证据，不能据此声称进入了现场。",
		Limitations: []string{"没有原 Sandbox 的实时文件、进程和 Git 现场证据。", "诊断未创建、恢复或重试业务运行时。", "克隆回执没有环境代次，不能当作指定代次的现场证明；工具轨迹仅包含有限页元数据。", "现场连接、证书验证或原生诊断执行未成功；没有可信的实时取证报告。"},
	}
	return BoundReport(report)
}

// BoundReport 裁剪回执确保能保存到会话事件流；裁剪仅影响展示，不扩大取证范围。
func BoundReport(report sandboxdiagnostic.Report) sandboxdiagnostic.Report {
	var textCut, evidenceCut, limitationsCut bool
	report.Text, textCut = diagnosticText(report.Text, 16000)
	report.Evidence, evidenceCut = boundDiagnosticEvidence(report.Evidence)
	report.Limitations, limitationsCut = boundDiagnosticLimitations(report.Limitations)
	if textCut || evidenceCut || limitationsCut {
		report.Limitations = append(report.Limitations, "报告长度已裁剪，证据并非完整日志或完整工具轨迹。")
	}
	return compactDiagnosticReceipt(report)
}

// JSON 转义也计入限额，为父回执的原始问题和身份字段保留空间。
func compactDiagnosticReceipt(report sandboxdiagnostic.Report) sandboxdiagnostic.Report {
	for iteration := range 4 {
		raw, _ := json.Marshal(report)
		if len(raw) <= 48<<10 {
			if iteration > 0 {
				report.Limitations = append(report.Limitations, "报告因序列化长度被进一步裁剪。")
			}
			return report
		}
		report.Text, _ = diagnosticText(report.Text, len(report.Text)/2)
		for i := range report.Evidence {
			report.Evidence[i].Text, _ = diagnosticText(report.Evidence[i].Text, len(report.Evidence[i].Text)/2)
			report.Evidence[i].Source, _ = diagnosticText(report.Evidence[i].Source, len(report.Evidence[i].Source)/2)
		}
		for i := range report.Limitations {
			report.Limitations[i], _ = diagnosticText(report.Limitations[i], len(report.Limitations[i])/2)
		}
	}
	report.Limitations = append(report.Limitations, "报告因序列化长度被进一步裁剪。")
	return report
}

func boundDiagnosticEvidence(input []sandboxdiagnostic.Evidence) ([]sandboxdiagnostic.Evidence, bool) {
	truncated := false
	evidence := make([]sandboxdiagnostic.Evidence, 0, min(len(input), 24))
	remaining := 12000
	for _, item := range input {
		if remaining <= 0 || len(evidence) == 24 {
			truncated = true
			break
		}
		text, cut := diagnosticText(item.Text, min(remaining, 4000))
		source, sourceCut := diagnosticText(item.Source, 100)
		truncated = truncated || cut || sourceCut
		evidence = append(evidence, sandboxdiagnostic.Evidence{Source: source, Text: text})
		remaining -= len(text)
	}
	return evidence, truncated
}

func boundDiagnosticLimitations(input []string) ([]string, bool) {
	truncated := false
	limitations := make([]string, 0, min(len(input), 8)+1)
	for _, item := range input {
		if len(limitations) == 8 {
			truncated = true
			break
		}
		text, cut := diagnosticText(item, 500)
		truncated = truncated || cut
		limitations = append(limitations, text)
	}
	return limitations, truncated
}

func diagnosticText(text string, budget int) (string, bool) {
	text = strings.ToValidUTF8(text, "�")
	if len(text) <= budget {
		return text, false
	}
	text = text[:budget]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text, true
}
