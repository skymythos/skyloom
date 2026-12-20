package application

import (
	"errors"
	"testing"
)

func TestAssembleRuntimeStopsAtTheFirstFailedLayer(t *testing.T) {
	setSmokeEnvironment(t)
	providers := sandboxProviderModes{task: "e2b", development: "agent-sandbox"}
	run := func(opts *Options, factoryErr error) (int, error) {
		life := newLifecycle()
		defer life.Close()
		calls := 0
		_, err := assembleRuntime(life, opts, providers, false, fakeAgentSandboxFactory(t, &calls, factoryErr))
		return calls, err
	}

	opts := smokeOptions(t)
	opts.WorkMode = "unknown"
	calls, err := run(opts, nil)
	requireStartupFailure(t, err, 2, "configure work mode")
	if calls != 0 {
		t.Fatalf("factory calls = %d after the foundation failure", calls)
	}

	t.Setenv("FUSION_KNOWLEDGE_S3_BUCKET", "")
	calls, err = run(smokeOptions(t), nil)
	requireStartupFailure(t, err, 1, "configure Knowledge source object storage")
	if calls != 0 {
		t.Fatalf("factory calls = %d after the services failure", calls)
	}

	knowledgeTestEnv(t)
	calls, err = run(smokeOptions(t), errors.New("no service account"))
	if cause, _ := requireExecutionFailure(t, err, 2, "create Development Environment Agent Sandbox adapter"); cause != "no service account" || calls != 1 {
		t.Fatalf("cause = %q, calls = %d", cause, calls)
	}
}

func TestAssembleCollaborationReportsTheFailedStep(t *testing.T) {
	setSmokeEnvironment(t)
	st := smokeRuntime(t)
	t.Setenv("FUSION_OBSERVABILITY_BACKEND", "greptimedb")
	t.Setenv("FUSION_OBSERVABILITY_QUERY_ENDPOINT", "ftp://greptime")
	_, err := assembleCollaboration(st.life, st.rt.foundation, st.rt.services, st.rt.execution)
	requireStartupFailure(t, err, 2, "configure knowledge quality")
	st.life.Close()

	t.Setenv("FUSION_OBSERVABILITY_BACKEND", "")
	st = smokeRuntime(t)
	t.Setenv("FUSION_SANDBOX_ACCESS_KEY", "not-base64url-32-bytes")
	c, err := assembleCollaboration(st.life, st.rt.foundation, st.rt.services, st.rt.execution)
	requireStartupFailure(t, err, 2, "configure Sandbox access key")
	if c.tasks.application.Tasks == nil || c.workspace.application == nil || c.roles.agents.service == nil {
		t.Fatalf("collaboration before the Cowork session failure = %+v", c)
	}
	st.life.Close()

	// 在新的测试库中用同名视图占住平台 Bot 事件表，让 Lark 迁移失败；前面的步骤不使用这张表。
	setSmokeEnvironment(t)
	st = smokeRuntime(t)
	if _, err = st.rt.foundation.stores.postgresPool.Exec(t.Context(), `CREATE VIEW lark_bot_events AS SELECT 1 AS id`); err != nil {
		t.Fatal(err)
	}
	c, err = assembleCollaboration(st.life, st.rt.foundation, st.rt.services, st.rt.execution)
	requireStartupFailure(t, err, 2, "migrate platform Bot repository")
	if c.roles.agents.service == nil || c.lark.Controller != nil {
		t.Fatalf("collaboration before the Lark failure = %+v", c)
	}
}

func TestAssembleWorkforceReportsTheFailedStep(t *testing.T) {
	setSmokeEnvironment(t)
	st := smokeCollaboration(t)
	st.rt.foundation.stores.postgresPool.Close()
	_, err := assembleWorkforce(st.mux, st.rt, st.c)
	requireStartupFailure(t, err, 2, "configure role automatic collaboration")

}

func TestAssembleHTTPReportsTheFailedStep(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(t *testing.T, st *smokeStack)
		message string
	}{
		{"Cowork event sources", func(t *testing.T, _ *smokeStack) { t.Setenv("FUSION_AUTOMATION_EVENT_SOURCES_JSON", "{") }, "configure Cowork event sources"},
		{"flow ingress secret", func(t *testing.T, _ *smokeStack) { t.Setenv(flowIngressRootEnv, "short") }, "configure flow schedule ingress"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setSmokeEnvironment(t)
			st := smokeWorkforce(t)
			tc.prepare(t, st)
			_, err := assembleHTTP(st.life, st.mux, st.rt, st.c)
			requireStartupFailure(t, err, 2, tc.message)
		})
	}
}

func TestProjectIDEAssemblyIgnoresLegacyConsoleOverride(t *testing.T) {
	setSmokeEnvironment(t)
	st := smokeWorkforce(t)
	settings := st.rt.foundation.stores.webhookConfig
	current, err := settings.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = settings.Save(t.Context(), current.PublicBaseURL, "https://console.example.test", current.Revision); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_PUBLIC_BASE_URL", "https://outdated.example.test/invalid-path")
	ide, err := registerProjectIDE(st.life, st.mux, st.rt.foundation, st.rt.execution, st.c)
	if err != nil || ide == nil {
		t.Fatalf("project IDE must use managed Console settings: ide=%v err=%v", ide, err)
	}
}

func TestStartServingReportsListenFailures(t *testing.T) {
	st := assembleSmokeStack(t)
	st.rt.foundation.opts.GitProxyAddress = "127.0.0.1:-1"
	_, err := startServing(st.life, st.rt.foundation, st.rt.execution, st.c, st.h.servers)
	requireStartupFailure(t, err, 2, "listen for internal session capabilities")
	if st.h.servers.gitProxy != nil {
		t.Fatalf("git proxy = %+v after the listen failure", st.h.servers.gitProxy)
	}
	st.life.Close()

	st = assembleSmokeStack(t)
	st.rt.foundation.stores.projectMemoryRuntime.server.Addr = "127.0.0.1:-1"
	_, err = startServing(st.life, st.rt.foundation, st.rt.execution, st.c, st.h.servers)
	requireStartupFailure(t, err, 2, "listen for project memory")
	if st.h.servers.gitProxy == nil {
		t.Fatal("git proxy did not start before the project memory failure")
	}
	if err = st.h.servers.gitProxy.Close(); err != nil {
		t.Fatal(err)
	}
}
