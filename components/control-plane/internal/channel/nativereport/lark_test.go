package nativereport

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type regionalCaller string

func (r regionalCaller) Call(context.Context, string, any) (json.RawMessage, error) {
	return []byte(r), nil
}

func TestNativeLarkAndFeishuDocumentsStayInTheOriginalRegion(t *testing.T) {
	for _, tc := range []struct {
		domain, url string
		accepted    bool
	}{
		{"https://open.feishu.cn", "https://team.feishu.cn/docx/x", true},
		{"https://open.larksuite.com", "https://team.larksuite.com/docx/x", true},
		{"https://open.feishu.cn", "https://team.larksuite.com/docx/x", false},
		{"https://open.larksuite.com", "https://team.feishu.cn/docx/x", false},
	} {
		raw, _ := json.Marshal(map[string]any{"result": map[string]any{"job_status": 0, "type": "docx", "token": "x", "url": tc.url}})
		v := Version{Scope: Scope{APIDomain: tc.domain}}
		doc, err := (Lark{Caller: regionalCaller(raw)}).Create(t.Context(), v, "报告")
		if (err == nil) != tc.accepted {
			t.Fatal(tc, doc, err)
		}
	}
}

func TestLarkOnlyAcceptsSuccessfulCanonicalDocxReference(t *testing.T) {
	for _, raw := range []string{`{}`, `{"result":{"job_status":1,"type":"docx","token":"x","url":"https://team.larksuite.com/docx/x"}}`, `{"result":{"job_status":0,"type":"file","token":"x","url":"https://team.larksuite.com/docx/x"}}`, `{"result":{"job_status":0,"type":"docx","token":"x","url":"https://attacker.example/docx/x"}}`, `{"result":{"job_status":0,"type":"docx","token":"x","url":"https://team.larksuite.com/docx/another"}}`} {
		if _, err := larkDocument([]byte(raw)); !errors.Is(err, ErrUnknown) {
			t.Fatalf("accepted unresolved document: %v", err)
		}
	}
}

func TestOversizedReportPreservesSourceWithoutStartingNativeCreation(t *testing.T) {
	f := newReportFixture(t)
	f.input.Markdown = strings.Repeat("<", 40<<10)
	v, err := f.service.Publish(t.Context(), f.scope, f.input)
	if !errors.Is(err, ErrDocumentSize) || v.State != "generated" || f.native.creates != 0 || v.FailureCode != "report.document_payload_too_large" {
		t.Fatalf("oversize=%+v %v", v, err)
	}
	body, err := f.service.Bodies.Get(t.Context(), v.BodyKey, 512<<10)
	if err != nil || string(body) != f.input.Markdown {
		t.Fatal("source was truncated")
	}
}
