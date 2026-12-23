package agentsservice

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 成员可以发布引用本工作区可用环境的定义。
func TestMemberPublishesFlowWithEnvironments(t *testing.T) {
	def := twoNodeDefinition("env-a", "env-b")
	service, store := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = twoEnvironments()
	member := principal(iam.WorkspaceMember)
	if _, err := service.Check(t.Context(), member, def); err != nil {
		t.Fatal("member could not check a draft that references environments", err)
	}
	revision, err := service.Publish(t.Context(), member, "w", def.ID, 1)
	if err != nil || store.revision.Digest != revision.Digest {
		t.Fatal(revision, err)
	}
}

// 定义不引用环境时，成员可以发布。
func TestMemberPublishesFlowWithoutEnvironments(t *testing.T) {
	def := definition()
	def.Revision = 1
	service, _ := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = nil
	if _, err := service.Publish(t.Context(), principal(iam.WorkspaceMember), "w", def.ID, 1); err != nil {
		t.Fatal(err)
	}
}

// 定义只能引用本工作区的环境，并且环境必须可以解析。
func TestCheckRefusesEnvironmentsOutsideTheWorkspace(t *testing.T) {
	def := twoNodeDefinition("env-a", "env-b")
	member := principal(iam.WorkspaceMember)
	cases := map[string]struct {
		workspace string
		missing   bool
		code      string
	}{
		"platform":  {workspace: "", code: CodeEnvironmentScope},
		"foreign":   {workspace: "other", code: CodeEnvironmentScope},
		"not found": {missing: true, code: CodeEnvironmentNotFound},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			service, _ := environmentService(t, def, nil, &fakeWorker{})
			environments := twoEnvironments()
			envB := environments.environments["env-b"]
			envB.WorkspaceID = test.workspace
			environments.environments["env-b"] = envB
			if test.missing {
				delete(environments.environments, "env-b")
			}
			service.Environments = environments
			_, checkErr := service.Check(t.Context(), member, def)
			_, publishErr := service.Publish(t.Context(), member, "w", def.ID, def.Revision)
			_, trialErr := service.Trial(t.Context(), member, "w", def.ID, map[string]any{"value": "a"}, "scope")
			for _, err := range []error{checkErr, publishErr, trialErr} {
				var refusal *AdmissionError
				if !errors.As(err, &refusal) || refusal.Code != test.code || refusal.Detail != "env-b" {
					t.Fatal(err)
				}
			}
		})
	}
	service, _ := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = nil
	if _, err := service.Check(t.Context(), member, def); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

// 存量 revision 没有默认环境时，准入使用定义行中迁移后的默认环境，revision 不变。
