package llmgateway

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type apiGoIntegrationKey struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MemberID string `json:"member_id"`
	Status   string `json:"status"`
}

type apiGoIntegrationFixture struct {
	mu           sync.Mutex
	keys         map[string]apiGoIntegrationKey
	requests     map[string]string
	createCalls  int
	creates      int
	peakActive   int
	lost         bool
	loseDisable  bool
	disableCalls int
}

func (f *apiGoIntegrationFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer test-management-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var result any
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/workspace":
		result = map[string]string{"id": "ws_1"}
	case r.Method == http.MethodGet && r.URL.Path == "/v1/members":
		members := []map[string]string{{"id": "m_admin", "user_id": "u_admin", "email": "admin@example.test", "status": "active"}}
		result = map[string]any{"items": members, "page": 1, "page_size": 100, "total": len(members)}
	case r.Method == http.MethodGet && r.URL.Path == "/v1/api-keys":
		keys := make([]apiGoIntegrationKey, 0, len(f.keys))
		for _, key := range f.keys {
			keys = append(keys, key)
		}
		result = map[string]any{"items": keys, "page": 1, "page_size": 100, "total": len(keys)}
	case r.Method == http.MethodPost && r.URL.Path == "/v1/api-keys":
		result = f.create(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/disable"):
		result = f.disable(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if result != nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "ok", "data": result})
	}
}

