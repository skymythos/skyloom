package platformcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
)

const maxReportBytes = 64 << 10

type recallHit struct {
	KnowledgeBaseID string  `json:"knowledgeBaseId"`
	IndexVersion    string  `json:"indexVersion"`
	ChunkID         string  `json:"chunkId,omitempty"`
	PageID          string  `json:"pageId"`
	Path            string  `json:"path"`
	Title           string  `json:"title"`
	Revision        uint64  `json:"revision"`
	Content         string  `json:"content"`
	Score           float64 `json:"score"`
}

type recallResult struct {
	EvidenceID        string      `json:"evidenceId"`
	AuthorizationMode string      `json:"authorizationMode"`
	Query             string      `json:"query"`
	Hits              []recallHit `json:"hits"`
}

type usageReport struct {
	ReportID    string                 `json:"reportId"`
	EvidenceID  string                 `json:"evidenceId"`
	WorkNodeID  string                 `json:"workNodeId,omitempty"`
	Attempt     int                    `json:"attempt,omitempty"`
	Skill       string                 `json:"skill,omitempty"`
	Helpfulness string                 `json:"helpfulness"`
	Uses        []knowledgequality.Hit `json:"uses"`
	IssueCodes  []string               `json:"issueCodes,omitempty"`
}

// SaveDocOptions 描述保存工作区知识文档所需的参数与内容来源。
type SaveDocOptions struct {
	KnowledgeBaseID  string
	DocumentID       string
	Path             string
	Title            string
	Content          string
	ContentFile      string
	UseStdin         bool
	ExpectedRevision uint64
	JSONOut          bool
}

// RunKnowledgeRecall 执行受控实时知识召回并写出格式化结果。
func RunKnowledgeRecall(ctx context.Context, out io.Writer, cfg Config, query string, limit int, jsonOut bool) error {
	query = strings.TrimSpace(query)
	if query == "" || limit < 1 || limit > 20 {
		return errors.New("query is required and limit must be between 1 and 20")
	}
	raw, handled, err := postKnowledgeRecall(ctx, out, cfg, query, limit)
	if err != nil || handled {
		return err
	}
	if jsonOut {
		return writeIndentedJSON(out, raw)
	}
	return renderRecallText(out, raw)
}

func postKnowledgeRecall(ctx context.Context, out io.Writer, cfg Config, query string, limit int) ([]byte, bool, error) {
	cli, err := cfg.resolveClient()
	if err != nil {
		return nil, true, writeRecallUnboundNotice(out)
	}
	payload := map[string]any{"query": query, "limit": limit}
	if cli.workNodeID != "" {
		payload["workNodeId"] = cli.workNodeID
	}
	if cli.attempt > 0 {
		payload["attempt"] = cli.attempt
	}
	raw, _, err := cli.post(ctx, "/knowledge/recall", payload)
	if err == nil {
		return raw, false, nil
	}
	if isRecallUnboundError(raw) {
		return nil, true, writeRecallUnboundNotice(out)
	}
	return nil, false, err
}

func renderRecallText(out io.Writer, raw []byte) error {
	var res recallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	if len(res.Hits) == 0 {
		_, err := fmt.Fprintln(out, "No matching knowledge is currently accessible.")
		return err
	}
	for idx, hit := range res.Hits {
		if idx > 0 {
			_, _ = fmt.Fprintln(out)
		}
		_, _ = fmt.Fprintf(out, "## %s (%s@%d)\n\n%s\n", hit.Title, hit.Path, hit.Revision, hit.Content)
	}
	return nil
}

func isRecallUnboundError(raw []byte) bool {
	var apiErr apiErrorBody
	return json.Unmarshal(raw, &apiErr) == nil && apiErr.Code == "knowledge.recall_unbound"
}

func writeRecallUnboundNotice(out io.Writer) error {
	_, err := fmt.Fprintln(out, "No Project Knowledge Recall policy is bound to this task.")
	return err
}

// RunKnowledgeReport 校验并上报知识召回使用反馈。
func RunKnowledgeReport(ctx context.Context, out io.Writer, cfg Config, filename string) error {
	report, err := readUsageReport(filename)
	if err != nil {
		return err
	}
	cli, err := cfg.resolveClient()
	if err != nil {
		return writeRecallUnboundNotice(out)
	}
	if report.WorkNodeID == "" {
		report.WorkNodeID = cli.workNodeID
	}
	if report.Attempt == 0 {
		report.Attempt = cli.attempt
	}
	if err := validateUsageReport(report); err != nil {
		return err
	}
	return postUsageReport(ctx, out, cli, report)
}

func postUsageReport(ctx context.Context, out io.Writer, cli *client, report usageReport) error {
	raw, _, err := cli.post(ctx, "/knowledge/report", report)
	if err != nil {
		if isRecallUnboundError(raw) {
			return writeRecallUnboundNotice(out)
		}
		return err
	}
	var receipt struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &receipt); err != nil {
		return fmt.Errorf("decode knowledge usage receipt: %w", err)
	}
	if receipt.ID != report.ReportID || receipt.Status != "accepted" {
		return errors.New("knowledge usage report was not accepted")
	}
	return json.NewEncoder(out).Encode(receipt)
}

// RunKnowledgeBases 列举当前工作区可见的知识库。
func RunKnowledgeBases(ctx context.Context, out io.Writer, cfg Config, query string, limit, offset int, jsonOut bool) error {
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	payload := map[string]any{"limit": limit, "offset": offset}
	if strings.TrimSpace(query) != "" {
		payload["query"] = strings.TrimSpace(query)
	}
	raw, _, err := cli.post(ctx, "/knowledge/bases/list", payload)
	if err != nil {
		return err
	}
	return renderKnowledgePayload(out, raw, jsonOut)
}

