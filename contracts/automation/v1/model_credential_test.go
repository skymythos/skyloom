package automation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

const testSecretValue = "upstream-model-key-0123456789abcdef"

func TestRuntimeModelBindingsStaySeparateAndAcceptLegacy(t *testing.T) {
	def := Definition{Graph: Graph{WorkNodes: []Node{
		{Model: "apigo::sonnet", RuntimeID: "codex"},
		{Model: "apigo::sonnet", RuntimeID: "deepseek"},
	}}}
	codex, deepseek := testCredential("apigo", "sonnet"), testCredential("apigo", "sonnet")
	codex.RuntimeID, codex.Protocol = "codex", "openai-responses"
	deepseek.RuntimeID = "deepseek"
	request := ExecuteRequest{Models: []ModelCredential{deepseek, codex}}
	if err := CheckModelCredentials(def, request.Models); err != nil {
		t.Fatal(err)
	}
	for _, runtimeID := range []string{"codex", "deepseek"} {
		credential, ok := request.ModelCredential("apigo::sonnet", runtimeID)
		if !ok || credential.RuntimeID != runtimeID {
			t.Fatalf("wrong runtime credential: %v", credential)
		}
	}
	if _, ok := request.ModelCredential("apigo::sonnet", "pi"); ok {
		t.Fatal("another runtime's binding was used")
	}
	for _, invalid := range [][]ModelCredential{{codex}, {codex, codex}, {deepseek, codex, testCredential("apigo", "sonnet")}} {
		if CheckModelCredentials(def, invalid) == nil {
			t.Fatal("missing, duplicate or unused runtime binding accepted")
		}
	}
	legacy := testCredential("apigo", "sonnet")
	if err := CheckModelCredentials(def, []ModelCredential{legacy}); err != nil {
		t.Fatalf("legacy shared binding rejected: %v", err)
	}
	request.Models = append(request.Models, legacy)
	if got, _ := request.ModelCredential("apigo::sonnet", "codex"); got.Protocol != "openai-responses" {
		t.Fatal("legacy fallback overrode exact runtime binding")
	}
}

func testBinding(gateway, model string) ModelBinding {
	return ModelBinding{
		Ref: ModelKey(gateway, model), GatewayID: gateway, Model: model, ModelID: "upstream-" + model,
		Protocol: "anthropic-messages", Capabilities: modelv1.Capabilities{ContextWindowTokens: 200000, MaxOutputTokens: 8192},
		Pricing:         PricingSnapshot{ReleaseID: gateway + "@3/" + model, Currency: "USD", Unit: "usd_per_million_tokens", Prices: PricingRates{Input: 3, Output: 15}},
		GatewayRevision: 3, CredentialRevision: 7, CredentialSource: CredentialSourceWorkspace,
	}
}

func testCredential(gateway, model string) ModelCredential {
	return ModelCredential{ModelBinding: testBinding(gateway, model), BaseURL: "https://llm.example.test", Secret: testSecretValue}
}

func modelDefinition() Definition {
	return Definition{WorkspaceID: "engineering", Graph: Graph{WorkNodes: []Node{
		{ID: "a", Model: "apigo::sonnet", ModelMode: "fixed"},
		{ID: "b", Model: "apigo::opus", ModelMode: "pool", FallbackModel: "apigo::sonnet"},
	}}}
}