func (f *apiGoIntegrationFixture) create(w http.ResponseWriter, r *http.Request) any {
	var body struct {
		Name        string `json:"name"`
		MemberID    string `json:"member_id"`
		BillingType string `json:"billing_type"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.Name == "" || body.MemberID != "m_admin" ||
		body.BillingType != "credit_balance" || r.Header.Get("Idempotency-Key") != body.Name {
		w.WriteHeader(http.StatusBadRequest)
		return nil
	}
	f.createCalls++
	keyID := f.requests[body.Name]
	if keyID == "" {
		f.creates++
		keyID = fmt.Sprintf("key_%d", f.creates)
		f.requests[body.Name] = keyID
		f.keys[keyID] = apiGoIntegrationKey{ID: keyID, Name: body.Name, MemberID: body.MemberID, Status: "active"}
		f.observeActive()
		if !f.lost {
			f.lost = true
			w.WriteHeader(http.StatusBadGateway)
			return nil
		}
	}
	key := f.keys[keyID]
	if key.Status != "active" {
		w.WriteHeader(http.StatusConflict)
		return nil
	}
	return map[string]any{"key": key, "full_secret": "secret-" + keyID}
}

func (f *apiGoIntegrationFixture) disable(w http.ResponseWriter, r *http.Request) any {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/api-keys/"), "/disable")
	key, ok := f.keys[id]
	if !ok || r.Header.Get("Idempotency-Key") == "" {
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	key.Status = "disabled"
	f.keys[id] = key
	f.disableCalls++
	if f.loseDisable {
		f.loseDisable = false
		w.WriteHeader(http.StatusBadGateway)
		return nil
	}
	return key
}

func (f *apiGoIntegrationFixture) observeActive() {
	active := 0
	for _, key := range f.keys {
		if key.Status == "active" {
			active++
		}
	}
	if active > f.peakActive {
		f.peakActive = active
	}
}

func TestPostgresApiGoReplaysAndReissuesForRestoredAccount(t *testing.T) {
	f := newKeyPostgresFixture(t)
	missing := f.createMember(t, "missing")
	manual := f.createMember(t, "manual")
	remote := &apiGoIntegrationFixture{keys: map[string]apiGoIntegrationKey{}, requests: map[string]string{}}
	server := httptest.NewServer(remote)
	t.Cleanup(server.Close)
	if _, err := f.registry.SaveActivatedModels(f.ctx, SaveRequest{Gateway: Gateway{
		ID: "custom-gateway", Name: "ApiGo", BaseURL: "https://api.apigo.ai", CatalogType: "apigo",
	}}); err != nil {
		t.Fatal(err)
	}
	manualCtx := identity.WithPrincipal(f.ctx, identity.Principal{SubjectID: manual})
	if _, err := f.registry.SetCurrent(manualCtx, SetCredentialRequest{GatewayID: "custom-gateway", APIKey: "manual-key"}); err != nil {
		t.Fatal(err)
	}
	config := KeyManagementRequest{GatewayID: "custom-gateway", Provider: "apigo", Enabled: true,
		BaseURL: server.URL, Scope: "ws_1", Token: "test-management-token"}
	if _, err := f.registry.SaveKeyManagement(f.ctx, config); err != nil {
		t.Fatal(err)
	}

	f.round(t)
	if remote.creates != 1 || remote.createCalls != 1 {
		t.Fatalf("lost response should commit one remote key, creates=%d calls=%d", remote.creates, remote.createCalls)
	}
	f.round(t)
	f.round(t)
	status := f.status(t)
	if status.Ready != 1 || status.Failed != 2 {
		t.Fatalf("expected matched account delivered and two failures: %+v", status)
	}
	if remote.creates != 1 || remote.createCalls != 2 || remote.keys["key_1"].Status != "active" {
		t.Fatalf("create replay did not recover the original key: %+v", remote)
	}
	assertApiGoCredential(t, f, f.admin.SubjectID, 1, "secret-key_1")
	assertApiGoCredential(t, f, manual, 1, "manual-key")
	missingCtx := identity.WithPrincipal(f.ctx, identity.Principal{SubjectID: missing})
	if _, err := f.registry.ResolveUserCredential(missingCtx, missing, "custom-gateway", 1); err == nil {
		t.Fatal("unmatched account received a credential")
	}

	admin, err := f.users.FindUserByID(f.ctx, f.admin.SubjectID)
	if err != nil {
		t.Fatal(err)
	}
	admin.Status = identity.UserSuspended
	admin, err = f.users.SaveUser(f.ctx, admin, admin.Revision)
	if err != nil {
		t.Fatal(err)
	}
	remote.loseDisable = true
	f.round(t)
	if remote.keys["key_1"].Status != "disabled" {
		t.Fatal("suspended account retained its remote key")
	}
	receipts, err := f.store.keyDeliveries(f.ctx, "custom-gateway")
	if err != nil {
		t.Fatal(err)
	}
	for _, receipt := range receipts {
		if receipt.subjectID == admin.ID && (!receipt.suspending || receipt.suspended) {
			t.Fatalf("failed disable lost its pending state: %+v", receipt)
		}
	}
	admin.Status = identity.UserActive
	if _, err = f.users.SaveUser(f.ctx, admin, admin.Revision); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if remote.disableCalls != 2 || remote.creates != 1 {
		t.Fatal("restoration must first replay the in-flight disable")
	}
	f.round(t)
	if remote.creates != 2 || remote.peakActive != 1 ||
		remote.keys["key_1"].Status != "disabled" || remote.keys["key_2"].Status != "active" {
		t.Fatalf("expected one replacement with no overlapping active keys: %+v", remote)
	}
	assertApiGoCredential(t, f, f.admin.SubjectID, 2, "secret-key_2")
	assertApiGoCredential(t, f, manual, 1, "manual-key")
}

func assertApiGoCredential(t *testing.T, f keyPostgresFixture, subject string, revision uint64, expected string) {
	t.Helper()
	ctx := identity.WithPrincipal(f.ctx, identity.Principal{SubjectID: subject})
	secret, err := f.registry.ResolveUserCredential(ctx, subject, "custom-gateway", revision)
	if err != nil || secret != expected {
		t.Fatalf("unexpected credential for %s at revision %d: %v", subject, revision, err)
	}
}

func TestPostgresApiGoRecoversLostDeliveryReceiptAfterSuspension(t *testing.T) {
	f := newKeyPostgresFixture(t)
	manual := f.createMember(t, "manual")
	remote := &apiGoIntegrationFixture{keys: map[string]apiGoIntegrationKey{}, requests: map[string]string{}}
	server := httptest.NewServer(remote)
	t.Cleanup(server.Close)
	if _, err := f.registry.SaveActivatedModels(f.ctx, SaveRequest{Gateway: Gateway{
		ID: "custom-gateway", Name: "ApiGo", BaseURL: "https://api.apigo.ai", CatalogType: "apigo",
	}}); err != nil {
		t.Fatal(err)
	}
	manualCtx := identity.WithPrincipal(f.ctx, identity.Principal{SubjectID: manual})
	if _, err := f.registry.SetCurrent(manualCtx, SetCredentialRequest{GatewayID: "custom-gateway", APIKey: "manual-key"}); err != nil {
		t.Fatal(err)
	}
	config := KeyManagementRequest{GatewayID: "custom-gateway", Provider: "apigo", Enabled: true,
		BaseURL: server.URL, Scope: "ws_1", Token: "test-management-token"}
	if _, err := f.registry.SaveKeyManagement(f.ctx, config); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	f.round(t)
	assertApiGoCredential(t, f, f.admin.SubjectID, 1, "secret-key_1")

	receipts, err := f.store.keyDeliveries(f.ctx, "custom-gateway")
	if err != nil {
		t.Fatal(err)
	}
	var receipt keyDelivery
	for _, candidate := range receipts {
		if candidate.subjectID == f.admin.SubjectID {
			receipt = candidate
		}
	}
	if receipt.keyID != "key_1" || receipt.credentialRevision != 1 {
		t.Fatalf("initial delivery receipt is not ready: key=%q revision=%d", receipt.keyID, receipt.credentialRevision)
	}
	job := keyReconciliation{registry: f.registry, store: f.store}
	ciphertext, err := f.registry.keys.Wrap(f.ctx, []byte("secret-key_1"), job.secretAAD(receipt))
	if err != nil {
		t.Fatal(err)
	}
	receipt.credentialRevision = 0
	receipt.ciphertext = ciphertext
	receipt.keyVersion = f.registry.keys.Version()
	if err = f.store.saveKeyDelivery(f.ctx, receipt); err != nil {
		t.Fatal(err)
	}

	admin, err := f.users.FindUserByID(f.ctx, f.admin.SubjectID)
	if err != nil {
		t.Fatal(err)
	}
	admin.Status = identity.UserSuspended
	admin, err = f.users.SaveUser(f.ctx, admin, admin.Revision)
	if err != nil {
		t.Fatal(err)
	}
	f.round(t)
	receipts, err = f.store.keyDeliveries(f.ctx, "custom-gateway")
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range receipts {
		if candidate.subjectID == admin.ID && (!candidate.suspended || candidate.ciphertext != ciphertext || candidate.keyID != "key_1") {
			t.Fatal("suspension lost the staged delivery")
		}
	}
	if remote.keys["key_1"].Status != "disabled" {
		t.Fatal("suspension did not disable the original key")
	}
	admin.Status = identity.UserActive
	if _, err = f.users.SaveUser(f.ctx, admin, admin.Revision); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	f.round(t)
	if remote.creates != 2 || remote.peakActive != 1 || remote.keys["key_1"].Status != "disabled" || remote.keys["key_2"].Status != "active" {
		t.Fatalf("recovery must issue one replacement: creates=%d peak=%d", remote.creates, remote.peakActive)
	}
	assertApiGoCredential(t, f, f.admin.SubjectID, 2, "secret-key_2")
	assertApiGoCredential(t, f, manual, 1, "manual-key")
}

func TestPostgresApiGoFixedMemberMultipleUsersAndReplacement(t *testing.T) {
	f := newKeyPostgresFixture(t)
	other := f.createMember(t, "other")
	manual := f.createMember(t, "manual")
	remote := &apiGoIntegrationFixture{keys: map[string]apiGoIntegrationKey{}, requests: map[string]string{}}
	server := httptest.NewServer(remote)
	t.Cleanup(server.Close)
	if _, err := f.registry.SaveActivatedModels(f.ctx, SaveRequest{Gateway: Gateway{ID: "custom-gateway", Name: "ApiGo", BaseURL: "https://api.apigo.ai", CatalogType: "apigo"}}); err != nil {
		t.Fatal(err)
	}
	manualCtx := identity.WithPrincipal(f.ctx, identity.Principal{SubjectID: manual})
	if _, err := f.registry.SetCurrent(manualCtx, SetCredentialRequest{GatewayID: "custom-gateway", APIKey: "manual-key"}); err != nil {
		t.Fatal(err)
	}
	config := KeyManagementRequest{GatewayID: "custom-gateway", Provider: "apigo", Enabled: true, BaseURL: server.URL, Scope: "ws_1", MemberID: "m_admin", Token: "test-management-token"}
	status, err := f.registry.SaveKeyManagement(f.ctx, config)
	if err != nil || status.MemberID != "m_admin" {
		t.Fatalf("save fixed member: %+v %v", status, err)
	}
	// Explicitly authorize CAS replacement of the existing manual credential.
	if err := f.store.saveKeyDelivery(f.ctx, keyDelivery{gatewayID: "custom-gateway", subjectID: manual, generation: 1, credentialRevision: 1, replacing: true}); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		f.round(t)
	}
	status = f.status(t)
	if status.Ready != 3 || remote.creates != 3 || remote.createCalls != 4 {
		t.Fatalf("fixed deliveries: %+v creates=%d calls=%d", status, remote.creates, remote.createCalls)
	}
	for _, subject := range []string{f.admin.SubjectID, other, manual} {
		var found bool
		for _, key := range remote.keys {
			if strings.HasPrefix(key.Name, "fu-"+subject+"-") && len(key.Name) <= 64 && key.MemberID == "m_admin" {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing uniquely named key for %s", subject)
		}
	}
	manualState, err := f.registry.StatusCurrent(manualCtx, "custom-gateway")
	if err != nil || len(manualState) != 1 || manualState[0].Revision != 2 {
		t.Fatalf("replacement revision: %+v %v", manualState, err)
	}
	assertFixedMemberSuspensionIsolation(t, f, remote, other)
}

func assertFixedMemberSuspensionIsolation(t *testing.T, f keyPostgresFixture, remote *apiGoIntegrationFixture, subject string) {
	t.Helper()
	user, err := f.users.FindUserByID(f.ctx, subject)
	if err != nil {
		t.Fatal(err)
	}
	original := maps.Clone(remote.keys)
	user.Status = identity.UserSuspended
	user, err = f.users.SaveUser(f.ctx, user, user.Revision)
	if err != nil {
		t.Fatal(err)
	}
	f.round(t)
	if got := f.status(t); got.Ready != 2 || remote.disableCalls != 1 || remote.creates != 3 {
		t.Fatalf("suspension affected another subject: %+v, disables=%d creates=%d", got, remote.disableCalls, remote.creates)
	}
	user.Status = identity.UserActive
	if _, err = f.users.SaveUser(f.ctx, user, user.Revision); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	f.round(t)
	for id, expected := range original {
		if strings.HasPrefix(expected.Name, "fu-"+subject+"-") {
			expected.Status = "disabled"
		}
		if got := remote.keys[id]; got != expected {
			t.Fatalf("unexpected change to original remote Key %s: %+v", id, got)
		}
	}
	if got := f.status(t); got.Ready != 3 || remote.creates != 4 || remote.disableCalls != 1 {
		t.Fatalf("recovery did not issue exactly one replacement: %+v, disables=%d creates=%d", got, remote.disableCalls, remote.creates)
	}
}
