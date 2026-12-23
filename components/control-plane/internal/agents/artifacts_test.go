package agentsservice

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// artifactStore 只在工作区和 ID 都匹配时返回 Run。
type artifactStore struct {
	Store
	run automation.Run
}

func (s artifactStore) GetRun(_ context.Context, workspace, id string) (automation.Run, error) {
	if s.run.WorkspaceID != workspace || s.run.ID != id {
		return automation.Run{}, ErrNotFound
	}
	return s.run, nil
}

// fakeSigner 记录签名的 key 和有效期。
type fakeSigner struct {
	key string
	ttl time.Duration
	err error
}

func (s *fakeSigner) PresignGet(_ context.Context, key string, ttl time.Duration) (string, error) {
	s.key, s.ttl = key, ttl
	return "https://s3.example/b/" + key + "?X-Amz-Signature=x", s.err
}

const artifactRun = "automation-0123456789abcdef0123456789abcdef"

// 产物在独立前缀 automation/<工作区>/runs/<run>/ 下。oldPrefixURI 使用已删除的前缀 <workspace>/runs/<run>/。
const newArtifactURI = "s3://b/automation/w/runs/automation-0123456789abcdef0123456789abcdef/agent/a2/report.md"

const artifactURI = "s3://b/automation/w/runs/automation-0123456789abcdef0123456789abcdef/agent/a1/report.md"

const oldPrefixURI = "s3://b/w/runs/automation-0123456789abcdef0123456789abcdef/agent/a1/old.md"

func artifactService(signer *fakeSigner) *Service {
	// 第二个文件在其他 Run 的前缀下。它出现在输出中，也不能签名。
	files := []any{
		map[string]any{"uri": artifactURI, "name": "report.md", "mediaType": "text/markdown", "sizeBytes": 4, "sha256": "x"},
		map[string]any{"uri": newArtifactURI, "name": "report.md"},
		map[string]any{"uri": oldPrefixURI, "name": "old.md"},
		map[string]any{"uri": "s3://b/automation/other/runs/' + run1 + '/agent/a1/leak.md", "name": "leak.md"},
		map[string]any{"uri": "s3://b/w/runs/automation-fedcba9876543210fedcba9876543210/agent/a1/leak.md", "name": "leak.md"},
	}
	run := automation.Run{ID: "automation-0123456789abcdef0123456789abcdef", WorkspaceID: "w", Nodes: []automation.NodeResult{
		{ID: "plain", Output: map[string]any{"result": "ok"}},
		{ID: "broken", Output: map[string]any{"files": "not a list"}},
		{ID: "agent", Output: map[string]any{"files": files}},
	}}
	return &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: artifactStore{run: run}, Artifacts: Artifacts{Signer: signer, Bucket: "b"}}
}

// 链接只签名 Run 自己的产物，有效期为 5 分钟。
func TestArtifactURLSignsTheRunArtifact(t *testing.T) {
	signer := &fakeSigner{}
	before := time.Now()
	link, err := artifactService(signer).ArtifactURL(t.Context(), principal(iam.WorkspaceViewer), "w", artifactRun, artifactURI)
	if err != nil {
		t.Fatal(err)
	}
	if signer.key != "automation/w/runs/automation-0123456789abcdef0123456789abcdef/agent/a1/report.md" || signer.ttl != ArtifactLinkTTL || link.URL == "" {
		t.Fatalf("key=%q ttl=%s link=%+v", signer.key, signer.ttl, link)
	}
	if link.ExpiresAt.Before(before.Add(ArtifactLinkTTL)) || link.ExpiresAt.After(time.Now().Add(ArtifactLinkTTL)) {
		t.Fatalf("expiresAt=%s", link.ExpiresAt)
	}
}

// 独立前缀 automation/<工作区>/runs/<run>/ 下的产物也可以签名。
func TestArtifactURLSignsTheNewPrefix(t *testing.T) {
	signer := &fakeSigner{}
	if _, err := artifactService(signer).ArtifactURL(t.Context(), principal(iam.WorkspaceViewer), "w", artifactRun, newArtifactURI); err != nil {
		t.Fatal(err)
	}
	if signer.key != "automation/w/runs/automation-0123456789abcdef0123456789abcdef/agent/a2/report.md" {
		t.Fatalf("key=%q", signer.key)
	}
}