func TestModelKeyRoundTrip(t *testing.T) {
	gateway, model, err := ParseModelKey(ModelKey("apigo", "sonnet"))
	if err != nil || gateway != "apigo" || model != "sonnet" {
		t.Fatalf("got %q %q %v", gateway, model, err)
	}
	for _, bad := range []string{"", "apigo", "::sonnet", "apigo::", "a::b::c"} {
		if _, _, err := ParseModelKey(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

func TestDefinitionModelsCoversPoolFallbackOnce(t *testing.T) {
	got := DefinitionModels(modelDefinition())
	if !reflect.DeepEqual(got, []string{"apigo::opus", "apigo::sonnet"}) {
		t.Fatalf("got %v", got)
	}
	if got := NodeModels(Node{Model: "x::y", ModelMode: "pool"}); !reflect.DeepEqual(got, []string{"x::y"}) {
		t.Fatalf("pool without fallback must return the primary model: %v", got)
	}
}

func TestModelBindingValidate(t *testing.T) {
	if err := testBinding("apigo", "sonnet").Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*ModelBinding){
		"ref":        func(b *ModelBinding) { b.Ref = "apigo::other" },
		"bad ref":    func(b *ModelBinding) { b.Ref = "apigo" },
		"model id":   func(b *ModelBinding) { b.ModelID = "" },
		"protocol":   func(b *ModelBinding) { b.Protocol = "" },
		"source":     func(b *ModelBinding) { b.CredentialSource = "user" },
		"gateway":    func(b *ModelBinding) { b.GatewayRevision = 0 },
		"credential": func(b *ModelBinding) { b.CredentialRevision = 0 },
	}
	for name, mutate := range cases {
		binding := testBinding("apigo", "sonnet")
		mutate(&binding)
		if binding.Validate() == nil {
			t.Fatalf("%s: invalid binding accepted", name)
		}
	}
	platform := testBinding("apigo", "sonnet")
	platform.CredentialSource = CredentialSourcePlatform
	if err := platform.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckModelCredentialsRequiresExactCoverage(t *testing.T) {
	def := modelDefinition()
	full := []ModelCredential{testCredential("apigo", "sonnet"), testCredential("apigo", "opus")}
	if err := CheckModelCredentials(def, full); err != nil {
		t.Fatal(err)
	}
	if err := CheckModelCredentials(def, nil); err == nil {
		t.Fatal("a request without credentials was accepted, but the Worker has no model configuration")
	}
	if err := CheckModelCredentials(Definition{Graph: Graph{WorkNodes: []Node{{ID: "gate"}}}}, nil); err != nil {
		t.Fatalf("a definition without models needs no credentials: %v", err)
	}
	missing := full[:1]
	duplicate := append(append([]ModelCredential{}, full...), full[0])
	extra := append(append([]ModelCredential{}, full...), testCredential("apigo", "haiku"))
	noSecret := append([]ModelCredential{}, full...)
	noSecret[0].Secret = ""
	noURL := append([]ModelCredential{}, full...)
	noURL[1].BaseURL = ""
	badBinding := append([]ModelCredential{}, full...)
	badBinding[0].CredentialRevision = 0
	for name, value := range map[string][]ModelCredential{"missing": missing, "duplicate": duplicate, "extra": extra, "secret": noSecret, "url": noURL, "binding": badBinding} {
		if CheckModelCredentials(def, value) == nil {
			t.Fatalf("%s: invalid credentials accepted", name)
		}
	}
}

func TestCheckModelBindings(t *testing.T) {
	def := modelDefinition()
	bindings := []ModelBinding{testBinding("apigo", "opus"), testBinding("apigo", "sonnet")}
	if err := CheckModelBindings(def, bindings); err != nil {
		t.Fatal(err)
	}
	if err := CheckModelBindings(def, nil); err == nil {
		t.Fatal("missing frozen model bindings accepted")
	}
	if CheckModelBindings(def, bindings[:1]) == nil {
		t.Fatal("missing binding accepted")
	}
	bad := append([]ModelBinding{}, bindings...)
	bad[0].CredentialSource = ""
	if CheckModelBindings(def, bad) == nil {
		t.Fatal("invalid binding accepted")
	}
}

func TestLookupHelpers(t *testing.T) {
	request := ExecuteRequest{Models: []ModelCredential{testCredential("apigo", "sonnet")}}
	if got, ok := request.ModelCredential("apigo::sonnet", ""); !ok || got.Secret.Reveal() != testSecretValue {
		t.Fatal("credential lookup failed")
	}
	if _, ok := request.ModelCredential("apigo::opus", ""); ok {
		t.Fatal("unknown credential found")
	}
	run := Run{Models: []ModelBinding{testBinding("apigo", "sonnet")}}
	if got, ok := run.ModelBinding("apigo::sonnet", ""); !ok || got.CredentialRevision != 7 {
		t.Fatal("binding lookup failed")
	}
	if _, ok := run.ModelBinding("apigo::opus", ""); ok {
		t.Fatal("unknown binding found")
	}
	if !reflect.DeepEqual(testCredential("apigo", "sonnet").Binding(), testBinding("apigo", "sonnet")) {
		t.Fatal("binding must drop only the endpoint and secret")
	}
}

// 执行请求是唯一带模型密钥的线上结构。JSON 必须保留密钥，Worker 的 snapshotRequest 依赖这次往返。
func TestExecuteRequestCarriesSecretOnTheWire(t *testing.T) {
	request := ExecuteRequest{RunID: "automation-" + strings.Repeat("a", 32), Models: []ModelCredential{testCredential("apigo", "sonnet")}}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(testSecretValue)) || !containsKey(raw, "baseUrl") {
		t.Fatalf("wire request lost the credential: %s", raw)
	}
	var decoded ExecuteRequest
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded.Models, request.Models) {
		t.Fatalf("round trip mismatch: %v", decoded.Models)
	}
	if raw, _ := json.Marshal(ExecuteRequest{RunID: "r"}); containsKey(raw, "models") {
		t.Fatalf("empty models must be omitted: %s", raw)
	}
}

// 文本格式化和 slog 是日志路径，任何形式都不得输出密钥。
func TestFormattingNeverRevealsSecrets(t *testing.T) {
	credential := testCredential("apigo", "sonnet")
	request := ExecuteRequest{RunID: "r", Revision: Revision{Definition: Definition{WorkspaceID: "engineering"}}, Models: []ModelCredential{credential}, Downloads: &CapabilityDownloads{Token: "download-value"}}
	values := []any{Secret(testSecretValue), credential, &credential, request, &request, []ModelCredential{credential}}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		for _, value := range values {
			if text := fmt.Sprintf(verb, value); strings.Contains(text, testSecretValue) || strings.Contains(text, "download-value") {
				t.Fatalf("%s of %T revealed a secret: %s", verb, value, text)
			}
		}
	}
	var buffer bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buffer, nil))
	logger.Info("dispatch", "secret", Secret(testSecretValue), "credential", credential, "request", request)
	slog.New(slog.NewTextHandler(&buffer, nil)).Info("dispatch", "credential", credential, "request", request)
	if strings.Contains(buffer.String(), testSecretValue) {
		t.Fatalf("slog revealed a secret: %s", buffer.String())
	}
	if !strings.Contains(buffer.String(), "apigo::sonnet") {
		t.Fatalf("slog must keep the non-secret identity: %s", buffer.String())
	}
}

