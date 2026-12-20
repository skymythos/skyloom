package nativereport

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestSameWorkFreezesMaterialInputPerRequirementAndReportVersion(t *testing.T) {
	f := newReportFixture(t)
	m1 := &gc.MaterialSummary{InputID: "input-v1", Digest: "digest-v1", Total: 2, Ready: 1, Partial: 1, Sources: []gc.MaterialSource{{ID: "file-1", Name: "报价.xlsx", MessageID: "om-unbound", State: "ready", SectionCount: 2, Locations: []string{"报价!B1", "报价!C1"}}, {ID: "file-2", Name: "截图.png", MessageID: "om-image", State: "partial", FailureCode: "content_partially_extracted"}}}
	if err := f.store.BindMaterials(t.Context(), f.scope, m1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.BindMaterials(t.Context(), f.scope, m1); err != nil {
		t.Fatal("replay", err)
	}
	m2 := *m1
	m2.InputID = "input-v2"
	m2.Digest = "digest-v2"
	if err := f.store.BindMaterials(t.Context(), f.scope, &m2); err != nil || m2.Revision != 2 {
		t.Fatal("material version was coupled to requirement", err)
	}
	if err := f.store.BindMaterials(t.Context(), f.scope, m1); err != nil {
		t.Fatal(err)
	}
	f.input.Materials = m1
	f.scope.MaterialInputID = m1.InputID
	f.scope.MaterialDigest = m1.Digest
	v1, err := f.service.Publish(t.Context(), f.scope, f.input)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := f.service.Bodies.Get(t.Context(), v1.BodyKey, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "报价!B1") || !strings.Contains(string(raw), "图片 OCR 不代表图形理解") || v1.Materials.InputID != m1.InputID {
		t.Fatalf("%+v %s", v1, raw)
	}
	if _, err = f.store.Pool.Exec(t.Context(), `UPDATE collaboration_roots SET requirement_revision=2 WHERE id=$1`, f.scope.RootID); err != nil {
		t.Fatal(err)
	}
	f.scope.RequirementRevision = 2
	f.scope.MaterialInputID = m2.InputID
	f.scope.MaterialDigest = m2.Digest
	if err = f.store.BindMaterials(t.Context(), f.scope, &m2); err != nil {
		t.Fatal(err)
	}
	f.input.CommandID = "report-v2"
	f.input.Materials = &m2
	v2, err := f.service.Publish(t.Context(), f.scope, f.input)
	if err != nil || v2.Number != 2 || v2.Materials.InputID != m2.InputID {
		t.Fatalf("%+v %v", v2, err)
	}
	old, err := f.store.Get(t.Context(), v1.ID)
	if err != nil || old.Materials.InputID != m1.InputID {
		t.Fatalf("%+v %v", old, err)
	}
	w, err := f.store.GetWork(t.Context(), f.scope.RootID)
	if err != nil || w.Materials.InputID != m2.InputID || w.Report.Materials.InputID != m2.InputID {
		t.Fatalf("%+v %v", w, err)
	}
	page, err := f.store.List(t.Context(), "owner", ListQuery{WorkspaceID: "ws", Page: 1, Size: 10})
	if err != nil || page.Works[0].Materials.Digest != m2.Digest {
		t.Fatalf("%+v %v", page, err)
	}
	encoded, _ := json.Marshal(old)
	if strings.Contains(string(encoded), "runtimePath") || strings.Contains(string(encoded), "ResourceKey") {
		t.Fatalf("private material leaked: %s", encoded)
	}
	foreign := f.scope
	foreign.OwnerID = "foreign"
	if err = f.store.BindMaterials(t.Context(), foreign, &m2); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}
