package smartapproval

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

type Outcome string

const (
	OutcomeAllow Outcome = "allow"
	OutcomeAsk   Outcome = "ask"
)

const (
	defaultTimeout         = 45 * time.Second
	maxReasonRunes         = 120
	switchModeReasonText   = "计划已完成，确认切回执行模式"
	protectedPathText      = "涉及受保护模式或配置路径"
	classifierTimeoutText  = "智能审批超时，请人工确认"
	classifierFallbackText = "智能审批不可用，请人工确认"
)

// Decision holds the outcome of evaluating a pending tool permission request.
type Decision struct {
	Outcome Outcome
	Risk    string
	Reason  string
}

// Model describes the frozen model route reused for smart approval review.
type Model struct {
	Protocol     string
	BaseURL      string
	APIKey       string
	ModelID      string
	ProviderID   string
	Subscription bool
}

// Request carries the trusted execution context and pending tool metadata.
type Request struct {
	WorkDir      string
	UserPrompt   string
	ToolTitle    string
	ToolKind     string
	ToolInput    string
	MCPServer    string
	MCPTool      string
	PolicyHint   string
	ReadOnlyMCP   bool
	UntrustedMCP  bool
	Model         Model
	OverrideModel *Model
}

// Reviewer evaluates whether a pending tool call can run automatically under smart approval.
type Reviewer struct {
	client        *http.Client
	timeout       time.Duration
	overrideModel *Model
	noReasoning   sync.Map
}

// NewReviewer constructs a Reviewer with a bounded HTTP client and default timeout.
func NewReviewer() *Reviewer {
	return NewReviewerWithModel(nil)
}

// NewReviewerWithModel constructs a Reviewer that optionally routes classification to a dedicated model.
func NewReviewerWithModel(override *Model) *Reviewer {
	var copied *Model
	if override != nil && override.canClassify() {
		m := *override
		m.Protocol = normalizeProtocol(m.Protocol)
		copied = &m
	}
	return &Reviewer{
		client:        safehttp.New(defaultTimeout),
		timeout:       defaultTimeout,
		overrideModel: copied,
	}
}

// NewReviewerFromEnv constructs a Reviewer using optional dedicated classifier env vars when valid.
func NewReviewerFromEnv() *Reviewer {
	modelID := strings.TrimSpace(os.Getenv("FUSION_SMART_APPROVAL_MODEL_ID"))
	baseURL := strings.TrimSpace(os.Getenv("FUSION_SMART_APPROVAL_BASE_URL"))
	apiKey := strings.TrimSpace(os.Getenv("FUSION_SMART_APPROVAL_API_KEY"))
	protocol := strings.TrimSpace(os.Getenv("FUSION_SMART_APPROVAL_PROTOCOL"))
	if protocol == "" {
		protocol = "openai-chat-completions"
	}
	candidate := Model{
		Protocol:   protocol,
		BaseURL:    baseURL,
		APIKey:     apiKey,
		ModelID:    modelID,
		ProviderID: strings.TrimSpace(os.Getenv("FUSION_SMART_APPROVAL_PROVIDER_ID")),
	}
	if !candidate.canClassify() {
		return NewReviewer()
	}
	return NewReviewerWithModel(&candidate)
}

func normalizeProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "openai-responses", "openai_responses", "responses":
		return "openai-responses"
	case "openai-chat-completions", "openai_chat_completions", "openai-compatible", "openai", "chat-completions":
		return "openai-chat-completions"
	case "anthropic-messages", "anthropic_messages", "anthropic":
		return "anthropic-messages"
	default:
		return ""
	}
}

func (m Model) canClassify() bool {
	if strings.TrimSpace(m.APIKey) == "" || strings.TrimSpace(m.ModelID) == "" {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(m.BaseURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return false
	}
	return normalizeProtocol(m.Protocol) != ""
}

// Decide applies deterministic guardrails and read-only fast paths before calling the model classifier.
func (r *Reviewer) Decide(ctx context.Context, req Request) Decision {
	if req.ToolKind == "switch_mode" {
		return Decision{Outcome: OutcomeAsk, Reason: switchModeReasonText}
	}
	if touchesProtectedPath(req.WorkDir, req.ToolTitle, req.ToolInput) {
		return Decision{Outcome: OutcomeAsk, Reason: protectedPathText}
	}
	if req.ReadOnlyMCP || ((req.ToolKind == "read" || req.ToolKind == "search") && !req.UntrustedMCP) {
		return Decision{Outcome: OutcomeAllow}
	}
	if req.OverrideModel != nil && req.OverrideModel.canClassify() {
		copied := *req.OverrideModel
		copied.Protocol = normalizeProtocol(copied.Protocol)
		req.Model = copied
	} else if r != nil && r.overrideModel != nil && r.overrideModel.canClassify() {
		req.Model = *r.overrideModel
	}
	if !req.Model.canClassify() {
		return Decision{Outcome: OutcomeAsk, Reason: classifierFallbackText}
	}
	decision, err := r.classifyWithModel(ctx, req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Decision{Outcome: OutcomeAsk, Reason: classifierTimeoutText}
		}
		return Decision{Outcome: OutcomeAsk, Reason: classifierFallbackText}
	}
	return decision
}

var protectedMarkers = []string{
	".git/hooks",
	".git/config",
	".claude",
	".codex",
	".pi",
	".dsh",
	".agent-home",
	".ssh",
	".gnupg",
}

func touchesProtectedPath(workDir, title, input string) bool {
	cleanDir := strings.ReplaceAll(strings.TrimSpace(workDir), "\\", "/")
	for _, raw := range []string{title, input} {
		text := strings.ReplaceAll(raw, "\\", "/")
		if cleanDir != "" {
			text = strings.ReplaceAll(text, cleanDir, "<workdir>")
		}
		if containsProtectedMarker(text) {
			return true
		}
	}
	return false
}

func containsProtectedMarker(text string) bool {
	for _, marker := range protectedMarkers {
		offset := 0
		for {
			idx := strings.Index(text[offset:], marker)
			if idx < 0 {
				break
			}
			start := offset + idx
			end := start + len(marker)
			if isBoundaryBefore(text, start) && isBoundaryAfter(text, end) {
				return true
			}
			offset = end
		}
	}
	return false
}

func isBoundaryBefore(text string, idx int) bool {
	if idx == 0 {
		return true
	}
	switch text[idx-1] {
	case '/', '\\', ' ', '\t', '\n', '\r', '"', '\'', '=', ':', '(', '{', '[':
		return true
	default:
		return false
	}
}

func isBoundaryAfter(text string, idx int) bool {
	if idx >= len(text) {
		return true
	}
	switch text[idx] {
	case '/', '\\', ' ', '\t', '\n', '\r', '"', '\'', ',', ';', ')', '}', ']':
		return true
	default:
		return false
	}
}

func sanitizeReason(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	runes := []rune(cleaned)
	if len(runes) > maxReasonRunes {
		return strings.TrimSpace(string(runes[:maxReasonRunes]))
	}
	return cleaned
}