func TestWithoutTransientCredentials(t *testing.T) {
	request := ExecuteRequest{
		RunID:         "r",
		Authorization: &AttemptAuthorization{URL: "https://cp.example", Token: Secret("attempt-secret")},
		Models:        []ModelCredential{testCredential("apigo", "sonnet")},
		Downloads:     &CapabilityDownloads{BaseURL: "https://cp.example.test", Token: "download-value", ExpiresAt: time.Now()},
		Nodes: []NodeMaterialization{{
			NodeID: "a", Packages: []CapabilityPackage{{Name: "skill"}},
			MCPEndpoints:   []MCPEndpoint{{Ref: "mcp", Name: "m", URL: "https://mcp.example.test", Headers: []HTTPHeader{{Name: "Authorization", Value: "header-value"}}}},
			Values:         map[string]string{"API": "environment-value"},
			LarkCLI:        []agentbot.LarkCLIConnection{{ID: "connection", URL: "https://cli.example.test/lease", Token: "cli-lease-value"}},
			GitCredentials: []agentbot.GitCredential{{ScopeURL: "https://github.com", Username: "fixture", Token: "git-lease-value"}},
		}},
	}
	stripped := request.WithoutTransientCredentials()
	raw, err := json.Marshal(stripped)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{testSecretValue, "download-value", "header-value", "environment-value", "mcp.example.test", "attempt-secret", "cli.example.test", "cli-lease-value", "git-lease-value"} {
		if bytes.Contains(raw, []byte(leaked)) {
			t.Fatalf("stripped request still has %q: %s", leaked, raw)
		}
	}
	if len(stripped.Nodes) != 1 || stripped.Nodes[0].Packages[0].Name != "skill" {
		t.Fatalf("non-secret materialization must survive: %+v", stripped.Nodes)
	}
	if request.Models == nil || request.Downloads == nil || request.Nodes[0].MCPEndpoints == nil || request.Nodes[0].Values == nil || request.Nodes[0].LarkCLI == nil || request.Nodes[0].GitCredentials == nil {
		t.Fatal("stripping must not change the original request")
	}
	if (ExecuteRequest{}).WithoutTransientCredentials().Nodes != nil {
		t.Fatal("nil nodes must stay nil")
	}
}

