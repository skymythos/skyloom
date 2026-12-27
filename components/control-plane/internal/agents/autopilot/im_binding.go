package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type imCredentialRule struct {
	required []string
	prefixes map[string]string
	idKey    string
}

var supportedIMRules = map[string]imCredentialRule{
	"feishu":   {required: []string{"appId", "appSecret"}, idKey: "appId"},
	"lark":     {required: []string{"appId", "appSecret"}, idKey: "appId"},
	"slack":    {required: []string{"appId", "botToken", "signingSecret"}, prefixes: map[string]string{"botToken": "xoxb-"}, idKey: "appId"},
	"wecom":    {required: []string{"botId", "secret"}, idKey: "botId"},
	"dingtalk": {required: []string{"appKey", "appSecret", "robotCode"}, idKey: "appKey"},
}

type imClaimPrechecker interface {
	checkIMAppClaim(ctx context.Context, workspaceID, agentID, provider, providerFamily, appID string) error
}

// BindIMChannel 校验企业 IM 平台机器人凭据、以平台 AEAD 加密落库并同步脱敏摘要到 ManagedAgent。
func (s *Service) BindIMChannel(ctx context.Context, p iam.Principal, workspaceID, agentID string, input BindIMChannelInput) (ManagedAgent, error) {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return ManagedAgent{}, err
	}
	if s.IMCipher == nil {
		return ManagedAgent{}, ErrUnavailable
	}
	provider, rule, creds, err := normalizeIMBindInput(input)
	if err != nil {
		return ManagedAgent{}, err
	}
	agent, err := s.Store.GetAgent(ctx, workspaceID, agentID)
	if err != nil {
		return ManagedAgent{}, err
	}
	if checker, ok := s.Store.(imClaimPrechecker); ok {
		if err := checker.checkIMAppClaim(ctx, workspaceID, agentID, provider, imProviderFamily(provider), creds[rule.idKey]); err != nil {
			return ManagedAgent{}, err
		}
	}
	verified, err := s.verifyIMCredentials(ctx, provider, rule, creds)
	if err != nil {
		return ManagedAgent{}, err
	}
	conn, err := s.prepareIMConnection(ctx, p.SubjectID, agent, provider, creds, verified, input.BotName)
	if err != nil {
		return ManagedAgent{}, err
	}
	binding := s.buildIMBinding(conn, agent.PublishedVersion != nil)
	_, saved, err := s.Store.upsertIMBindingTx(ctx, workspaceID, agentID, conn, binding, p.SubjectID, conn.UpdatedAt)
	if err == nil {
		s.notifyIMChange()
	}
	return saved, err
}

// SetIMChannelState 启用或停用指定托管 Agent 的某渠道 IM 机器人连接。
func (s *Service) SetIMChannelState(ctx context.Context, p iam.Principal, workspaceID, agentID, provider string, enabled bool) (ManagedAgent, error) {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return ManagedAgent{}, err
	}
	norm := strings.ToLower(strings.TrimSpace(provider))
	if _, ok := supportedIMRules[norm]; !ok {
		return ManagedAgent{}, fmt.Errorf("%w: unsupported IM provider %q", ErrInvalid, provider)
	}
	now := s.now()
	_, saved, err := s.Store.setIMBindingStateTx(ctx, workspaceID, agentID, norm, enabled, false, p.SubjectID, now, s.buildIMBinding)
	if err == nil {
		s.notifyIMChange()
	}
	return saved, err
}

// UnbindIMChannel 解绑指定托管 Agent 的某渠道 IM 机器人，撤销连接并释放外部应用占用。
func (s *Service) UnbindIMChannel(ctx context.Context, p iam.Principal, workspaceID, agentID, provider string) (ManagedAgent, error) {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return ManagedAgent{}, err
	}
	norm := strings.ToLower(strings.TrimSpace(provider))
	if _, ok := supportedIMRules[norm]; !ok {
		return ManagedAgent{}, fmt.Errorf("%w: unsupported IM provider %q", ErrInvalid, provider)
	}
	now := s.now()
	saved, err := s.Store.unbindIMBindingTx(ctx, workspaceID, agentID, norm, p.SubjectID, now)
	if err == nil {
		s.notifyIMChange()
	}
	return saved, err
}

// ReportIMConnectionHealth 由运行时 Supervisor 回写连接健康状态，仅更新连接表以避免干扰草稿修订号。
func (s *Service) ReportIMConnectionHealth(ctx context.Context, connectionID, health, reason string) error {
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	_, err := s.Store.UpdateIMConnectionHealth(ctx, connectionID, health, reason, s.now())
	return err
}

// DecryptIMCredentials 解密托管 Agent IM 连接的运行凭据，仅在服务端内存供 imgateway 适配器使用。
func (s *Service) DecryptIMCredentials(ctx context.Context, conn IMConnection) (map[string]string, error) {
	if s == nil || s.IMCipher == nil {
		return nil, ErrUnavailable
	}
	raw, err := s.IMCipher.Unwrap(ctx, conn.KeyVersion, conn.CredentialCiphertext, imCredentialAAD(conn.ID, conn.Provider))
	if err != nil {
		return nil, err
	}
	var creds map[string]string
	if err := json.Unmarshal(raw, &creds); err != nil {
		return nil, err
	}
	return creds, nil
}

