package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	agentbotremote "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/remote"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/jackc/pgx/v5/pgxpool"
)

const smokeSentinel = "FUSION_AGENT_BOT_OK"

type smokeSummary struct {
	OK                 bool   `json:"ok"`
	GatewayID          string `json:"gatewayId"`
	GatewayRevision    uint64 `json:"gatewayRevision"`
	CredentialRevision uint64 `json:"credentialRevision"`
	LogicalModel       string `json:"logicalModel"`
	ModelCalls         int    `json:"modelCalls"`
	InputTokens        int    `json:"inputTokens"`
	OutputTokens       int    `json:"outputTokens"`
	Stream             bool   `json:"stream"`
	DeltaCount         int    `json:"deltaCount"`
}

func main() {
	endpoint := flag.String("endpoint", strings.TrimSpace(os.Getenv("FUSION_AGENT_BOT_ENDPOINT")), "Agent Bot Server origin")
	timeout := flag.Duration("timeout", 120*time.Second, "complete smoke timeout")
	stream := flag.Bool("stream", false, "verify remote visible-text streaming")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	summary, err := runSmoke(ctx, strings.TrimSpace(*endpoint), *stream)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Agent Bot smoke failed: %s\n", err)
		os.Exit(1)
	}
	if err = json.NewEncoder(os.Stdout).Encode(summary); err != nil {
		fmt.Fprintln(os.Stderr, "encode Agent Bot smoke summary")
		os.Exit(1)
	}
}

func runSmoke(ctx context.Context, endpoint string, stream bool) (smokeSummary, error) {
	databaseURL := strings.TrimSpace(os.Getenv("FUSION_DATABASE_URL"))
	keyFile := strings.TrimSpace(os.Getenv("FUSION_ENCRYPTION_KEY_FILE"))
	tokenFile := strings.TrimSpace(os.Getenv("FUSION_AGENT_BOT_TOKEN_FILE"))
	if databaseURL == "" || keyFile == "" || tokenFile == "" || endpoint == "" {
		return smokeSummary{}, errors.New("smoke configuration is incomplete")
	}

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return smokeSummary{}, errors.New("open smoke database")
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return smokeSummary{}, errors.New("ping smoke database")
	}
	platformKey, err := llmgateway.LoadEncryptionKey(keyFile)
	if err != nil {
		return smokeSummary{}, errors.New("load smoke encryption key")
	}
	keys, err := llmgateway.NewAESKeyProvider("local-v1", platformKey)
	if err != nil {
		return smokeSummary{}, errors.New("open smoke key provider")
	}
	registry := llmgateway.NewService(llmgateway.NewPostgresRepository(pool), keys)
	resolver, err := workspaceagent.NewPlatformModelResolver(registry)
	if err != nil {
		return smokeSummary{}, errors.New("open smoke model resolver")
	}
	lock, err := resolver.Lock(ctx)
	if err != nil {
		return smokeSummary{}, errors.New("lock smoke model")
	}
	model, err := resolver.Resolve(ctx, lock)
	if err != nil {
		return smokeSummary{}, errors.New("resolve smoke model")
	}
	token, err := agentbotremote.LoadTokenFile(tokenFile)
	if err != nil {
		return smokeSummary{}, errors.New("load smoke Agent Bot token")
	}
	runtime, err := agentbotremote.NewClient(agentbotremote.ClientConfig{Endpoint: endpoint, Token: token, CAFile: strings.TrimSpace(os.Getenv("FUSION_AGENT_BOT_CA_FILE"))})
	if err != nil {
		return smokeSummary{}, errors.New("open smoke Agent Bot client")
	}
	defer runtime.Close()

	expected := smokeExpectedText(stream)
	request := agentruntime.RuntimeRequest{
		Protocol: model.Protocol, BaseURL: model.BaseURL, APIKey: model.APIKey, Model: model.Model, MaxOutputTokens: model.MaxOutputTokens,
		SystemPrompt: "Return exactly the requested sentinel sequence and no other text.", UserMessage: "Reply exactly with " + expected + ".",
		Budget: agentruntime.RuntimeBudget{Timeout: 120 * time.Second, MaxModelCalls: 1, MaxToolCalls: 0},
	}
	var deltaMu sync.Mutex
	deltaCount := 0
	streamedText := strings.Builder{}
	if stream {
		request.OnTextDelta = func(_ context.Context, delta string) error {
			deltaMu.Lock()
			defer deltaMu.Unlock()
			deltaCount++
			_, _ = streamedText.WriteString(delta)
			return nil
		}
	}
	result, err := runtime.Run(ctx, request)
	if err != nil {
		if os.Getenv("FUSION_AGENT_BOT_SMOKE_PROBE_GATEWAY") == "1" {
			status, probeErr := probeGatewayStatus(ctx, model)
			if probeErr != nil {
				return smokeSummary{}, errors.New("invoke smoke Agent Bot; Gateway probe failed")
			}
			catalogStatus, modelPresent, catalogErr := probeGatewayCatalog(ctx, model)
			if catalogErr != nil {
				return smokeSummary{}, fmt.Errorf("invoke smoke Agent Bot; Gateway responses status %d; model catalog probe failed", status)
			}
			return smokeSummary{}, fmt.Errorf("invoke smoke Agent Bot; Gateway responses status %d; models status %d; selected model present %t", status, catalogStatus, modelPresent)
		}
		return smokeSummary{}, errors.New("invoke smoke Agent Bot")
	}
	if strings.TrimSpace(result.Text) != expected || result.Usage.ModelCalls != 1 {
		return smokeSummary{}, errors.New("smoke response contract failed")
	}
	deltaMu.Lock()
	streamContractOK := !stream || deltaCount > 0 && strings.TrimSpace(streamedText.String()) == expected
	deltaMu.Unlock()
	if !streamContractOK {
		return smokeSummary{}, errors.New("smoke stream contract failed")
	}
	return smokeSummary{
		OK: true, GatewayID: lock.GatewayID, GatewayRevision: lock.GatewayRevision,
		CredentialRevision: lock.CredentialRevision, LogicalModel: lock.LogicalModel,
		ModelCalls: result.Usage.ModelCalls, InputTokens: result.Usage.InputTokens, OutputTokens: result.Usage.OutputTokens,
		Stream: stream, DeltaCount: deltaCount,
	}, nil
}

