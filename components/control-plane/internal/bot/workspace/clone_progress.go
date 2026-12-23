package conversationworkspace

import "time"

const (
	maxCloneProgressEntries    = 128
	maxCloneProgressLinesCount = 16
	maxCloneProgressLineLength = 256
)

func validCloneProgressStage(stage string) bool {
	switch stage {
	case "connecting", "enumerating", "counting", "compressing", "receiving", "resolving", "checkout":
		return true
	default:
		return false
	}
}

func validPrintableASCII(text string) bool {
	if len(text) == 0 || len(text) > maxCloneProgressLineLength {
		return false
	}
	for index := 0; index < len(text); index++ {
		ch := text[index]
		if ch < 0x20 || ch > 0x7e {
			return false
		}
	}
	return true
}

func validCloneProgressLine(line RepositoryCloneProgressLine) bool {
	if !validCloneProgressStage(line.Stage) || !validPrintableASCII(line.Text) {
		return false
	}
	if line.Percent != nil && (*line.Percent < 0 || *line.Percent > 100) {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, line.UpdatedAt)
	return err == nil
}

func validCloneProgressLines(lines []RepositoryCloneProgressLine) []RepositoryCloneProgressLine {
	if len(lines) == 0 {
		return nil
	}
	result := make([]RepositoryCloneProgressLine, 0, min(len(lines), maxCloneProgressLinesCount))
	for _, line := range lines {
		if len(result) == maxCloneProgressLinesCount {
			break
		}
		if validCloneProgressLine(line) {
			result = append(result, line)
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// validCloneProgress 限定运行时快照的公开字段；坏进度不影响仓库列表，也不伪造百分比。
// 例如单个异常 line（非 ASCII 字符、坏时间戳或超长文本）会被丢弃，而外层合法进度继续保留。
func validCloneProgress(values []RepositoryCloneProgress) []RepositoryCloneProgress {
	result := make([]RepositoryCloneProgress, 0, min(len(values), maxCloneProgressEntries))
	for _, value := range values {
		if len(result) == maxCloneProgressEntries {
			break
		}
		if !validIdentifier(value.ID) || !validCloneResultPath(value.Path) || value.Percent != nil && (*value.Percent < 0 || *value.Percent > 100) {
			continue
		}
		if !validCloneProgressStage(value.Stage) {
			continue
		}
		value.Lines = validCloneProgressLines(value.Lines)
		result = append(result, value)
	}
	return result
}
