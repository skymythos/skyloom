package managed

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func TestPinnedSystemSkillSurvivesNativePreparationAndTheNextInvocation(t *testing.T) {
	bundle := systemskills.Bundles()[0]
	files := make([]skillbundle.File, 0, len(bundle.Files))
	for _, file := range bundle.Files {
		mode := fs.FileMode(0o644)
		if file.Executable {
			mode = 0o755
		}
		files = append(files, skillbundle.File{Path: file.Path, Content: file.Content, Mode: mode})
	}
	compiler, _ := skillbundle.New(skillbundle.DefaultLimits)
	archive, err := compiler.Compile(files)
	if err != nil {
		t.Fatal(err)
	}
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(archive.Archive) }))
	defer registry.Close()
	root, home := t.TempDir(), t.TempDir()
	engine := NewSupervisorManagedEngine("owner", t.TempDir(), nil)
	request := managedEngineTestRequest()
	request.CapabilityDownloadToken = "download-token"
	request.Capabilities.Version = runnerv1.CapabilityLockVersion
	request.Capabilities.Skills = []runnerv1.SkillBundleLock{{ID: "published-system-skill", SkillName: bundle.Name, Version: bundle.Version, Digest: "sha256:" + archive.SHA256, BlobRef: archive.SHA256, DownloadURL: registry.URL, EntryPoint: "SKILL.md", Required: true}}
	request.Capabilities.StageProfiles = []runnerv1.StageCapabilityProfile{{WorkNodeID: managedWorkNodeID, Skills: []string{"published-system-skill"}}}
	for range 2 {
		if err := engine.materializeMemberSkills(t.Context(), root, home, request); err != nil {
			t.Fatal(err)
		}
		if err := systemskills.PrepareHome(home); err != nil {
			t.Fatalf("same role/default skill prevents native session startup: %v", err)
		}
	}
	if same, err := systemskills.EquivalentDirectory(bundle.Name, filepath.Join(root, "capabilities", "skills", bundle.Name)); err != nil || !same {
		t.Fatalf("published release was changed: %v %v", same, err)
	}
	link := filepath.Join(home, ".codex", "skills", bundle.Name)
	if _, err := os.Stat(filepath.Join(link, "scripts", "ensure_index.py")); err != nil {
		t.Fatal(err)
	}
	// 穿过真实 Member Engine -> 原生 Manager -> ACP 子进程接缝，验证启动和下一轮都能返回回答。
	runnerRoot := t.TempDir()
	script := writeNativeConversationFixture(t, runnerRoot)
	sessions, err := agentsession.New(agentsession.Config{NativeFactory: acpbot.New, Root: runnerRoot, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer sessions.Close()
	members := NewMemberExecutionEngine(NewSupervisorManagedEngine("user-1", runnerRoot, nil), sessions, 7)
	defer members.Close()
	request.RuntimeID, request.ActionMode = "codex", "automatic"
	workspace := filepath.Join(runnerRoot, "sessions", request.WorkspaceID, request.ConversationID)
	for index := range 2 {
		if index == 1 {
			request.InvocationID = "next-invocation"
		}
		result, err := members.Start(t.Context(), request, workspace)
		if err != nil {
			t.Fatal(err)
		}
		testManagedPollUntil(t, 4*time.Second, 5*time.Millisecond, func() bool {
			if result.State != managedrole.StateWorking {
				return true
			}
			result, err = members.Get(t.Context(), managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: result.ExecutionID})
			if err != nil {
				t.Fatal(err)
			}
			return result.State != managedrole.StateWorking
		}, func() {})
		if result.State != managedrole.StateCompleted || result.Text == "" {
			t.Fatalf("native answer=%+v", result)
		}
	}
	// 默认入口被用户修改后，下一次调用必须拒绝，不能因归并而放宽内容校验。
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("changed instructions"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := engine.materializeMemberSkills(t.Context(), root, home, request); err == nil {
		t.Fatal("changed system Skill was accepted as the pinned release")
	}
}
