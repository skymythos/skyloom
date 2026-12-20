package knowledgequality

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

type GreptimeConfig struct {
	Endpoint, Database, Username, Password string
	HTTPClient                             *http.Client
}

type GreptimeDB struct {
	config GreptimeConfig
	client *http.Client
}

var safeIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func NewGreptimeDB(config GreptimeConfig) (*GreptimeDB, error) {
	parsed, err := url.Parse(strings.TrimRight(config.Endpoint, "/"))
	if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("GreptimeDB endpoint must be a safe HTTP(S) base URL")
	}
	if config.Database == "" {
		config.Database = "public"
	}
	if !safeIdentifier.MatchString(config.Database) {
		return nil, errors.New("GreptimeDB database must be a safe identifier")
	}
	client := config.HTTPClient
	if client == nil {
		client = safehttp.New(10 * time.Second)
	}
	return &GreptimeDB{config: config, client: client}, nil
}

func (backend *GreptimeDB) Query(ctx context.Context, query Query) ([]Event, error) {
	if strings.TrimSpace(query.WorkspaceID) == "" || query.From.IsZero() || query.To.IsZero() || !query.To.After(query.From) || strings.ContainsAny(query.WorkspaceID+query.TaskID+query.FlowID+query.KnowledgeBaseID, "\r\n\x00") {
		return nil, errors.New("knowledge quality query requires a safe workspace and valid time range")
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 500
	}
	if limit > 5000 {
		limit = 5000
	}
	where := []string{"workspace_id = " + sqlString(query.WorkspaceID), "occurred_at >= " + sqlString(query.From.UTC().Format(time.RFC3339Nano)), "occurred_at < " + sqlString(query.To.UTC().Format(time.RFC3339Nano))}
	if query.TaskID != "" {
		where = append(where, "task_id = "+sqlString(query.TaskID))
	}
	if query.FlowID != "" {
		where = append(where, "flow_id = "+sqlString(query.FlowID))
	}
	if query.KnowledgeBaseID != "" {
		where = append(where, "knowledge_base_ids LIKE "+sqlString("%\""+query.KnowledgeBaseID+"\"%"))
	}
	statement := "SELECT event_json FROM " + backend.config.Database + ".fusion_knowledge_events_v1 WHERE " + strings.Join(where, " AND ") + " ORDER BY occurred_at DESC LIMIT " + strconv.Itoa(limit)
	form := url.Values{"sql": []string{statement}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(backend.config.Endpoint, "/")+"/v1/sql?db="+url.QueryEscape(backend.config.Database), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if backend.config.Username != "" || backend.config.Password != "" {
		request.SetBasicAuth(backend.config.Username, backend.config.Password)
	}
	response, err := backend.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("query GreptimeDB knowledge quality: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("query GreptimeDB knowledge quality returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}
	return decodeEvents(body)
}

type greptimeSQLResponse struct {
	Code   int    `json:"code"`
	Error  string `json:"error"`
	Output []struct {
		Records *struct {
			Schema struct {
				Columns []struct {
					Name string `json:"name"`
				} `json:"column_schemas"`
			} `json:"schema"`
			Rows [][]json.RawMessage `json:"rows"`
		} `json:"records"`
	} `json:"output"`
}

func decodeEvents(body []byte) ([]Event, error) {
	var result greptimeSQLResponse
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return nil, err
	}
	if result.Code != 0 {
		return nil, fmt.Errorf("GreptimeDB query failed: %s", result.Error)
	}
	events := []Event{}
	for _, output := range result.Output {
		if output.Records == nil {
			continue
		}
		column := -1
		for i, c := range output.Records.Schema.Columns {
			if c.Name == "event_json" {
				column = i
				break
			}
		}
		if column < 0 {
			return nil, errors.New("GreptimeDB knowledge quality response lacks event_json")
		}
		for _, row := range output.Records.Rows {
			if column >= len(row) {
				continue
			}
			var encoded string
			if err := json.Unmarshal(row[column], &encoded); err != nil {
				return nil, err
			}
			var event Event
			if err := json.Unmarshal([]byte(encoded), &event); err != nil {
				return nil, err
			}
			events = append(events, event)
		}
	}
	return events, nil
}
func sqlString(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