// 不属于这个 Run 的 uri、其他工作区的 Run、没有权限和没有配置都不签名。
func TestArtifactURLRefusesOtherObjects(t *testing.T) {
	outsider := iam.Principal{SubjectID: "x", WorkspaceIDs: []string{"other"}, Memberships: []iam.Membership{{WorkspaceID: "other", Role: iam.WorkspaceAdmin}}}
	for _, tc := range []struct {
		name, workspace, run, uri string
		principal                 iam.Principal
		want                      error
	}{
		{"uri not in run", "w", artifactRun, "s3://b/w/runs/automation-0123456789abcdef0123456789abcdef/agent/a1/other.md", principal(iam.WorkspaceMember), ErrNotFound},
		{"other bucket", "w", artifactRun, "s3://c/w/runs/automation-0123456789abcdef0123456789abcdef/agent/a1/report.md", principal(iam.WorkspaceMember), ErrNotFound},
		{"old prefix", "w", artifactRun, oldPrefixURI, principal(iam.WorkspaceMember), ErrNotFound},
		{"other run prefix", "w", artifactRun, "s3://b/w/runs/automation-fedcba9876543210fedcba9876543210/agent/a1/leak.md", principal(iam.WorkspaceMember), ErrNotFound},
		{"other workspace", "other", artifactRun, artifactURI, outsider, ErrNotFound},
		{"other workspace prefix", "w", artifactRun, "s3://b/automation/other/runs/automation-0123456789abcdef0123456789abcdef/agent/a1/leak.md", principal(iam.WorkspaceMember), ErrNotFound},
		{"forbidden", "w", artifactRun, artifactURI, outsider, ErrForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signer := &fakeSigner{}
			_, err := artifactService(signer).ArtifactURL(t.Context(), tc.principal, tc.workspace, tc.run, tc.uri)
			if !errors.Is(err, tc.want) || signer.key != "" {
				t.Fatalf("err=%v key=%q", err, signer.key)
			}
		})
	}
	unconfigured := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: artifactStore{}}
	if _, err := unconfigured.ArtifactURL(t.Context(), principal(iam.WorkspaceMember), "w", artifactRun, artifactURI); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err=%v", err)
	}
	failing := &fakeSigner{err: errors.New("sign failed")}
	if _, err := artifactService(failing).ArtifactURL(t.Context(), principal(iam.WorkspaceMember), "w", artifactRun, artifactURI); err == nil {
		t.Fatal("expected sign error")
	}
}

// 流程声明了文件而没有产物存储时，派发让 Run 以 artifact_store_unavailable 失败，不发往 Worker。
// 配置了产物存储，或者只有隐式的 files 输出时，Run 正常派发。
func TestDispatchRequiresArtifactStoreForDeclaredFiles(t *testing.T) {
	for name, tc := range map[string]struct {
		outputs   []automation.Field
		artifacts Artifacts
		failed    bool
	}{
		"declared files without store": {[]automation.Field{{Name: "report", Type: automation.FileType}}, Artifacts{}, true},
		"declared files with store":    {[]automation.Field{{Name: "report", Type: automation.FileType}}, Artifacts{Signer: &fakeSigner{}, Bucket: "b"}, false},
		"implicit files without store": {nil, Artifacts{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			def := definition()
			def.Revision, def.Graph.WorkNodes[0].Outputs = 1, tc.outputs
			revision, err := automation.Freeze(def, nil)
			if err != nil {
				t.Fatal(err)
			}
			store := &memoryStore{definition: def, revision: revision}
			worker := &fakeWorker{}
			service := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: worker, Credentials: newFakeCredentials(), Artifacts: tc.artifacts, Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
				return nil, nil
			}}
			run := invokeFixture(t, service)
			worker.result = automation.Run{ID: run.ID, WorkspaceID: "w", Digest: run.Digest, Status: "running", ExecutionGeneration: 1}
			if err := service.reconcile(t.Context(), store.run); err != nil {
				t.Fatal(err)
			}
			failed := store.run.Status == "failed" && strings.Contains(store.run.Failure, CodeArtifactStoreUnavailable) && strings.Contains(store.run.Failure, "agent")
			if failed != tc.failed || (worker.starts == 0) != tc.failed {
				t.Fatalf("status=%q failure=%q starts=%d", store.run.Status, store.run.Failure, worker.starts)
			}
		})
	}
}
