package chatbridge

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestConfigurationAndRequestBoundaries(t *testing.T) {
	config := Config{Path: Path, ModelAlias: ModelAlias, Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
		t.Fatal("invalid request resolved model")
		return llmgateway.ResolvedModel{}, nil
	})}
	for _, mutate := range []func(*Config){func(c *Config) { c.Token = "" }, func(c *Config) { c.Models = nil }, func(c *Config) { c.Path = "bad" }, func(c *Config) { c.ModelAlias = "" }, func(c *Config) { c.HealthPath = Path }, func(c *Config) { c.HealthPath = "bad" }} {
		input := config
		mutate(&input)
		if _, err := New(input); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
	config.Client = &http.Client{}
	config.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	handler, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if config.Client.Timeout != 0 || config.Client.CheckRedirect != nil {
		t.Fatal("caller client mutated")
	}
	for _, test := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, Path, "", http.StatusNotFound}, {http.MethodPost, Path + "?key=override", "{}", http.StatusNotFound},
		{http.MethodPost, Path, "null", http.StatusBadRequest}, {http.MethodPost, Path, "{} {}", http.StatusBadRequest},
		{http.MethodPost, Path, `{"model":"fusion-memory","messages":[]}`, http.StatusBadRequest},
		{http.MethodPost, Path, `{"model":"fusion-memory","messages":[{}],"stream":null}`, http.StatusBadRequest},
	} {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		request.Header.Set("Authorization", "Bearer bridge-token")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.want {
			t.Fatalf("%s => %d", test.body, response.Code)
		}
	}
}

func TestModelBudgetStartsBeforeResolution(t *testing.T) {
	handler, err := New(Config{Path: Path, ModelAlias: ModelAlias, Token: "bridge-token", Models: resolverFunc(func(ctx context.Context) (llmgateway.ResolvedModel, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > requestTimeout {
			t.Error("resolver has no total budget")
		}
		model := chatModel("http://user:secret@private.invalid")
		return model, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	response := callBridge(handler, `{"model":"fusion-memory","messages":[{}]}`)
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "private") {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
}
