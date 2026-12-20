package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	gatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/google/uuid"
)

type workReports struct {
	gateway          *mcpgateway.Client
	channels         reportMessageChannels
	inspectMaterial  func(context.Context, groups.Invocation, gc.Attachment) (string, error)
	downloadMaterial func(context.Context, groups.Invocation, gc.Attachment) ([]byte, error)
	materials        *groupmaterials.Service
	auto             *roleAutoRuntime
	store            nativereport.Postgres
	groups           *groups.Service
	bodies           groups.BodyStore
	environments     reportEnvironments
	policy           mcpendpoint.Policy
	sourceAuthority  groupInvocationAuthority
}

func configureWorkReports(ctx context.Context, f foundation, s services, a *roleAutoRuntime, gate groupInvocationAuthority) error {
	r := &workReports{auto: a, store: nativereport.Postgres{Pool: f.stores.postgresPool}, groups: s.knowledge.groupChat, bodies: s.knowledge.sources, policy: f.opts.MCPPolicy}
	if environmentConfig := s.marketplace.EnvironmentConfig; environmentConfig != nil {
		r.environments = environmentConfig
		r.gateway = environmentConfig.MCPGateway()
	}
	r.sourceAuthority = gate
	r.channels = s.connectors.enterprise
	r.materials = &groupmaterials.Service{Pool: f.stores.postgresPool, Bodies: s.knowledge.sources}
	if err := r.materials.Migrate(ctx); err != nil {
		return err
	}
	if err := r.store.Migrate(ctx); err != nil {
		return err
	}
	a.reports = r
	if a.authority.intakes != nil {
		a.authority.intakes.reports = r
	}
	return nil
}

func (r *workReports) service() *nativereport.Service {
	return &nativereport.Service{Store: r.store, Bodies: r.bodies, Authorize: r.authorize, Connect: r.connect, Queue: r.queue}
}

func (r *workReports) authorize(ctx context.Context, scope nativereport.Scope) error {
	p, ok := identity.PrincipalFromContext(ctx)
	if !ok || !reportPrincipal(p, scope) {
		return nativereport.ErrForbidden
	}
	root, err := r.auto.repo.GetRoot(ctx, scope.RootID)
	if err != nil {
		return err
	}
	if reportWorkStopped(root.State) {
		return nativereport.ErrForbidden
	}
	if err = r.matchReportScope(ctx, p, root, scope); err != nil {
		return err
	}
	verdict, err := r.auto.authority.CheckAuthority(ctx, root)
	if err != nil {
		return err
	}
	if !reportAuthorityValid(verdict) {
		return nativereport.ErrForbidden
	}
	if err = r.authorizeSource(ctx, scope); err != nil {
		return err
	}
	if scope.MaterialInputID != "" {
		return r.checkInputSources(ctx, scope.MaterialInputID)
	}
	return nil
}

func reportAuthorityValid(v collaborationrun.AuthorityVerdict) bool { return v.Valid && !v.Revoked }

func reportWorkStopped(state collaborationrun.RootState) bool {
	return state == collaborationrun.RootCancelling || state == collaborationrun.RootCancelled || state == collaborationrun.RootExpired
}

type reportEnvironments interface {
	ResolveForUse(context.Context, identity.Principal, environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error)
}

func (r *workReports) scope(ctx context.Context, p identity.Principal, root collaborationrun.Root) (nativereport.Scope, error) {
	if !reportRootOwner(root, p) {
		return nativereport.Scope{}, nativereport.ErrForbidden
	}
	if root.Source == collaborationrun.SourceGroupInvocation {
		return r.intakeScope(ctx, p, root)
	}
	return r.acceptedScope(ctx, p, root)
}
func (r *workReports) acceptedScope(ctx context.Context, p identity.Principal, root collaborationrun.Root) (nativereport.Scope, error) {
	var scope nativereport.Scope
	var source []byte
	var executionID string
	err := r.store.Pool.QueryRow(ctx, `SELECT id,group_id,topic_id,employee_id,snapshot_id,cutoff_seq FROM fusion_group_executions WHERE owner_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND turn_id=$4 AND state IN ('accepted','replied')`, p.SubjectID, root.WorkspaceID, root.ConversationID, root.SourceTurnID).Scan(&executionID, &scope.GroupID, &scope.TopicID, &scope.EmployeeID, &scope.SnapshotID, &scope.CutoffSeq)
	if err != nil {
		return scope, err
	}
	source, scope.InvocationID, err = r.source(ctx, executionID)
	if err != nil {
		return scope, err
	}
	var trusted groups.InvocationSource
	if json.Unmarshal(source, &trusted) != nil || !imgateway.SupportsGroupCollection(trusted.Provider) {
		return scope, nativereport.ErrInvalid
	}
	scope.RootID, scope.OwnerID, scope.WorkspaceID = root.ID, p.SubjectID, root.WorkspaceID
	scope.RequirementRevision = root.RequirementRevision
	scope.Provider, scope.InstallationID, scope.ExternalChatID = trusted.Provider, trusted.InstallationID, trusted.ExternalGroupID
	scope.APIDomain, err = r.sourceAPIDomain(ctx, trusted)
	if err != nil {
		return scope, err
	}
	if root.Audience.ID != scope.GroupID {
		return scope, nativereport.ErrForbidden
	}
	group, err := r.groups.Get(ctx, p, scope.GroupID)
	if err != nil {
		return scope, err
	}
	if !reportMembership(group, scope) {
		return scope, nativereport.ErrForbidden
	}
	err = r.scopeMaterials(ctx, &scope)
	return scope, err
}

