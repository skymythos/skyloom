package application

import (
	"context"
	"os"
	"strconv"
	"time"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runtime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type groupSandboxAuthorization struct {
	groups     *groups.Service
	principals collaborationPrincipals
}

func (a groupSandboxAuthorization) principal(ctx context.Context, user string) (iam.Principal, error) {
	p, err := a.principals.ResolveActivePrincipal(ctx, user)
	if err != nil || p.SubjectID != user || p.IsService() || p.Status != iam.UserActive {
		return iam.Principal{}, groups.ErrForbidden
	}
	return p, nil
}

func (a groupSandboxAuthorization) RequireMember(ctx context.Context, group, user string) error {
	p, err := a.principal(ctx, user)
	if err != nil {
		return err
	}
	g, err := a.groups.Get(ctx, p, group)
	if err != nil {
		return err
	}
	if !g.Membership.Write {
		return groups.ErrForbidden
	}
	return nil
}

func (a groupSandboxAuthorization) ClaimAdministrator(ctx context.Context, group, user string) error {
	p, err := a.principal(ctx, user)
	if err != nil {
		return err
	}
	return a.groups.ClaimAdministrator(ctx, p, group)
}

func (a groupSandboxAuthorization) RequireAdministrator(ctx context.Context, group, user string) error {
	p, err := a.principal(ctx, user)
	if err != nil {
		return err
	}
	g, err := a.groups.Get(ctx, p, group)
	if err != nil {
		return err
	}
	if g.OwnerID != p.SubjectID || !g.Membership.Write {
		return groups.ErrForbidden
	}
	return nil
}

func (a groupSandboxAuthorization) TransferAdministrator(ctx context.Context, group, from, to string) error {
	p, err := a.principal(ctx, from)
	if err != nil {
		return err
	}
	next, err := a.principal(ctx, to)
	if err != nil {
		return err
	}
	return a.groups.TransferAdministrator(ctx, p, next, group)
}

func (a groupSandboxAuthorization) RequireDissolved(ctx context.Context, group string) error {
	return a.groups.RequireDissolved(ctx, group)
}

func newGroupSandboxes(f foundation, s services, x *execution, c collabLayer, materials *groupmaterials.Service) (*runtime.Service, error) {
	reports := nativereport.Postgres{Pool: f.stores.postgresPool}
	if err := reports.Migrate(f.life.Context()); err != nil {
		return nil, err
	}
	repository := runtime.NewPostgresRepository(f.stores.postgresPool)
	if err := repository.Migrate(f.life.Context()); err != nil {
		return nil, err
	}
	selected, err := s.marketplace.SandboxRuntime.ResolveDevelopment(f.life.Context(), "", "")
	if err != nil {
		return nil, err
	}
	resources := selected.Resources
	config := runtime.RuntimeConfig{
		InstallationID: sandbox.InstallationID(f.opts.SandboxInstallationID),
		Image:          selected.Image.Image, TemplateRef: x.groupTemplateRef, Revision: selected.Revision,
		Resources: sandbox.ResourceRequirements{
			Requests: map[string]string{"cpu": strconv.Itoa(resources.CPURequestMillis) + "m", "memory": strconv.Itoa(resources.MemoryRequestMiB) + "Mi"},
			Limits:   map[string]string{"cpu": strconv.Itoa(resources.CPULimitMillis) + "m", "memory": strconv.Itoa(resources.MemoryLimitMiB) + "Mi"},
		},
	}
	tokenKey := []byte(os.Getenv("FUSION_SANDBOX_TOKEN_KEY"))
	return runtime.New(runtime.Config{Repository: repository, Provider: x.groupSandboxes,
		Authorization:  groupSandboxAuthorization{groups: s.knowledge.groupChat, principals: f.identity.service},
		Cleanup:        groupSandboxCleaner{pool: f.stores.postgresPool, groups: s.knowledge.groupChat, materials: materials, bodies: s.knowledge.sources, works: c.late.automatic.repo, reports: reports},
		Activity:       groupSandboxActivity{provider: x.groupSandboxes, load: repository.Read, daemonTokenKey: tokenKey},
		SecretLeases:   x.managedRoleSecretLeases,
		DaemonTokenKey: tokenKey,
		Runtime:        config,
		IdleTimeout:    time.Duration(f.opts.DevelopmentEnvironmentIdleDefault) * time.Minute,
	})
}

// 执行回执和会话索引也参与群解散的写屏障。触发器覆盖已经排队的旧写入，
// 避免清理删除索引后，迟到的 RegisterConversation 或 SaveIntent 重建群数据。
const groupExecutionFenceSchema = `
CREATE OR REPLACE FUNCTION fusion_require_live_execution_group(requested_group text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE canonical_group text; locked_group text; found_group boolean := false;
BEGIN
 IF requested_group IS NULL OR requested_group='' THEN
  RAISE EXCEPTION 'group execution requires group identity' USING ERRCODE='23514';
 END IF;
 SELECT coalesce((SELECT group_id FROM fusion_group_aliases WHERE alias_group_id=requested_group),requested_group) INTO canonical_group;
 FOR locked_group IN SELECT id FROM fusion_group_chats WHERE id IN (requested_group,canonical_group) ORDER BY id FOR UPDATE LOOP
  found_group := true;
 END LOOP;
 -- 归并与本次写入可能同时等待 alias 群锁，取得锁后再读取权威群。
 SELECT coalesce((SELECT group_id FROM fusion_group_aliases WHERE alias_group_id=requested_group),requested_group) INTO canonical_group;
 PERFORM id FROM fusion_group_chats WHERE id=canonical_group FOR UPDATE;
 IF NOT found_group OR NOT FOUND OR EXISTS(SELECT 1 FROM fusion_group_dissolutions WHERE group_id IN (requested_group,canonical_group)) THEN
  RAISE EXCEPTION 'group execution is dissolved or unavailable' USING ERRCODE='23514';
 END IF;
END $$;
CREATE OR REPLACE FUNCTION fusion_guard_group_execution_write() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE requested_group text;
BEGIN
 IF TG_TABLE_NAME='fusion_group_execution_cards' THEN
  SELECT group_id INTO requested_group FROM fusion_group_executions WHERE id=NEW.execution_id;
 ELSE
  requested_group := NEW.group_id;
 END IF;
 PERFORM fusion_require_live_execution_group(requested_group);
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS fusion_group_execution_fence ON fusion_group_execution_conversations;
CREATE TRIGGER fusion_group_execution_fence BEFORE INSERT OR UPDATE ON fusion_group_execution_conversations
 FOR EACH ROW EXECUTE FUNCTION fusion_guard_group_execution_write();
DROP TRIGGER IF EXISTS fusion_group_execution_fence ON fusion_group_executions;
CREATE TRIGGER fusion_group_execution_fence BEFORE INSERT OR UPDATE ON fusion_group_executions
 FOR EACH ROW EXECUTE FUNCTION fusion_guard_group_execution_write();
DROP TRIGGER IF EXISTS fusion_group_execution_fence ON fusion_group_execution_cards;
CREATE TRIGGER fusion_group_execution_fence BEFORE INSERT OR UPDATE ON fusion_group_execution_cards
 FOR EACH ROW EXECUTE FUNCTION fusion_guard_group_execution_write();`
