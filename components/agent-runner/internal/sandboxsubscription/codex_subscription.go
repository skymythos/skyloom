package sandboxsubscription

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/skybotplan"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const openAICallbackURL = "http://127.0.0.1:1455/auth/callback"

func codexStatus(state string) agentbotv1.SubscriptionStatus {
	return agentbotv1.SubscriptionStatus{Provider: agentbotv1.OpenAISubscriptionProvider, State: state}
}

func (c *Codex) checkOwner(owner string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || strings.TrimSpace(owner) == "" || len(owner) > 1024 || (c.owner != "" && c.owner != owner) {
		return errCodexProfile
	}
	c.owner = owner
	return nil
}

func (c *Codex) snapshot() agentbotv1.SubscriptionStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending != nil {
		s := codexStatus("pending")
		s.AuthorizationURL = c.pending.authorizationURL
		return s
	}
	if c.auth != nil && c.revision != "" && len(c.models) > 0 {
		s := codexStatus("connected")
		s.Revision = c.revision
		s.Models = append([]agentbotv1.SubscriptionModel(nil), c.models...)
		return s
	}
	return codexStatus("signed_out")
}

// Start prepares a Sign in with ChatGPT authorization URL for the owner's
// external browser and keeps PKCE state inside the Sandbox.
func (c *Codex) Start(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	c.actions.Lock()
	defer c.actions.Unlock()
	if err := c.checkOwner(owner); err != nil {
		return codexStatus("failed"), err
	}
	if err := c.hydrate(ctx); err != nil {
		return codexStatus("failed"), err
	}
	if s := c.snapshot(); s.State != "signed_out" {
		return s, nil
	}
	return c.startPending(ctx)
}

func (c *Codex) startPending(ctx context.Context) (agentbotv1.SubscriptionStatus, error) {
	genID, dir, auth, err := c.newGeneration()
	if err != nil {
		return codexStatus("failed"), err
	}
	attempt, authorizeURL, err := auth.BeginExternal(ctx, openAICallbackURL)
	if err != nil {
		_ = os.RemoveAll(dir)
		return codexStatus("failed"), err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = os.RemoveAll(dir)
		return codexStatus("failed"), errCodexProfile
	}
	c.pending = &codexPendingLogin{
		genID: genID, dir: dir, auth: auth, attempt: attempt, authorizationURL: authorizeURL,
	}
	c.mu.Unlock()
	s := codexStatus("pending")
	s.AuthorizationURL = authorizeURL
	return s, nil
}

// Complete exchanges the loopback callback URL pasted by the user and persists
// the resulting ChatGPT subscription tokens in the owner's Sandbox profile.
func (c *Codex) Complete(ctx context.Context, owner, rawCallback string) (agentbotv1.SubscriptionStatus, error) {
	c.actions.Lock()
	defer c.actions.Unlock()
	if err := c.checkOwner(owner); err != nil {
		return codexStatus("failed"), err
	}
	parsed, err := agentbotv1.ParseSubscriptionCallbackURL(agentbotv1.OpenAISubscriptionProvider, rawCallback)
	if err != nil {
		return c.snapshot(), ErrInvalidCallback
	}
	c.mu.Lock()
	pending := c.pending
	c.mu.Unlock()
	if pending == nil {
		return c.snapshot(), ErrInvalidCallback
	}
	if err := pending.auth.CompleteExternal(ctx, pending.attempt, parsed); err != nil {
		if errors.Is(err, skybotplan.ErrExternalCallbackMismatch) {
			return c.snapshot(), ErrInvalidCallback
		}
		c.discardPending()
		return codexStatus("failed"), err
	}
	return c.activateGeneration(ctx, pending)
}