// 持久化的结构不得包含 Secret 或 ModelCredential 类型，也不得有 secret 或 baseUrl 字段。
// Worker journal 保存 Run，控制面数据库保存 Run 和 Revision。
func TestPersistedTypesHoldNoCredential(t *testing.T) {
	for _, value := range []any{Run{}, NodeResult{}, Revision{}, ModelBinding{}, RunEnvironment{}} {
		assertNoCredentialType(t, reflect.TypeOf(value), map[reflect.Type]bool{}, reflect.TypeOf(value).Name())
	}
	run := Run{ID: "r", Models: []ModelBinding{testBinding("apigo", "sonnet")}}
	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if containsKey(raw, "secret") || containsKey(raw, "baseUrl") {
		t.Fatalf("run JSON must not carry an endpoint or a secret: %s", raw)
	}
	var decoded Run
	if err := json.Unmarshal(raw, &decoded); err != nil || !reflect.DeepEqual(decoded.Models, run.Models) {
		t.Fatalf("run models round trip: %+v %v", decoded.Models, err)
	}
	if raw, _ := json.Marshal(Run{ID: "r"}); containsKey(raw, "models") {
		t.Fatalf("legacy run must omit models: %s", raw)
	}
}

func assertNoCredentialType(t *testing.T, typ reflect.Type, seen map[reflect.Type]bool, path string) {
	t.Helper()
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array || typ.Kind() == reflect.Map {
		typ = typ.Elem()
	}
	if typ == reflect.TypeFor[Secret]() || typ == reflect.TypeFor[ModelCredential]() {
		t.Fatalf("%s holds credential type %s", path, typ)
	}
	if typ.Kind() != reflect.Struct || seen[typ] {
		return
	}
	seen[typ] = true
	for field := range typ.Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "secret" || name == "baseUrl" {
			t.Fatalf("%s.%s is a credential field", path, field.Name)
		}
		assertNoCredentialType(t, field.Type, seen, path+"."+field.Name)
	}
}

func TestPricingSnapshotAvailable(t *testing.T) {
	if (PricingSnapshot{}).Available() {
		t.Fatal("empty pricing must be unavailable")
	}
	if !(PricingSnapshot{Prices: PricingRates{CacheWrite: 1}}).Available() {
		t.Fatal("one positive price is enough")
	}
	raw, _ := json.Marshal(PricingSnapshot{ReleaseID: "x", Currency: "USD", Unit: "u", Prices: PricingRates{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}})
	want := `{"releaseId":"x","currency":"USD","unit":"u","prices":{"inputUsdPerMillion":1,"outputUsdPerMillion":2,"reasoningUsdPerMillion":3,"cacheReadUsdPerMillion":4,"cacheWriteUsdPerMillion":5}}`
	if string(raw) != want {
		t.Fatalf("pricing JSON must match llm-pricing Snapshot:\n got %s\nwant %s", raw, want)
	}
}