// IMWebhookURL 返回指定连接（如 Slack）的官方事件回调地址；未配置公网基址或非 Webhook 渠道时返回空。
func (s *Service) IMWebhookURL(provider, connectionID string) string {
	if strings.ToLower(strings.TrimSpace(provider)) != "slack" || strings.TrimSpace(connectionID) == "" {
		return ""
	}
	if s == nil || s.ResolvePublicBaseURL == nil {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(s.ResolvePublicBaseURL()), "/")
	if base == "" {
		return ""
	}
	return base + "/api/v1/autopilot/im/connections/" + url.PathEscape(connectionID) + "/events"
}

func (s *Service) prepareIMConnection(ctx context.Context, actorID string, agent ManagedAgent, provider string, creds map[string]string, verified IMVerifiedBot, requestedName string) (IMConnection, error) {
	now := s.now()
	connID := newID("aim")
	if existing, err := s.Store.GetIMConnectionByAgentProvider(ctx, agent.WorkspaceID, agent.ID, provider); err == nil {
		connID = existing.ID
	} else if !errors.Is(err, ErrNotFound) {
		return IMConnection{}, err
	}
	payload, err := json.Marshal(creds)
	if err != nil {
		return IMConnection{}, err
	}
	ciphertext, err := s.IMCipher.Wrap(ctx, payload, imCredentialAAD(connID, provider))
	if err != nil {
		return IMConnection{}, err
	}
	botName := resolveIMBotName(requestedName, verified.DisplayName, agent.Name)
	return IMConnection{
		ID:                   connID,
		WorkspaceID:          agent.WorkspaceID,
		AgentID:              agent.ID,
		Provider:             provider,
		ProviderFamily:       imProviderFamily(provider),
		AppID:                verified.AppID,
		ExternalScope:        verified.ExternalScope,
		ExternalBotID:        verified.ExternalBotID,
		BotName:              botName,
		Enabled:              true,
		KeyVersion:           s.IMCipher.Version(),
		CredentialCiphertext: ciphertext,
		Health:               IMHealthPending,
		UpdatedBy:            actorID,
		CreatedAt:            now,
		UpdatedAt:            now,
	}, nil
}

func (s *Service) verifyIMCredentials(ctx context.Context, provider string, rule imCredentialRule, creds map[string]string) (IMVerifiedBot, error) {
	if s.IMVerifier != nil {
		return s.IMVerifier.Verify(ctx, IMVerifyRequest{Provider: provider, Credentials: creds})
	}
	appID := creds[rule.idKey]
	botID := appID
	if provider == "dingtalk" {
		botID = creds["robotCode"]
	}
	return IMVerifiedBot{AppID: appID, ExternalScope: appID, ExternalBotID: botID}, nil
}

func (s *Service) buildIMBinding(conn IMConnection, published bool) IMChannelBinding {
	return IMChannelBinding{
		ConnectionID:  conn.ID,
		Provider:      conn.Provider,
		Enabled:       conn.Enabled,
		BotName:       conn.BotName,
		AppID:         conn.AppID,
		MaskedAppID:   maskAppID(conn.AppID),
		ExternalBotID: conn.ExternalBotID,
		Health:        conn.Health,
		HealthReason:  conn.HealthReason,
		StatusText:    imStatusText(published, conn.Enabled, conn.Health),
		WebhookURL:    s.IMWebhookURL(conn.Provider, conn.ID),
		UpdatedAt:     conn.UpdatedAt,
	}
}

func (s *Service) hydrateIMBindings(ctx context.Context, agent *ManagedAgent) {
	if s == nil || s.Store == nil || agent == nil || len(agent.Channels.IMBindings) == 0 {
		return
	}
	published := agent.PublishedVersion != nil
	for i := range agent.Channels.IMBindings {
		b := &agent.Channels.IMBindings[i]
		conn, err := s.lookupIMConnectionForBinding(ctx, agent.WorkspaceID, agent.ID, *b)
		if err != nil {
			continue
		}
		live := s.buildIMBinding(conn, published)
		if strings.TrimSpace(live.AppID) == "" && strings.TrimSpace(b.AppID) != "" {
			live.AppID = b.AppID
			live.MaskedAppID = b.MaskedAppID
		}
		*b = live
	}
	syncChannelSummary(&agent.Channels)
}

func (s *Service) lookupIMConnectionForBinding(ctx context.Context, workspaceID, agentID string, b IMChannelBinding) (IMConnection, error) {
	conn, err := s.Store.GetIMConnectionByAgentProvider(ctx, workspaceID, agentID, b.Provider)
	if errors.Is(err, ErrNotFound) && strings.TrimSpace(b.ConnectionID) != "" {
		return s.Store.GetIMConnection(ctx, b.ConnectionID)
	}
	return conn, err
}

