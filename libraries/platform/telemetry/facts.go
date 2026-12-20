package observability

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

// FactStore 是三种执行场景共同使用的持久计量入口；Write 成功后才可确认源 journal。
type FactStore interface {
	Write(context.Context, string, string, []observation.Fact) error
	Read(context.Context, string, []string) (map[string]FactSummary, error)
}

// FactSummary 由数据库对唯一调用求和；没有用量与真实零值分别表达。
type FactSummary struct {
	Complete                                                                                          bool
	Generation, Sequence                                                                              uint64
	InputTokens, OutputTokens, UnclassifiedTokens, ReasoningTokens, CacheReadTokens, CacheWriteTokens int64
	CostMicros, ActiveMillis                                                                          int64
	Calls, Turns, ToolCalls                                                                           int64
	UsageKnown, CostKnown, TimingKnown                                                                bool
}

type GreptimeFacts struct{ backend *httpBackend }

func NewGreptimeFacts(config BackendConfig) (*GreptimeFacts, error) {
	backend, err := newHTTPBackend(config, "greptimedb")
	if err != nil {
		return nil, err
	}
	return &GreptimeFacts{backend: backend}, nil
}

// Write 用源端固定的事件键和时间幂等写入；部分批次失败可原样重传整个批次。
func (s *GreptimeFacts) Write(ctx context.Context, workspace, execution string, facts []observation.Fact) error {
	if err := validateFacts(workspace, execution, facts); err != nil {
		return err
	}
	var data, timing []observation.Fact
	for _, fact := range facts {
		if fact.Kind == "timing" || fact.Kind == "seal" {
			timing = append(timing, fact)
		} else {
			data = append(data, fact)
		}
	}
	var pending []observation.Fact
	for _, marker := range timing {
		marker.ID += "/pending"
		marker.Complete, marker.UsageKnown, marker.CostKnown = false, false, false
		pending = append(pending, marker)
	}
	if err := s.writeBatch(ctx, pending); err != nil {
		return err
	}
	if err := s.writeBatch(ctx, data); err != nil {
		return err
	}
	// 先撤销当前版本的完整性，再写数据；只有全部确认后才能发布结束标记。
	return s.writeBatch(ctx, timing)
}

func validateFacts(workspace, execution string, facts []observation.Fact) error {
	for _, f := range facts {
		if err := f.Validate(); err != nil {
			return err
		}
		if f.WorkspaceID != workspace || f.ExecutionID != execution {
			return errors.New("observation scope mismatch")
		}
	}
	return nil
}

func (s *GreptimeFacts) writeBatch(ctx context.Context, facts []observation.Fact) error {
	for start := 0; start < len(facts); start += 1000 {
		end := min(start+1000, len(facts))
		rows := make([]string, 0, end-start)
		for _, f := range facts[start:end] {
			rows = append(rows, factValues(f))
		}
		_, err := s.sql(ctx, "INSERT INTO fusion_execution_facts_v1 ("+factColumns+") VALUES "+strings.Join(rows, ","))
		if err != nil {
			return err
		}
	}
	return nil
}

func factValues(f observation.Fact) string {
	values := []string{sqlLiteral(f.At.UTC().Format(time.RFC3339Nano)), sqlLiteral(f.WorkspaceID), sqlLiteral(f.ExecutionID), sqlLiteral(f.ID), sqlLiteral(f.Kind), sqlLiteral(f.NodeID), sqlLiteral(f.AgentID), sqlLiteral(f.AttemptID), sqlLiteral(f.ModelID), sqlLiteral(f.ProviderID)}
	for _, n := range []int64{f.InputTokens, f.OutputTokens, f.UnclassifiedTokens, f.ReasoningTokens, f.CacheReadTokens, f.CacheWriteTokens, f.CostMicros} {
		values = append(values, strconv.FormatInt(n, 10))
	}
	values = append(values, strconv.FormatBool(f.CostKnown), strconv.FormatBool(f.UsageKnown), sqlLiteral(f.CostSource), sqlLiteral(f.PriceReleaseID), strconv.FormatInt(f.ActiveMillis, 10), strconv.FormatBool(f.Complete), strconv.FormatUint(f.Generation, 10), strconv.FormatUint(f.Sequence, 10), strconv.FormatInt(f.Quantity, 10))
	return "(" + strings.Join(values, ",") + ")"
}

// Read 在数据库内聚合全部调用，不受 Trace 明细分页和采样影响。
func (s *GreptimeFacts) Read(ctx context.Context, workspace string, executions []string) (map[string]FactSummary, error) {
	return s.read(ctx, workspace, executions, false)
}

