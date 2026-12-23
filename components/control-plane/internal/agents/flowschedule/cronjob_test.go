package flowschedule

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dispatchScriptSource is the operator-facing copy the Python renderer reads.
const dispatchScriptSource = "../../../../../deploy/tools/automation/dispatch.py"

// The embedded producer and the one deploy/ ships must be the same bytes: an
// operator rendering a CronJob by hand and the reconciler rendering the same
// schedule must run identical code, or a bug reproduces in only one of them.
func TestEmbeddedDispatchScriptMatchesTheDeployedCopy(t *testing.T) {
	onDisk, err := os.ReadFile(filepath.Clean(dispatchScriptSource))
	if err != nil {
		t.Fatal(err)
	}
	if DispatchScript() != string(onDisk) {
		t.Fatalf("internal/agents/flowschedule/dispatch.py has drifted from %s; copy the file, do not edit one side", dispatchScriptSource)
	}
	// The cluster-internal plain-HTTP exception is load-bearing for the default
	// deployment, where the ingress is a Service name.
	if !strings.Contains(DispatchScript(), "cluster_internal") {
		t.Fatal("the producer no longer implements the cluster-internal HTTP exception")
	}
}

func goldenRequest() RenderRequest {
	return RenderRequest{Target: FlowTarget(reportSchedule()), Namespace: "fusion",
		IngressBaseURL: "http://fusion-control-plane.fusion.svc",
		Secret:         strings.Repeat("a", 64),
		ProducerImage:  "registry.example.com/fusion/control-plane@sha256:" + strings.Repeat("b", 64)}
}

// TestRenderMatchesGolden pins the full manifest. Update the golden file only
// together with a deliberate change to the rendered objects: a silent change
// here rewrites live CronJobs on the next reconcile tick.
func TestRenderMatchesGolden(t *testing.T) {
	objects, err := Render(goldenRequest())
	if err != nil {
		t.Fatal(err)
	}
	// The producer script is asserted separately; keeping it out of the golden
	// file stops every producer edit from rewriting this fixture.
	for _, object := range objects {
		if object["kind"] == "ConfigMap" {
			data := object["data"].(map[string]any)
			if data["dispatch.py"] != DispatchScript() {
				t.Fatal("the ConfigMap does not carry the embedded producer")
			}
			data["dispatch.py"] = "<dispatch.py>"
		}
	}
	rendered, err := json.MarshalIndent(objects, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	rendered = append(rendered, '\n')
	golden := filepath.Join("testdata", "cronjob.json")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err = os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(golden, rendered, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(rendered) != string(want) {
		t.Fatalf("rendered manifest differs from %s:\n%s", golden, rendered)
	}
}

func TestObjectNameIsTheFlowTargetIDAndDNSSafe(t *testing.T) {
	id := FlowTargetID("w", "report")
	name, err := ObjectName(id)
	if err != nil || name != id {
		t.Fatalf("name=%q err=%v", name, err)
	}
	// A CronJob name must leave room for the controller's Job and pod suffixes.
	if len(name) > 52 || !namespacePattern.MatchString(name) {
		t.Fatalf("name=%q", name)
	}
	// 已退役的助手例行任务的 ID 不能再渲染。
	if _, err = ObjectName("acr-8f14e45f-ea8b-4f2c-9a51-0b7c3d2e1a90"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a routine id was accepted: %v", err)
	}
}

func TestRenderRefusesUnsafeInputs(t *testing.T) {
	cases := map[string]func(*RenderRequest){
		"plain HTTP on a public host": func(r *RenderRequest) {
			r.IngressBaseURL = "http://control-plane.example.com"
		},
		"a host that only looks internal": func(r *RenderRequest) {
			r.IngressBaseURL = "http://fusion.svc.example.com"
		},
		"an unpinned producer image": func(r *RenderRequest) {
			r.ProducerImage = "registry.example.com/fusion/control-plane:latest"
		},
		"an invalid namespace":   func(r *RenderRequest) { r.Namespace = "Fusion/Prod" },
		"a short ingress secret": func(r *RenderRequest) { r.Secret = "short" },
		"an unknown timezone":    func(r *RenderRequest) { r.Target.Timezone = "Mars/Olympus" },
		"a named weekday cron":   func(r *RenderRequest) { r.Target.Schedule = "30 9 * * MON" },
		"an id without a DNS label": func(r *RenderRequest) {
			r.Target.ID = FlowTargetPrefix + "__"
		},
	}
	for name, mutate := range cases {
		request := goldenRequest()
		mutate(&request)
		if _, err := Render(request); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: err=%v", name, err)
		}
	}
}

// A paused schedule still renders, suspended: the operator can see the schedule
// in the cluster, and "applied" has one meaning rather than two.
func TestRenderSuspendsAPausedSchedule(t *testing.T) {
	schedule := reportSchedule()
	schedule.Paused = true
	request := goldenRequest()
	request.Target = FlowTarget(schedule)
	objects, err := Render(request)
	if err != nil {
		t.Fatal(err)
	}
	cron := objects[len(objects)-1]
	if cron["kind"] != "CronJob" || cron["spec"].(map[string]any)["suspend"] != true {
		t.Fatalf("cronjob=%#v", cron)
	}
}