func smokeExpectedText(stream bool) string {
	if !stream {
		return smokeSentinel
	}
	parts := make([]string, 12)
	for index := range parts {
		parts[index] = smokeSentinel
	}
	return strings.Join(parts, " ")
}

func probeGatewayStatus(ctx context.Context, model modelconfig.FrozenModel) (int, error) {
	endpoint, err := gatewayEndpoint(model.BaseURL, "responses")
	if err != nil {
		return 0, err
	}
	payload, err := json.Marshal(map[string]any{
		"model": model.Model, "input": "Reply exactly with " + smokeSentinel + ".", "store": false, "max_output_tokens": 32,
	})
	if err != nil {
		return 0, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Authorization", "Bearer "+model.APIKey)
	request.Header.Set("Content-Type", "application/json")
	client := safehttp.NewWithHeaderTimeout(30*time.Second, 30*time.Second, true)
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
	return response.StatusCode, nil
}

func probeGatewayCatalog(ctx context.Context, model modelconfig.FrozenModel) (int, bool, error) {
	endpoint, err := gatewayEndpoint(model.BaseURL, "models")
	if err != nil {
		return 0, false, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, false, err
	}
	request.Header.Set("Authorization", "Bearer "+model.APIKey)
	client := safehttp.NewWithHeaderTimeout(30*time.Second, 30*time.Second, true)
	response, err := client.Do(request)
	if err != nil {
		return 0, false, err
	}
	defer response.Body.Close()
	limited := io.LimitReader(response.Body, 1<<20)
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, limited)
		return response.StatusCode, false, nil
	}
	var catalog struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.NewDecoder(limited).Decode(&catalog) != nil {
		return response.StatusCode, false, errors.New("invalid model catalog")
	}
	for _, candidate := range catalog.Data {
		if candidate.ID == model.Model {
			return response.StatusCode, true, nil
		}
	}
	return response.StatusCode, false, nil
}

func gatewayEndpoint(baseURL, resource string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("invalid Gateway URL")
	}
	path := strings.TrimRight(parsed.Path, "/")
	if path == "" {
		path = "/v1"
	}
	parsed.Path = path + "/" + resource
	return parsed.String(), nil
}
