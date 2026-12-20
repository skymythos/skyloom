package project

import (
	"fmt"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxActiveCloneProgress = 128
const maxCloneProgressLine = 512
const maxCloneProgressLines = 16
const maxCloneProgressLineText = 256
const maxCloneLeafDisplayLength = 180

// sessionCloneProgress 是单次 Git clone 的瞬时视图。percent 只表示 Git 当前阶段的真实百分比。
type sessionCloneProgress struct {
	ID      string                     `json:"id"`
	Path    string                     `json:"path"`
	Stage   string                     `json:"stage"`
	Percent *int                       `json:"percent,omitempty"`
	Lines   []sessionCloneProgressLine `json:"lines,omitempty"`
}

// sessionCloneProgressLine 是清洗重构后的规范化 Git 阶段行，用于在前端终端按阶段原地刷新。
type sessionCloneProgressLine struct {
	Stage     string `json:"stage"`
	Text      string `json:"text"`
	Percent   *int   `json:"percent,omitempty"`
	Done      bool   `json:"done,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

type activeCloneProgress struct {
	mu             sync.Mutex
	value          sessionCloneProgress
	workspaceID    string
	conversationID string
	projectID      string
	directory      string
	ownedDirectory os.FileInfo
}

type cloneProgressRegistry struct {
	mu     sync.Mutex
	active map[string]*activeCloneProgress
}

// begin 仅在请求取得目标目录所有权后登记；空 ID、重复 ID 或容量耗尽时 clone 继续执行但不采集。
// 例如 id=job-1 且目录 repo 已创建，返回 connecting；相同 id 的并发请求不会替换原记录。
func (registry *cloneProgressRegistry) begin(id, workspaceID, conversationID, projectID, directory string, owned os.FileInfo) *activeCloneProgress {
	if id == "" {
		return nil
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.active == nil {
		registry.active = make(map[string]*activeCloneProgress)
	}
	if len(registry.active) >= maxActiveCloneProgress || registry.active[id] != nil {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	entry := &activeCloneProgress{
		value: sessionCloneProgress{
			ID:    id,
			Path:  path.Join("repositories", directory),
			Stage: "connecting",
			Lines: []sessionCloneProgressLine{formatInitialCloningLine(directory, now)},
		},
		workspaceID: workspaceID, conversationID: conversationID, projectID: projectID,
		directory: directory, ownedDirectory: owned,
	}
	registry.active[id] = entry
	return entry
}

// end 只删除本次登记的指针，避免旧请求终止时删掉同 ID 的新请求。
func (registry *cloneProgressRegistry) end(id string, entry *activeCloneProgress) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.active[id] == entry {
		delete(registry.active, id)
	}
}

// snapshot 在目录已授权打开后读取同一 scope 的记录，并核实目标仍是 clone 创建的目录。
// 例如同一 workspace 下其他 conversation 的 job 不会出现在响应中；目录被替换也不会曝光。
func (registry *cloneProgressRegistry) snapshot(root *os.Root, workspaceID, conversationID, projectID string) ([]sessionCloneProgress, map[string]struct{}) {
	registry.mu.Lock()
	entries := make([]*activeCloneProgress, 0, len(registry.active))
	for _, entry := range registry.active {
		if entry.workspaceID == workspaceID && entry.conversationID == conversationID && entry.projectID == projectID {
			entries = append(entries, entry)
		}
	}
	registry.mu.Unlock()
	values := make([]sessionCloneProgress, 0, len(entries))
	directories := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		info, err := root.Lstat(entry.directory)
		if err != nil || !info.IsDir() || !os.SameFile(info, entry.ownedDirectory) {
			continue
		}
		entry.mu.Lock()
		value := cloneProgressSnapshotValue(entry.value)
		entry.mu.Unlock()
		values = append(values, value)
		directories[entry.directory] = struct{}{}
	}
	return values, directories
}

func cloneProgressSnapshotValue(value sessionCloneProgress) sessionCloneProgress {
	value.Percent = copyOptionalInt(value.Percent)
	if len(value.Lines) == 0 {
		return value
	}
	lines := make([]sessionCloneProgressLine, len(value.Lines))
	for index, line := range value.Lines {
		line.Percent = copyOptionalInt(line.Percent)
		lines[index] = line
	}
	value.Lines = lines
	return value
}

func copyOptionalInt(value *int) *int {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func equalOptionalInt(left, right *int) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func formatInitialCloningLine(directory, now string) sessionCloneProgressLine {
	return sessionCloneProgressLine{
		Stage:     "connecting",
		Text:      "Cloning into '" + safeCloneLeafDirectory(directory) + "'...",
		UpdatedAt: now,
	}
}

func isSafeLeafByte(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '_' || ch == '-'
}

// safeCloneLeafDirectory 提取安全的可打印目录名，避免未受信任路径字符进入终端文本。
// 例如 repo-0123456789abcdef/fusion-harness -> fusion-harness，异常或空目录名回退为 repository。
func safeCloneLeafDirectory(directory string) string {
	leaf := path.Base(strings.TrimSuffix(directory, "/"))
	var builder strings.Builder
	for index := 0; index < len(leaf) && builder.Len() < maxCloneLeafDisplayLength; index++ {
		if isSafeLeafByte(leaf[index]) {
			builder.WriteByte(leaf[index])
		}
	}
	sanitized := builder.String()
	if sanitized == "" || sanitized == "." || sanitized == ".." {
		return "repository"
	}
	return sanitized
}

var clonePhaseStages = map[string]string{
	"Enumerating objects": "enumerating",
	"Counting objects":    "counting",
	"Compressing objects": "compressing",
	"Receiving objects":   "receiving",
	"Resolving deltas":    "resolving",
	"Checking out files":  "checkout",
	"Updating files":      "checkout",
}

var cloneProgressDetailPattern = regexp.MustCompile(`^(remote: )?(Enumerating objects|Counting objects|Compressing objects|Receiving objects|Resolving deltas|Checking out files|Updating files): +([0-9]{1,3})%(?: \(([0-9]{1,20}/[0-9]{1,20})\))?(?:, ([0-9]{1,12}(?:\.[0-9]{1,2})? (?:bytes|B|KiB|MiB|GiB|TiB))(?: \| ([0-9]{1,12}(?:\.[0-9]{1,2})? (?:bytes|B|KiB|MiB|GiB|TiB)/s))?)?(, done\.)?$`)
var cloneEnumeratingCountPattern = regexp.MustCompile(`^(remote: )?Enumerating objects: ([0-9]{1,20})(, done\.)?$`)

type cloneProgressParser struct {
	entry   *activeCloneProgress
	line    []byte
	discard bool
}

func newCloneProgressParser(entry *activeCloneProgress) *cloneProgressParser {
	return &cloneProgressParser{entry: entry, line: make([]byte, 0, 128)}
}

// Write 以 CR/LF 为记录边界，只缓存最多 512 字节。未知文本和原始 stderr 不进入进度视图。
func (parser *cloneProgressParser) Write(chunk []byte) (int, error) {
	if parser.entry == nil {
		return len(chunk), nil
	}
	for _, b := range chunk {
		if b == '\r' || b == '\n' {
			if !parser.discard {
				parser.accept(string(parser.line))
			}
			parser.line = parser.line[:0]
			parser.discard = false
			continue
		}
		if parser.discard {
			continue
		}
		if len(parser.line) == maxCloneProgressLine {
			parser.line = parser.line[:0]
			parser.discard = true
			continue
		}
		parser.line = append(parser.line, b)
	}
	return len(chunk), nil
}

// trimProgressLine 清理 Git TTY/sideband 行尾空白和清除控制序列，不处理行中任意 ANSI 控制码。
// 例如 "Receiving objects:  42% (4/9)\x1b[K  " -> "Receiving objects:  42% (4/9)"。
func trimProgressLine(line string) string {
	for {
		trimmed := strings.TrimRight(line, " \t")
		trimmed = strings.TrimSuffix(trimmed, "\x1b[K")
		if trimmed == line {
			return trimmed
		}
		line = trimmed
	}
}

func parseCanonicalProgressLine(line string) (sessionCloneProgressLine, bool) {
	trimmed := trimProgressLine(line)
	if match := cloneProgressDetailPattern.FindStringSubmatch(trimmed); match != nil {
		return buildDetailProgressLine(match)
	}
	if match := cloneEnumeratingCountPattern.FindStringSubmatch(trimmed); match != nil {
		return buildEnumeratingCountLine(match)
	}
	return sessionCloneProgressLine{}, false
}

func buildDetailProgressLine(match []string) (sessionCloneProgressLine, bool) {
	stage, ok := clonePhaseStages[match[2]]
	if !ok {
		return sessionCloneProgressLine{}, false
	}
	percent, err := strconv.Atoi(match[3])
	if err != nil || percent > 100 {
		return sessionCloneProgressLine{}, false
	}
	var builder strings.Builder
	builder.WriteString(match[1])
	builder.WriteString(match[2])
	fmt.Fprintf(&builder, ": %3d%%", percent)
	if match[4] != "" {
		builder.WriteString(" (" + match[4] + ")")
	}
	if match[5] != "" {
		builder.WriteString(", " + match[5])
	}
	if match[6] != "" {
		builder.WriteString(" | " + match[6])
	}
	if match[7] != "" {
		builder.WriteString(match[7])
	}
	text := builder.String()
	if len(text) == 0 || len(text) > maxCloneProgressLineText {
		return sessionCloneProgressLine{}, false
	}
	return sessionCloneProgressLine{
		Stage:   stage,
		Text:    text,
		Percent: &percent,
		Done:    match[7] != "",
	}, true
}

func buildEnumeratingCountLine(match []string) (sessionCloneProgressLine, bool) {
	text := match[1] + "Enumerating objects: " + match[2] + match[3]
	if len(text) > maxCloneProgressLineText {
		return sessionCloneProgressLine{}, false
	}
	return sessionCloneProgressLine{
		Stage: "enumerating",
		Text:  text,
		Done:  match[3] != "",
	}, true
}

// recordStageLine 将新阶段行按 stage 原地覆盖，并在阶段切换时标记前置阶段完成。
// 例如 receiving 从 9% 推进到 73% 时只覆盖 receiving 行，不新增重复行。
func recordStageLine(lines []sessionCloneProgressLine, next sessionCloneProgressLine, now string) []sessionCloneProgressLine {
	foundIndex := -1
	for index := range lines {
		if lines[index].Stage == next.Stage {
			foundIndex = index
			continue
		}
		lines[index].Done = true
	}
	if foundIndex >= 0 {
		current := lines[foundIndex]
		next.UpdatedAt = now
		if current.Text == next.Text && equalOptionalInt(current.Percent, next.Percent) && current.Done == next.Done {
			next.UpdatedAt = current.UpdatedAt
		}
		next.Percent = copyOptionalInt(next.Percent)
		lines[foundIndex] = next
		return lines
	}
	next.UpdatedAt = now
	next.Percent = copyOptionalInt(next.Percent)
	if len(lines) >= maxCloneProgressLines {
		copy(lines, lines[1:])
		lines[len(lines)-1] = next
		return lines
	}
	return append(lines, next)
}

func (parser *cloneProgressParser) accept(line string) {
	parsed, ok := parseCanonicalProgressLine(line)
	if !ok {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	parser.entry.mu.Lock()
	parser.entry.value.Stage = parsed.Stage
	parser.entry.value.Percent = copyOptionalInt(parsed.Percent)
	parser.entry.value.Lines = recordStageLine(parser.entry.value.Lines, parsed, now)
	parser.entry.mu.Unlock()
}

type cloneProgressWriter struct {
	output *limitedCloneOutput
	parser *cloneProgressParser
}

func (writer *cloneProgressWriter) Write(chunk []byte) (int, error) {
	_, _ = writer.parser.Write(chunk)
	return writer.output.Write(chunk)
}