func (r *workReports) source(ctx context.Context, executionID string) ([]byte, string, error) {
	rows, err := r.store.Pool.Query(ctx, `SELECT i.id,i.owner_id,i.workspace_id,i.source FROM fusion_group_invocations i JOIN fusion_group_executions e ON e.group_id=i.group_id AND e.topic_id=i.topic_id AND e.message_id=i.message_id AND e.employee_id=i.employee_id AND e.owner_id=i.owner_id WHERE e.id=$1`, executionID)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id, owner, workspace string
		var raw []byte
		if err = rows.Scan(&id, &owner, &workspace, &raw); err != nil {
			return nil, "", err
		}
		if executionID == "group-execution-"+roleAutoDigest([]string{owner, workspace, id})[:40] {
			return raw, id, nil
		}
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	return nil, "", nativereport.ErrForbidden
}

func (r *workReports) connect(ctx context.Context, scope nativereport.Scope, connection nativereport.Connection) (nativereport.Native, error) {
	caller := reportMCPCaller{reports: r, scope: scope, connection: connection}
	content, err := caller.configuration(ctx)
	if err != nil {
		return nil, err
	}
	tools, err := caller.tools(ctx, content)
	if err != nil {
		return nil, nativereport.ErrCapabilities
	}
	available := map[string]bool{}
	for _, tool := range tools {
		available[tool.Name] = true
	}
	if !reportMCPToolsAvailable(available) {
		return nil, nativereport.ErrCapabilities
	}
	return nativereport.Lark{Caller: caller}, nil
}

func reportMCPToolsAvailable(available map[string]bool) bool {
	return available["docx_builtin_import"] && available["drive_v1_permissionMember_create"] && available["drive_v1_permissionMember_list"]
}

type reportMCPCaller struct {
	reports    *workReports
	scope      nativereport.Scope
	connection nativereport.Connection
}

func (c reportMCPCaller) configuration(ctx context.Context) (reportMCPConfiguration, error) {
	if err := c.reports.authorize(ctx, c.scope); err != nil {
		return reportMCPConfiguration{}, err
	}
	p, _ := identity.PrincipalFromContext(ctx)
	snapshot, err := c.reports.environments.ResolveForUse(ctx, p, environmentconfig.ResolveRequest{ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: c.connection.AssetID, ArtifactVersion: c.connection.Version, WorkspaceID: c.scope.WorkspaceID, TemplateVersion: c.connection.Version, EnvironmentID: c.connection.EnvironmentID, UseID: "report-mcp:" + uuid.NewString()})
	if err != nil {
		return reportMCPConfiguration{}, err
	}
	raw, err := personalLarkConfiguration(snapshot, p.SubjectID)
	if err != nil {
		return reportMCPConfiguration{}, err
	}
	regional, err := reportRegionalConfiguration(raw, c.scope.APIDomain)
	if err != nil {
		return reportMCPConfiguration{}, err
	}
	return reportMCPConfiguration{Content: regional, CredentialRevisions: environmentconfig.CredentialRevisions(snapshot)}, nil
}

// 官方 Streamable 服务将 Authorization 的 bearer 用作本次用户 token。
// 强制个人字段与该 header 一致，剔除 URL 覆盖身份，避免平台/静态 token 兜底。
func personalLarkConfiguration(s environmentconfig.UseSnapshot, owner string) (json.RawMessage, error) {
	value, err := personalLarkToken(s, owner)
	if err != nil {
		return nil, err
	}
	var config struct {
		Servers map[string]reportMCPServer `json:"mcpServers"`
	}
	if json.Unmarshal(s.RenderedContent, &config) != nil || len(config.Servers) != 1 {
		return nil, nativereport.ErrInvalid
	}
	for key, server := range config.Servers {
		server, err = personalLarkServer(server, value)
		if err != nil {
			return nil, err
		}
		config.Servers[key] = server
	}
	return json.Marshal(config)
}