// RunKnowledgeDocsList 列举指定工作区知识库中的可见文档。
func RunKnowledgeDocsList(ctx context.Context, out io.Writer, cfg Config, kbID, query string, limit, offset int, jsonOut bool) error {
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	payload := map[string]any{"knowledgeBaseId": strings.TrimSpace(kbID), "limit": limit, "offset": offset}
	if strings.TrimSpace(query) != "" {
		payload["query"] = strings.TrimSpace(query)
	}
	raw, _, err := cli.post(ctx, "/knowledge/documents/list", payload)
	if err != nil {
		return err
	}
	return renderKnowledgePayload(out, raw, jsonOut)
}

// RunKnowledgeDocsGet 读取工作区知识文档正文、版本号与索引状态。
func RunKnowledgeDocsGet(ctx context.Context, out io.Writer, cfg Config, kbID, docID string, jsonOut bool) error {
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	raw, _, err := cli.post(ctx, "/knowledge/documents/get", map[string]any{
		"knowledgeBaseId": strings.TrimSpace(kbID),
		"documentId":      strings.TrimSpace(docID),
	})
	if err != nil {
		return err
	}
	return renderKnowledgePayload(out, raw, jsonOut)
}

// RunKnowledgeDocsSave 保存并立即发布工作区知识文档。
func RunKnowledgeDocsSave(ctx context.Context, in io.Reader, out io.Writer, cfg Config, opts SaveDocOptions) error {
	content, err := resolveSaveContent(in, opts)
	if err != nil {
		return err
	}
	if strings.TrimSpace(opts.DocumentID) == "" && strings.TrimSpace(opts.Path) == "" {
		return errors.New("either --path (new document) or --doc (update) is required")
	}
	cli, err := cfg.resolveClient()
	if err != nil {
		return err
	}
	payload := map[string]any{
		"knowledgeBaseId":  strings.TrimSpace(opts.KnowledgeBaseID),
		"title":            strings.TrimSpace(opts.Title),
		"content":          content,
		"expectedRevision": opts.ExpectedRevision,
	}
	if strings.TrimSpace(opts.DocumentID) != "" {
		payload["documentId"] = strings.TrimSpace(opts.DocumentID)
	}
	if strings.TrimSpace(opts.Path) != "" {
		payload["path"] = strings.TrimSpace(opts.Path)
	}
	raw, _, err := cli.post(ctx, "/knowledge/documents/save", payload)
	if err != nil {
		return err
	}
	return renderKnowledgePayload(out, raw, opts.JSONOut)
}

func resolveSaveContent(stdin io.Reader, opts SaveDocOptions) (string, error) {
	sources := 0
	if opts.Content != "" {
		sources++
	}
	if strings.TrimSpace(opts.ContentFile) != "" {
		sources++
	}
	if opts.UseStdin {
		sources++
	}
	if sources != 1 {
		return "", errors.New("specify exactly one of --content, --content-file, or --stdin")
	}
	if opts.Content != "" {
		return opts.Content, nil
	}
	if opts.UseStdin {
		raw, err := io.ReadAll(io.LimitReader(stdin, 256<<10))
		return string(raw), err
	}
	raw, err := os.ReadFile(filepath.Clean(opts.ContentFile))
	return string(raw), err
}

func renderKnowledgePayload(out io.Writer, raw []byte, jsonOut bool) error {
	if jsonOut {
		return writeIndentedJSON(out, raw)
	}
	var check apiErrorBody
	if json.Unmarshal(raw, &check) == nil && check.Status == "error" && check.Code != "" {
		return fmt.Errorf("knowledge operation failed: %s", check.Code)
	}
	return writeIndentedJSON(out, raw)
}

func readUsageReport(filename string) (usageReport, error) {
	cleaned := filepath.Clean(strings.TrimSpace(filename))
	dir, base := filepath.Split(cleaned)
	if base == "." || base == "" {
		return usageReport{}, errors.New("usage report file is required")
	}
	if dir == "" {
		dir = "."
	}
	file, err := os.OpenInRoot(dir, base)
	if err != nil {
		return usageReport{}, fmt.Errorf("open usage report: %w", err)
	}
	defer func() { _ = file.Close() }()
	var report usageReport
	decoder := json.NewDecoder(io.LimitReader(file, maxReportBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil {
		return usageReport{}, fmt.Errorf("decode usage report: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return usageReport{}, errors.New("usage report must contain one JSON object")
	}
	if info, err := file.Stat(); err != nil || info.Size() > maxReportBytes {
		return usageReport{}, fmt.Errorf("usage report exceeds %d bytes", maxReportBytes)
	}
	return report, nil
}

func validateUsageReport(report usageReport) error {
	if strings.TrimSpace(report.ReportID) == "" || strings.TrimSpace(report.EvidenceID) == "" {
		return errors.New("usage report requires stable reportId and evidenceId")
	}
	switch report.Helpfulness {
	case "helpful", "partial", "unhelpful", "unknown":
	default:
		return errors.New("usage report helpfulness is invalid")
	}
	for _, hit := range report.Uses {
		if err := validateUsageReportHit(hit); err != nil {
			return err
		}
	}
	return nil
}

func validateUsageReportHit(hit knowledgequality.Hit) error {
	if strings.TrimSpace(hit.KnowledgeBaseID) == "" || strings.TrimSpace(hit.DocumentID) == "" || strings.TrimSpace(hit.RevisionID) == "" {
		return errors.New("usage report references require knowledgeBaseId, documentId, and revisionId")
	}
	switch hit.Usage {
	case "used", "cited", "rejected":
		return nil
	default:
		return errors.New("usage report use is invalid")
	}
}
