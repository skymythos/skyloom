package assetlibrary_test

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func namespaceContent(name, key string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{name: map[string]any{"url": "https://mcp.example.test", "auth": map[string]any{"type": "query"}, "parameterBindings": map[string]any{"query": map[string]any{"key": map[string]string{"kind": "envRef", "key": key}}}}}})
	return raw
}
func TestMCPCompleteNamespaceCollisionAcrossDifferentPrefixes(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("owner", "ws", iam.WorkspaceAdmin)
	first, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "weather", DisplayName: "Weather", Content: namespaceContent("weather", "WEATHER_API_KEY")})
	if err != nil {
		t.Fatal(err)
	}
	request := assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "weather-api", DisplayName: "API", Content: namespaceContent("weather-api", "WEATHER_API_KEY")}
	_, err = service.Create(t.Context(), owner, request)
	var conflict *api.EnvironmentKeyConflict
	if !errors.As(err, &conflict) || conflict.Key != "WEATHER_API_KEY" {
		t.Fatalf("different-prefix complete-key collision accepted: %v", err)
	}
	request.Content = namespaceContent("weather-api", "WEATHER_API_REGION")
	second, err := service.Create(t.Context(), owner, request)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: second.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: second.Revision, Content: namespaceContent("weather-api", "WEATHER_API_KEY")})
	if !errors.As(err, &conflict) {
		t.Fatalf("save collision accepted %v", err)
	}
	if _, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: first.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: first.Revision, Content: namespaceContent("weather", "WEATHER_API_KEY")}); err != nil {
		t.Fatalf("same asset update collided with itself: %v", err)
	}
}
func TestMCPNamespaceCollisionRespectsWorkspaceVisibility(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	alice := principal("alice", "a", iam.WorkspaceAdmin)
	bob := principal("bob", "b", iam.WorkspaceAdmin)
	for _, item := range []struct {
		p                    iam.Principal
		workspace, name, key string
	}{{alice, "a", "weather", "WEATHER_API_KEY"}, {bob, "b", "weather-api", "WEATHER_API_KEY"}} {
		if _, err := service.Create(t.Context(), item.p, assetlibrary.CreateRequest{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: item.workspace, Kind: assetlibrary.KindMCP, Name: item.name, DisplayName: item.name, Content: namespaceContent(item.name, item.key)}); err != nil {
			t.Fatalf("invisible workspace caused conflict: %v", err)
		}
	}
}

func TestConcurrentMCPNamespaceCreatesShareRepositoryGuard(t *testing.T) {
	repo := assetlibrarytest.NewMemoryRepository()
	first, _ := assetlibrary.New(repo)
	second, _ := assetlibrary.New(repo)
	owner := principal("owner", "ws", iam.WorkspaceAdmin)
	assertConcurrentNamespaceCreate(t, first, second, owner)
}
func assertConcurrentNamespaceCreate(t *testing.T, first, second *assetlibrary.Service, owner iam.Principal) {
	t.Helper()
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i, service := range []*assetlibrary.Service{first, second} {
		wg.Go(func() {
			<-start
			name := []string{"weather", "weather-api"}[i]
			_, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: owner.WorkspaceIDs[0], Kind: assetlibrary.KindMCP, Name: name, DisplayName: name, Content: namespaceContent(name, "WEATHER_API_KEY")})
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	accepted, rejected := 0, 0
	for err := range results {
		if err == nil {
			accepted++
			continue
		}
		if _, ok := errors.AsType[*api.EnvironmentKeyConflict](err); ok {
			rejected++
		} else {
			t.Fatal(err)
		}
	}
	if accepted != 1 || rejected != 1 {
		t.Fatalf("concurrent namespace race accepted=%d rejected=%d", accepted, rejected)
	}
}
