package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
)

var errAssistantConfirmation = errors.New("platform assistant confirmation required")

type assistantConfirmationCapture struct {
	mu      sync.Mutex
	pending *botchannel.AssistantPreparedOperation
	cancel  context.CancelFunc
}

type assistantOperationPreparer interface {
	PrepareAssistantOperation(context.Context, string, string, map[string]any, json.RawMessage) (*botchannel.AssistantPreparedOperation, error)
}

// PrepareAssistantOperation 使用真实操作目录校验输入；此端口不调用业务 handler。
func (bridge *platformOperationBridge) PrepareAssistantOperation(ctx context.Context, userID, id string, query map[string]any, body json.RawMessage) (*botchannel.AssistantPreparedOperation, error) {
	catalog, _, _, ok := bridge.current(ctx, userID)
	if !ok {
		return nil, botchannel.ErrUnauthorized
	}
	definition, _, canonical, err := catalog.Prepare(id, query, body)
	if err != nil || definition.ReadOnly {
		return nil, ErrPlatformAssistantInvalid
	}
	rawQuery, err := json.Marshal(query)
	if err != nil || len(rawQuery)+len(canonical) > 64<<10 {
		return nil, ErrPlatformAssistantInvalid
	}
	contract, ok := catalog.Describe(id)
	if !ok {
		return nil, ErrPlatformAssistantInvalid
	}
	sum := sha256.Sum256([]byte(id + "\x00" + string(rawQuery) + "\x00" + string(canonical)))
	summary := definition.Summary
	if summary == "" {
		summary = id
	}
	return &botchannel.AssistantPreparedOperation{ID: "confirmation:" + hex.EncodeToString(sum[:16]), OperationID: id, Summary: assistantOperationSummary(summary, query, canonical), Query: rawQuery, Body: canonical, ContractDigest: authorityDataDigest(contract), ExpiresAt: time.Now().UTC().Add(15 * time.Minute)}, nil
}

func assistantOperationSummary(summary string, query map[string]any, body json.RawMessage) string {
	parts := []string{summary}
	values := map[string]any{}
	maps.Copy(values, query)
	var fields map[string]any
	_ = json.Unmarshal(body, &fields)
	maps.Copy(values, fields)
	keys := make([]string, 0, len(values))
	for k := range values {
		if assistantSummaryField(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		raw, _ := json.Marshal(values[k])
		if len(raw) <= 300 && len(parts) < 12 {
			parts = append(parts, k+": "+string(raw))
		}
	}
	return truncateRunes(strings.Join(parts, "\n"), 1600)
}

func assistantSummaryField(key string) bool {
	lower := strings.ToLower(key)
	if strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "password") || strings.Contains(lower, "credential") {
		return false
	}
	switch key {
	case "id", "name", "title", "category", "content", "query", "enabled", "expectedRevision", "expectedTagRevision", "version", "scope", "fromScope", "targetScope", "artifactKind", "artifactVersion", "updateLatest":
		return true
	default:
		return strings.HasSuffix(key, "Id") || strings.HasSuffix(key, "Ids")
	}
}

// propose 的互斥区只冻结第一个写意图；随后取消模型轮，不让模型消费 pending 继续编写结果。
func (capture *assistantConfirmationCapture) propose(operation *botchannel.AssistantPreparedOperation) error {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if capture.pending != nil {
		return errAssistantConfirmation
	}
	capture.pending = operation
	capture.cancel()
	return errAssistantConfirmation
}

func (capture *assistantConfirmationCapture) snapshot() *botchannel.AssistantPreparedOperation {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return capture.pending
}
