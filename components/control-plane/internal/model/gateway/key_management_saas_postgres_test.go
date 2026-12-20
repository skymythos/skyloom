package llmgateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type openRouterKey struct {
	Hash     string `json:"hash"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled"`
}

type openRouterFixture struct {
	mu                  sync.Mutex
	keys                map[string]openRouterKey
	count, noVisibility int
}

func (f *openRouterFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/keys":
		f.list(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/keys":
		f.create(w, r)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/keys/"):
		f.setStatus(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *openRouterFixture) list(w http.ResponseWriter, r *http.Request) {
	visible := []openRouterKey{}
	if r.URL.Query().Get("offset") == "0" {
		if f.noVisibility > 0 {
			f.noVisibility--
		} else {
			for _, key := range f.keys {
				visible = append(visible, key)
			}
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": visible})
}

func (f *openRouterFixture) create(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name string }
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.Name == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.count++
	key := openRouterKey{Hash: strconv.Itoa(f.count), Name: body.Name}
	f.keys[key.Hash] = key
	if f.count == 1 {
		f.noVisibility = 1
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": key, "key": "test-secret-" + key.Hash})
}

func (f *openRouterFixture) setStatus(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/keys/")
	key, ok := f.keys[id]
	var body struct{ Disabled bool }
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	key.Disabled = body.Disabled
	f.keys[id] = key
	_ = json.NewEncoder(w).Encode(map[string]any{"data": key})
}

// 没有稳定结果时不能重试原生的非幂等创建。结果出现后，先停用丢失明文的 Key。
func TestPostgresOpenRouterReconcilesLostCreateWithoutTwoLiveKeys(t *testing.T) {
	f := newKeyPostgresFixture(t)
	remote := &openRouterFixture{keys: map[string]openRouterKey{}}
	server := httptest.NewServer(remote)
	t.Cleanup(server.Close)
	if _, err := f.registry.SaveActivatedModels(f.ctx, SaveRequest{Gateway: Gateway{
		ID: "custom-gateway", Name: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", CatalogType: "openrouter",
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.registry.SaveKeyManagement(f.ctx, KeyManagementRequest{GatewayID: "custom-gateway", Provider: "openrouter", Enabled: true, BaseURL: server.URL, Token: "case-management-token"}); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	f.round(t)
	if status := f.status(t); status.Ready != 0 || status.Failed != 1 {
		t.Fatalf("lost create outcome not held: %+v", status)
	}
	f.round(t)
	f.round(t)
	if status := f.status(t); status.Ready != 1 || status.Failed != 0 {
		t.Fatalf("lost key was not replaced: %+v", status)
	}
	remote.mu.Lock()
	defer remote.mu.Unlock()
	if remote.count != 2 || !remote.keys["1"].Disabled || remote.keys["2"].Disabled {
		t.Fatal("expected exactly one active replacement and original disabled")
	}
}