func normalizeIMBindInput(input BindIMChannelInput) (string, imCredentialRule, map[string]string, error) {
	provider := strings.ToLower(strings.TrimSpace(input.Provider))
	rule, ok := supportedIMRules[provider]
	if !ok {
		return "", imCredentialRule{}, nil, fmt.Errorf("%w: unsupported IM provider %q", ErrInvalid, input.Provider)
	}
	if provider == "slack" {
		return normalizeSlackIMBindInput(input.Credentials, rule)
	}
	cleaned := make(map[string]string, len(rule.required))
	for _, field := range rule.required {
		val := strings.TrimSpace(input.Credentials[field])
		if val == "" {
			return "", imCredentialRule{}, nil, fmt.Errorf("%w: missing IM credential %s", ErrInvalid, field)
		}
		if prefix, hasPrefix := rule.prefixes[field]; hasPrefix && !strings.HasPrefix(val, prefix) {
			return "", imCredentialRule{}, nil, fmt.Errorf("%w: IM credential %s must start with %s", ErrInvalid, field, prefix)
		}
		cleaned[field] = val
	}
	return provider, rule, cleaned, nil
}

func normalizeSlackIMBindInput(raw map[string]string, rule imCredentialRule) (string, imCredentialRule, map[string]string, error) {
	appID := strings.TrimSpace(raw["appId"])
	botToken := strings.TrimSpace(raw["botToken"])
	signingSecret := strings.TrimSpace(raw["signingSecret"])
	appToken := strings.TrimSpace(raw["appToken"])
	if appID == "" {
		return "", imCredentialRule{}, nil, fmt.Errorf("%w: missing IM credential appId", ErrInvalid)
	}
	if botToken == "" || !strings.HasPrefix(botToken, "xoxb-") {
		return "", imCredentialRule{}, nil, fmt.Errorf("%w: IM credential botToken must start with xoxb-", ErrInvalid)
	}
	if appToken != "" && !strings.HasPrefix(appToken, "xapp-") {
		return "", imCredentialRule{}, nil, fmt.Errorf("%w: IM credential appToken must start with xapp-", ErrInvalid)
	}
	if signingSecret == "" && appToken == "" {
		return "", imCredentialRule{}, nil, fmt.Errorf("%w: missing IM credential signingSecret or appToken", ErrInvalid)
	}
	cleaned := map[string]string{"appId": appID, "botToken": botToken}
	if signingSecret != "" {
		cleaned["signingSecret"] = signingSecret
	}
	if appToken != "" {
		cleaned["appToken"] = appToken
	}
	return "slack", rule, cleaned, nil
}

func resolveIMBotName(requested, verified, agentName string) string {
	if v := strings.TrimSpace(requested); v != "" {
		return v
	}
	if v := strings.TrimSpace(verified); v != "" {
		return v
	}
	return "@" + agentName
}

func imCredentialAAD(connectionID, provider string) []byte {
	return []byte("autopilot-im:" + connectionID + ":" + provider)
}

func imStatusText(published, enabled bool, health string) string {
	if !enabled {
		return "已停用"
	}
	if !published {
		return "校验通过 · 待发布生效"
	}
	switch health {
	case IMHealthReady:
		return "已连接 · 运行中"
	case IMHealthDegraded:
		return "连接异常 · 重试中"
	default:
		return "已发布 · 连接中"
	}
}

func upsertIMBinding(cfg *ChannelConfig, binding IMChannelBinding) {
	for i := range cfg.IMBindings {
		if cfg.IMBindings[i].Provider != binding.Provider {
			continue
		}
		cfg.IMBindings[i] = binding
		syncChannelSummary(cfg)
		return
	}
	cfg.IMBindings = append(cfg.IMBindings, binding)
	syncChannelSummary(cfg)
}

func removeIMBinding(cfg *ChannelConfig, provider string) {
	kept := cfg.IMBindings[:0]
	for _, b := range cfg.IMBindings {
		if b.Provider != provider {
			kept = append(kept, b)
		}
	}
	cfg.IMBindings = kept
	if cfg.IMProvider == provider {
		cfg.IMProvider = ""
		cfg.IMBotName = ""
	}
	syncChannelSummary(cfg)
}

func syncChannelSummary(cfg *ChannelConfig) {
	if len(cfg.IMBindings) == 0 {
		cfg.IMEnabled = false
		return
	}
	for _, b := range cfg.IMBindings {
		if !b.Enabled {
			continue
		}
		cfg.IMEnabled = true
		if cfg.IMProvider == "" {
			cfg.IMProvider = b.Provider
		}
		if cfg.IMBotName == "" {
			cfg.IMBotName = b.BotName
		}
		return
	}
	cfg.IMEnabled = false
}

func maskAppID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) <= 8 {
		return trimmed
	}
	return trimmed[:6] + "…" + trimmed[len(trimmed)-4:]
}