func reportPrincipal(p identity.Principal, s nativereport.Scope) bool {
	return p.SubjectID == s.OwnerID && !p.IsService() && p.Status == identity.UserActive && p.CanAccessWorkspace(s.WorkspaceID)
}

func reportRootOwner(r collaborationrun.Root, p identity.Principal) bool {
	return r.OwnerUserID == p.SubjectID && r.Audience.Kind == collaborationrun.AudienceGroup && p.CanAccessWorkspace(r.WorkspaceID)
}

func reportMembership(g groups.Group, s nativereport.Scope) bool {
	return g.Membership.Write && g.Membership.WorkspaceID == s.WorkspaceID
}

func personalLarkToken(s environmentconfig.UseSnapshot, owner string) (string, error) {
	value := s.Values["artifact.LARK_USER_ACCESS_TOKEN"]
	if strings.TrimSpace(value) == "" {
		return "", nativereport.ErrForbidden
	}
	for _, field := range s.FrozenValues {
		if field.Key == "LARK_USER_ACCESS_TOKEN" && field.UserID == owner && field.ArtifactKind == environmentconfig.ArtifactMCP {
			return value, nil
		}
	}
	return "", nativereport.ErrForbidden
}

type reportMCPServer = gatewayapi.Source

func personalLarkServer(server reportMCPServer, value string) (reportMCPServer, error) {
	if server.Headers["Authorization"] != "Bearer "+value {
		return server, nativereport.ErrForbidden
	}
	u, err := url.Parse(server.URL)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return server, nativereport.ErrInvalid
	}
	q := u.Query()
	q.Set("tokenMode", "user_access_token")
	q.Set("domain", "https://open.larksuite.com")
	q.Set("toolNameCase", "snake")
	u.RawQuery = q.Encode()
	server.URL = u.String()
	return server, nil
}

func (c reportMCPCaller) Call(ctx context.Context, name string, args any) (json.RawMessage, error) {
	content, err := c.configuration(ctx)
	if err != nil {
		return nil, err
	}
	return c.call(ctx, content, name, args)
}

func (r *workReports) queue(ctx context.Context, v nativereport.Version) (int64, error) {
	if err := r.authorize(ctx, v.Scope); err != nil {
		return 0, err
	}
	text := fmt.Sprintf("%s · 报告 v%d\n%s\n完整报告：%s\n已授予本群阅读权限。", v.Title, v.Number, v.Summary, v.URL)
	if !imgateway.IsLarkProvider(v.Scope.Provider) {
		var err error
		text, err = r.reportText(ctx, v)
		if err != nil {
			return 0, err
		}
	}
	result, err := r.groups.SendAgent(ctx, mustReportPrincipal(ctx), groups.SendAgentRequest{EmployeeID: v.Scope.EmployeeID, SendRequest: groups.SendRequest{Publication: &groups.Publication{RootID: v.RootID, Kind: "report", ID: v.ID}, GroupChatID: v.Scope.GroupID, TopicID: v.Scope.TopicID, Text: text, IdempotencyKey: "work-report:" + v.ID, DeliveryChannel: &groups.Channel{Provider: v.Scope.Provider, InstallationID: v.Scope.InstallationID, ExternalGroupID: v.Scope.ExternalChatID}}})
	return result.Event.Seq, err
}

// reportText 核验固定正文并限制完整消息字节数；超限时不入队，避免截断后误称完整交付。
func (r *workReports) reportText(ctx context.Context, v nativereport.Version) (string, error) {
	body, err := r.bodies.Get(ctx, v.BodyKey, 512<<10)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != v.Digest {
		return "", nativereport.ErrConflict
	}
	return nativereport.TextMessage(v.Title, v.Number, string(body))
}

func mustReportPrincipal(ctx context.Context) identity.Principal {
	p, _ := identity.PrincipalFromContext(ctx)
	return p
}

func (r *workReports) matchReportScope(ctx context.Context, p identity.Principal, root collaborationrun.Root, scope nativereport.Scope) error {
	current, err := r.scopeForRequirement(ctx, p, root, scope.RequirementRevision)
	if err != nil {
		return err
	}
	if err = r.scopeFixedMaterials(ctx, &current, scope); err != nil {
		return err
	}
	if current != scope || root.RequirementRevision < scope.RequirementRevision {
		return nativereport.ErrConflict
	}
	return nil
}
