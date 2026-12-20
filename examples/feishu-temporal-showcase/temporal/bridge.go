// Package showcase adapts the Fusion Automation cowork HTTP contract
// (run-create / run-get envelopes) to a Temporal workflow.
package showcase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

const maxResponseBytes = 4 << 20

const (
	CreatePath = "/api/v1/cowork/run-create"
	GetPath    = "/api/v1/cowork/run-get"
)

type CreateInput struct {
	BaseURL      string         `json:"baseUrl"`
	RequestKey   string         `json:"requestKey"`
	WorkspaceID  string         `json:"workspaceId"`
	DefinitionID string         `json:"definitionId"`
	Revision     uint64         `json:"revision"`
	Inputs       map[string]any `json:"inputs"`
}
type CreateOutput struct{ ID, Status string }
type GetInput struct{ BaseURL, WorkspaceID, RunID string }
type GetOutput struct{ ID, Status, Failure string }

type envelope struct {
	Code string          `json:"code"`
	Data json.RawMessage `json:"data"`
}

type runData struct{ ID, Status, Failure string }

// IdempotencyKey stays stable across activity retries of one workflow execution.
func IdempotencyKey(requestKey string) string {
	sum := sha256.Sum256([]byte(requestKey))
	return "cowork-" + hex.EncodeToString(sum[:])
}

func do(ctx context.Context, method, target string, body []byte, key string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	return http.DefaultClient.Do(req)
}

func decode(resp *http.Response) (runData, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return runData{}, err
	}
	if len(raw) > maxResponseBytes {
		return runData{}, fmt.Errorf("response body exceeds %d bytes", maxResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return runData{}, fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return runData{}, err
	}
	if env.Code != "ok" {
		return runData{}, fmt.Errorf("envelope code %q", env.Code)
	}
	var data runData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return runData{}, err
	}
	if data.ID == "" {
		return runData{}, fmt.Errorf("envelope data missing id")
	}
	return data, nil
}

// CreateRun submits a run with a stable Idempotency-Key.
func CreateRun(ctx context.Context, in CreateInput) (CreateOutput, error) {
	body, err := json.Marshal(map[string]any{"workspaceId": in.WorkspaceID, "definitionId": in.DefinitionID, "revision": in.Revision, "inputs": in.Inputs})
	if err != nil {
		return CreateOutput{}, err
	}
	resp, err := do(ctx, http.MethodPost, strings.TrimSuffix(in.BaseURL, "/")+CreatePath, body, IdempotencyKey(in.RequestKey))
	if err != nil {
		return CreateOutput{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := decode(resp)
	if err != nil {
		return CreateOutput{}, fmt.Errorf("run-create: %w", err)
	}
	return CreateOutput{ID: data.ID, Status: data.Status}, nil
}

func GetRun(ctx context.Context, in GetInput) (GetOutput, error) {
	target := strings.TrimSuffix(in.BaseURL, "/") + GetPath + "?" + (url.Values{"workspaceId": {in.WorkspaceID}, "runId": {in.RunID}}).Encode()
	resp, err := do(ctx, http.MethodGet, target, nil, "")
	if err != nil {
		return GetOutput{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := decode(resp)
	if err != nil {
		return GetOutput{}, fmt.Errorf("run-get: %w", err)
	}
	return GetOutput(data), nil
}

// CoworkWorkflow creates the run, then polls once per virtual second.
func CoworkWorkflow(ctx workflow.Context, in CreateInput) (string, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: time.Millisecond, MaximumAttempts: 3},
	})
	in.RequestKey = workflow.GetInfo(ctx).WorkflowExecution.ID + ":" + workflow.GetInfo(ctx).WorkflowExecution.RunID
	var created CreateOutput
	if err := workflow.ExecuteActivity(ctx, CreateRun, in).Get(ctx, &created); err != nil {
		return "", err
	}
	for {
		var got GetOutput
		if err := workflow.ExecuteActivity(ctx, GetRun, GetInput{BaseURL: in.BaseURL, WorkspaceID: in.WorkspaceID, RunID: created.ID}).Get(ctx, &got); err != nil {
			return "", err
		}
		switch got.Status {
		case "succeeded":
			return got.ID, nil
		case "failed":
			return "", fmt.Errorf("run %s failed: %s", got.ID, got.Failure)
		case "canceled":
			return "", fmt.Errorf("run %s canceled: %s", got.ID, got.Failure)
		}
		if err := workflow.Sleep(ctx, time.Second); err != nil {
			return "", err
		}
	}
}