// ReadNodes 与执行总计共用同一聚合规则，只增加节点分组。
func (s *GreptimeFacts) ReadNodes(ctx context.Context, workspace, execution string) (map[string]FactSummary, error) {
	return s.read(ctx, workspace, []string{execution}, true)
}

func (s *GreptimeFacts) read(ctx context.Context, workspace string, executions []string, byNode bool) (map[string]FactSummary, error) {
	group := "execution_id"
	if byNode {
		group += ",node_id"
	}
	rows, err := s.queryFacts(ctx, workspace, executions, group)
	if err != nil {
		return nil, err
	}
	result := map[string]FactSummary{}
	for _, row := range rows {
		value, err := factSummary(row)
		if err != nil {
			return nil, err
		}
		key := row["execution_id"]
		if byNode {
			key = row["node_id"]
		}
		result[key] = value
	}
	return result, nil
}

func (s *GreptimeFacts) queryFacts(ctx context.Context, workspace string, executions []string, group string) ([]map[string]string, error) {
	if workspace == "" || len(executions) > 200 {
		return nil, errors.New("invalid observation query scope")
	}
	if len(executions) == 0 {
		return nil, nil
	}
	ids := make([]string, len(executions))
	for i, id := range executions {
		if id == "" {
			return nil, errors.New("empty observation execution")
		}
		ids[i] = sqlLiteral(id)
	}
	where := "workspace_id=" + sqlLiteral(workspace) + " AND execution_id IN (" + strings.Join(ids, ",") + ")"
	return s.sql(ctx, factsQuery(where, group))
}

type ModelFacts struct {
	ProviderID, ModelID string
	Summary             FactSummary
}

// ReadModels 按实际调用的模型分组，混合协作不会把全部成本记在 Root 的绑定模型上。
func (s *GreptimeFacts) ReadModels(ctx context.Context, workspace string, executions []string) (map[string][]ModelFacts, error) {
	rows, err := s.queryFacts(ctx, workspace, executions, "execution_id,model_id,provider_id")
	if err != nil {
		return nil, err
	}
	result := map[string][]ModelFacts{}
	for _, row := range rows {
		summary, err := factSummary(row)
		if err != nil {
			return nil, err
		}
		if summary.Calls == 0 {
			continue
		}
		id := row["execution_id"]
		result[id] = append(result[id], ModelFacts{ModelID: row["model_id"], ProviderID: row["provider_id"], Summary: summary})
	}
	return result, nil
}

func factSummary(row map[string]string) (FactSummary, error) {
	var value FactSummary
	fields := map[string]*int64{"unclassified_tokens": &value.UnclassifiedTokens, "input_tokens": &value.InputTokens, "output_tokens": &value.OutputTokens, "reasoning_tokens": &value.ReasoningTokens, "cache_read_tokens": &value.CacheReadTokens, "cache_write_tokens": &value.CacheWriteTokens, "cost_micros": &value.CostMicros, "calls": &value.Calls, "turns": &value.Turns, "tool_calls": &value.ToolCalls}
	for name, target := range fields {
		n, err := strconv.ParseInt(row[name], 10, 64)
		if err != nil || n < 0 {
			return value, fmt.Errorf("invalid observation aggregate %s", name)
		}
		*target = n
	}
	if text := row["active_millis"]; text != "" && text != "null" {
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil || n < 0 {
			return value, errors.New("invalid observation duration")
		}
		value.ActiveMillis, value.TimingKnown = n, true
	}
	setFactCoverage(&value, row)
	return value, nil
}

func (s *GreptimeFacts) sql(ctx context.Context, statement string) ([]map[string]string, error) {
	form := url.Values{"sql": []string{statement}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.backend.endpoint+"/v1/sql?db="+url.QueryEscape(s.backend.database), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.backend.authorize(request)
	response, err := s.backend.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("GreptimeDB observation request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GreptimeDB observation request returned %s", response.Status)
	}
	return decodeGreptimeRows(io.LimitReader(response.Body, 16<<20))
}

func setFactCoverage(value *FactSummary, row map[string]string) {
	value.UsageKnown = value.Calls > 0 && row["complete"] == "true" && row["unknown_usage"] == "0" && row["usage_covered"] == "true"
	value.Complete = row["complete"] == "true"
	value.Generation, _ = strconv.ParseUint(row["source_generation"], 10, 64)
	value.Sequence, _ = strconv.ParseUint(row["source_sequence"], 10, 64)
	value.CostKnown = value.Complete && value.Calls > 0 && row["unknown_costs"] == "0" && row["cost_covered"] == "true"
}