func (c *Codex) activateGeneration(ctx context.Context, pending *codexPendingLogin) (agentbotv1.SubscriptionStatus, error) {
	subject, ok, err := pending.auth.AccountSubject()
	if err != nil || !ok {
		c.discardPending()
		return codexStatus("failed"), errCodexProfile
	}
	models, err := c.fetchSubscriptionModels(ctx, pending.auth)
	if err != nil || len(models) == 0 {
		_ = pending.auth.Disconnect(context.WithoutCancel(ctx))
		c.discardPending()
		return codexStatus("failed"), errCodexProfile
	}
	if err := c.writeCurrentGeneration(pending.genID); err != nil {
		c.discardPending()
		return codexStatus("failed"), err
	}
	if err := c.bindConnected(ctx, pending.genID, pending.auth, subject, models); err != nil {
		c.discardPending()
		return codexStatus("failed"), err
	}
	return c.snapshot(), nil
}

// Status returns the current OpenAI subscription state, restoring persisted
// Sandbox tokens on demand across restarts.
func (c *Codex) Status(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	c.actions.Lock()
	defer c.actions.Unlock()
	if err := c.checkOwner(owner); err != nil {
		return codexStatus("failed"), err
	}
	if err := c.hydrate(ctx); err != nil {
		return codexStatus("failed"), err
	}
	return c.snapshot(), nil
}

// Cancel clears an incomplete authorization without disconnecting an active login.
func (c *Codex) Cancel(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	c.actions.Lock()
	defer c.actions.Unlock()
	if err := c.checkOwner(owner); err != nil {
		return codexStatus("failed"), err
	}
	c.discardPending()
	if err := c.hydrate(ctx); err != nil {
		return codexStatus("failed"), err
	}
	return c.snapshot(), nil
}

// Logout revokes the connected ChatGPT session and wipes Sandbox credentials.
func (c *Codex) Logout(ctx context.Context, owner string) (agentbotv1.SubscriptionStatus, error) {
	c.actions.Lock()
	defer c.actions.Unlock()
	if err := c.checkOwner(owner); err != nil {
		return codexStatus("failed"), err
	}
	c.discardPending()
	c.mu.Lock()
	auth := c.auth
	c.auth = nil
	c.currentGen = ""
	c.revision = ""
	c.models = nil
	c.terminalToken = ""
	proxy := c.proxy
	c.mu.Unlock()
	proxy.clearAccount()
	if auth != nil {
		_ = auth.Disconnect(ctx)
	}
	if err := os.RemoveAll(c.siwcRoot()); err != nil {
		return codexStatus("failed"), err
	}
	return codexStatus("signed_out"), nil
}

// IssueSessionRoute allocates a per-turn loopback URL and bearer token bound to
// the owner's active OpenAI subscription revision and selected model.
func (c *Codex) IssueSessionRoute(_ context.Context, owner, revision, modelID string) (string, string, func(), error) {
	if err := c.checkOwner(owner); err != nil {
		return "", "", nil, err
	}
	c.mu.Lock()
	ready := c.auth != nil && c.proxy != nil && c.revision == revision &&
		slices.ContainsFunc(c.models, func(m agentbotv1.SubscriptionModel) bool { return m.ID == modelID })
	proxy := c.proxy
	c.mu.Unlock()
	if !ready {
		return "", "", nil, errors.New("OpenAI subscription selection is unavailable")
	}
	return proxy.issueTurn(modelID)
}

func (c *Codex) Close() {
	c.mu.Lock()
	c.closed = true
	proxy := c.proxy
	c.proxy = nil
	c.auth = nil
	c.terminalToken = ""
	c.mu.Unlock()
	proxy.close()
}

func (c *Codex) siwcRoot() string { return filepath.Join(c.root, "siwc") }

func (c *Codex) newGeneration() (string, string, *skybotplan.Authorization, error) {
	if err := c.ensureSIWCRoot(); err != nil {
		return "", "", nil, err
	}
	genID, err := randomID()
	if err != nil {
		return "", "", nil, err
	}
	dir := filepath.Join(c.siwcRoot(), "generations", genID)
	auth, err := c.openAuth(dir)
	if err != nil {
		return "", "", nil, err
	}
	return genID, dir, auth, nil
}

