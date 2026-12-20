package llmgateway

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestApiGoCatalogMetadata(t *testing.T) {
	const payload = `{"data":[
		{"id":"model-b","context_window":1050000,"max_completion_tokens":8192,"capabilities":{"responses":true,"chat_completions":false,"vision":true}},
		{"id":"model-a","context_size":128000,"context_window":64000,"max_output_tokens":16384,"max_completion_tokens":4096,"capabilities":{"anthropic_messages":true,"responses":true,"chat_completions":true,"embeddings":true,"gemini_generate_content":true}},
		{"id":"model-a","context_size":1}, {"id":"bad model"}
	]}`
	want := []DiscoveredModel{
		{ModelID: "model-a", ContextWindowTokens: 128000, MaxOutputTokens: 16384, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions}, SupportsEmbeddings: true},
		{ModelID: "model-b", ContextWindowTokens: 1050000, MaxOutputTokens: 8192, InputModalities: []string{"text", "image"}, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}},
	}
	for _, base := range []string{"https://api.apigo.ai", "https://api.apigo.ai/v1/", "https://API.APIGO.AI:443/"} {
		t.Run(base, func(t *testing.T) {
			endpoint, err := modelCatalogURL(base)
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeModelCatalog(strings.NewReader(payload), endpoint)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("catalog = %#v, %v", got, err)
			}
		})
	}
	for _, base := range []string{"https://other.example", "https://api.apigo.ai.other.example", "http://api.apigo.ai", "https://api.apigo.ai:8443", "https://api.apigo.ai/proxy"} {
		t.Run(base, func(t *testing.T) {
			endpoint, _ := modelCatalogURL(base)
			got, err := decodeModelCatalog(strings.NewReader(payload), endpoint)
			if err != nil || !reflect.DeepEqual(got, []DiscoveredModel{{ModelID: "model-a"}, {ModelID: "model-b"}}) {
				t.Fatalf("generic catalog = %#v, %v", got, err)
			}
		})
	}
}

func TestApiGoDeepSeekCapacityMetadata(t *testing.T) {
	const payload = `{"data":[{"id":"deepseek-v4.1-flash","object":"model","owned_by":"apigo.ai","capabilities":{"anthropic_messages":true,"chat_completions":true,"embeddings":false,"gemini_generate_content":false,"responses":true,"text":true,"vision":true},"context_window":1000000,"max_input_tokens":1000000,"max_output_tokens":384000,"modality_input":["text","image"]}]}`
	got, err := decodeModelCatalog(strings.NewReader(payload), "https://api.apigo.ai/v1/models")
	want := []DiscoveredModel{{ModelID: "deepseek-v4.1-flash", ContextWindowTokens: 1000000, MaxOutputTokens: 384000, InputModalities: []string{"text", "image"}, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog = %#v, %v", got, err)
	}
}

func TestApiGoCatalogInvalidMetadataDoesNotInventCapabilities(t *testing.T) {
	for _, size := range []string{`null`, `0`, `-1`, `1.5`, `"128000"`, `{}`, `9007199254740992`, `9223372036854775808`} {
		t.Run(size, func(t *testing.T) {
			payload := `{"data":[{"id":"model-a","context_size":` + size + `,"context_window":64000,"capabilities":{"responses":"true","anthropic_messages":false,"chat_completions":true,"vision":true}}]}`
			got, err := decodeModelCatalog(strings.NewReader(payload), "https://api.apigo.ai/v1/models")
			want := []DiscoveredModel{{ModelID: "model-a", ContextWindowTokens: 64000, InputModalities: []string{"text", "image"}, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("catalog = %#v, %v", got, err)
			}
		})
	}
	got, err := decodeModelCatalog(strings.NewReader(`{"data":[{"id":"legacy"},{"id":"malformed","context_window":false,"capabilities":[]},{"id":"unknown","capabilities":{"vision":true}}]}`), "https://api.apigo.ai/v1/models")
	if err != nil || !reflect.DeepEqual(got, []DiscoveredModel{{ModelID: "legacy"}, {ModelID: "malformed"}, {ModelID: "unknown", InputModalities: []string{"text", "image"}}}) {
		t.Fatalf("catalog = %#v, %v", got, err)
	}
}

func TestApiGoCatalogReadsOnlyExplicitOutputLimits(t *testing.T) {
	payload := `{"data":[
		{"id":"explicit-output","context_size":1000000,"max_output_tokens":16384,"max_completion_tokens":4096},
		{"id":"completion-fallback","context_size":1000000,"max_output_tokens":false,"max_completion_tokens":8192},
		{"id":"unknown-output","context_size":1000000}
	]}`
	got, err := decodeModelCatalog(strings.NewReader(payload), "https://api.apigo.ai/v1/models")
	want := []DiscoveredModel{
		{ModelID: "completion-fallback", ContextWindowTokens: 1000000, MaxOutputTokens: 8192},
		{ModelID: "explicit-output", ContextWindowTokens: 1000000, MaxOutputTokens: 16384},
		{ModelID: "unknown-output", ContextWindowTokens: 1000000},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog = %#v, %v", got, err)
	}
}

func TestModelCatalogPayloadLimits(t *testing.T) {
	for _, payload := range []string{`{"data":[`, `{"data":[]} trailing`, strings.Repeat(" ", 8<<20) + `{"data":[]}`} {
		if _, err := decodeModelCatalog(strings.NewReader(payload), "https://api.apigo.ai/v1/models"); !errors.Is(err, ErrDiscoveryFailed) {
			t.Fatalf("invalid catalog error = %v", err)
		}
	}
	// Extended catalog payloads can legitimately exceed the old ID-only 1 MiB limit.
	payload := `{"data":[{"id":"model-a","pricing":"` + strings.Repeat("x", 1<<20) + `"}]}`
	if got, err := decodeModelCatalog(strings.NewReader(payload), "https://api.apigo.ai/v1/models"); err != nil || len(got) != 1 {
		t.Fatalf("extended catalog = %#v, %v", got, err)
	}
}

type discoveryRoundTrip func(*http.Request) (*http.Response, error)

func (f discoveryRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDiscoverApiGoModelsReadsMetadataWithoutSaving(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	registry.httpClient = &http.Client{Transport: discoveryRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.apigo.ai/v1/models" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("discovery did not use the requested endpoint and transient credential")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"model-a","context_window":128000,"max_output_tokens":8192,"capabilities":{"anthropic_messages":true},"billing_unit":"1M","pricing_headline":{"input_usd_per_1m":0.25,"output_usd_per_1m":2.5}}]}`))}, nil
	})}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	got, err := registry.DiscoverModels(admin, DiscoverModelsRequest{BaseURL: "https://api.apigo.ai/v1", APIKey: "fixture-key", IncludeMetadata: true})
	if err != nil || len(got) != 1 || got[0].Pricing == nil || got[0].Pricing.Input != 0.25 || got[0].Pricing.Output != 2.5 || got[0].ContextWindowTokens != 128000 || got[0].MaxOutputTokens != 8192 || !reflect.DeepEqual(got[0].SupportedProtocols, []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages}) {
		t.Fatalf("discovered = %#v, %v", got, err)
	}
	gateways, err := registry.ListAdmin(admin)
	if err != nil || len(gateways) != 0 {
		t.Fatal("discovery persisted gateway configuration")
	}
}