func (c *Codex) ensureSIWCRoot() error {
	if _, _, err := prepareNativeProfile(c.root); err != nil {
		return errCodexProfile
	}
	if err := os.MkdirAll(c.siwcRoot(), 0700); err != nil {
		return errCodexProfile
	}
	return os.MkdirAll(filepath.Join(c.siwcRoot(), "generations"), 0700)
}

func (c *Codex) openAuth(dir string) (*skybotplan.Authorization, error) {
	auth, err := skybotplan.NewAuthorization(dir)
	if err != nil {
		return nil, err
	}
	if c.transport != nil {
		auth.SetTransport(c.transport)
	}
	return auth, nil
}

func (c *Codex) loadHydratableAccount(dir string) (*skybotplan.Authorization, string, bool) {
	auth, err := c.openAuth(dir)
	if err != nil {
		return nil, "", false
	}
	subject, ok, err := auth.AccountSubject()
	if err != nil || !ok {
		return nil, "", false
	}
	return auth, subject, true
}

func (c *Codex) hydrate(ctx context.Context) error {
	c.mu.Lock()
	already := c.auth != nil || c.pending != nil
	c.mu.Unlock()
	if already {
		return nil
	}
	genID, err := c.readCurrentGeneration()
	if err != nil || genID == "" {
		return err
	}
	dir := filepath.Join(c.siwcRoot(), "generations", genID)
	auth, subject, ok := c.loadHydratableAccount(dir)
	if !ok {
		return nil
	}
	models, err := c.fetchSubscriptionModels(ctx, auth)
	if err != nil || len(models) == 0 {
		return err
	}
	return c.bindConnected(ctx, genID, auth, subject, models)
}

func (c *Codex) readCurrentGeneration() (string, error) {
	raw, err := os.ReadFile(filepath.Join(c.siwcRoot(), "current"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	genID := strings.TrimSpace(string(raw))
	if !generationPattern.MatchString(genID) {
		return "", errCodexProfile
	}
	return genID, nil
}

func (c *Codex) writeCurrentGeneration(genID string) error {
	tmp := filepath.Join(c.siwcRoot(), ".current."+genID)
	if err := os.WriteFile(tmp, []byte(genID), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(c.siwcRoot(), "current"))
}

func (c *Codex) bindConnected(ctx context.Context, genID string, auth *skybotplan.Authorization, subject string, models []agentbotv1.SubscriptionModel) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errCodexProfile
	}
	proxy := c.proxy
	c.mu.Unlock()
	if proxy == nil {
		var err error
		proxy, err = newOpenAISubscriptionProxy(ctx)
		if err != nil {
			return err
		}
	}
	token, err := proxy.setAccount(auth, c.upstreamOrigin, models)
	if err != nil {
		if c.proxy == nil {
			proxy.close()
		}
		return err
	}
	stamp := sha256.Sum256([]byte(genID + "\x00" + subject))
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		proxy.close()
		return errCodexProfile
	}
	c.proxy = proxy
	c.currentGen = genID
	c.auth = auth
	c.revision = hex.EncodeToString(stamp[:])
	c.models = models
	c.terminalToken = token
	c.pending = nil
	return nil
}

func (c *Codex) discardPending() {
	c.mu.Lock()
	pending := c.pending
	c.pending = nil
	c.mu.Unlock()
	if pending != nil {
		_ = os.RemoveAll(pending.dir)
	}
}

func (c *Codex) fetchSubscriptionModels(ctx context.Context, auth *skybotplan.Authorization) ([]agentbotv1.SubscriptionModel, error) {
	raw, err := skybotplan.Models(ctx, auth)
	if err != nil {
		return nil, err
	}
	models := make([]agentbotv1.SubscriptionModel, 0, len(raw))
	for _, m := range raw {
		display := m.DisplayName
		if strings.TrimSpace(display) == "" {
			display = m.ID
		}
		models = append(models, agentbotv1.SubscriptionModel{ID: m.ID, DisplayName: display})
	}
	return models, nil
}
