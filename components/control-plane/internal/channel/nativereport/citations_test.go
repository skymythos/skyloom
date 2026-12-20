package nativereport

import (
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"strings"
	"testing"
)

func TestCitationsOnlyPublishActualLocationsOfFrozenMaterials(t *testing.T) {
	input := gc.MaterialInput{Materials: []gc.Material{{Attachment: gc.Attachment{ID: "file-1", Name: "方案.pdf"}, State: "ready", SourceURL: "https://applink.larksuite.com/client/message/open?message_id=om-one", Sections: []gc.MaterialSection{{Location: "PDF 第 2 页", Text: "1200 USD"}}}}}
	ref := gc.MaterialCitation{ID: "C1", MaterialID: "file-1", Location: "PDF 第 2 页"}
	body, err := RenderCitations("价格为 1200 USD [[C1]]", []gc.MaterialCitation{ref}, input)
	if err != nil || strings.Contains(body, "[[") || !strings.Contains(body, "[C1](https://applink.larksuite.com/") || !strings.Contains(body, "PDF 第 2 页") {
		t.Fatal(body, err)
	}
	for _, bad := range []gc.MaterialCitation{{ID: "C1", MaterialID: "other-version", Location: "PDF 第 2 页"}, {ID: "C1", MaterialID: "file-1", Location: "PDF 第 200 页"}, {ID: "malicious](link)", MaterialID: "file-1", Location: "PDF 第 2 页"}} {
		if _, err = RenderCitations("价格 [[C1]]", []gc.MaterialCitation{bad}, input); !errors.Is(err, ErrInvalid) {
			t.Fatal("invented reference accepted", err)
		}
	}
	if _, err = RenderCitations("价格无引用", nil, input); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = RenderCitations("价格 [[unknown]]", []gc.MaterialCitation{ref}, input); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	input.Materials[0].State = "failed"
	if _, err = RenderCitations("价格 [[C1]]", []gc.MaterialCitation{ref}, input); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestCitationsRejectAmbiguousMarkersAndMissingProviderLinks(t *testing.T) {
	input := gc.MaterialInput{Materials: []gc.Material{{Attachment: gc.Attachment{ID: "file", Name: "方案.pdf"}, State: "partial", SourceURL: "https://applink.larksuite.com/client/message/open?message_id=om", Sections: []gc.MaterialSection{{Location: "PDF 第 1 页", Text: "fact"}}}}}
	ref := gc.MaterialCitation{ID: "C1", MaterialID: "file", Location: "PDF 第 1 页"}
	for _, tc := range []struct {
		body string
		refs []gc.MaterialCitation
	}{
		{"fact [[C1]]", []gc.MaterialCitation{ref, ref}},
		{"fact without marker", []gc.MaterialCitation{ref}},
		{"fact [[C1]] [[not closed", []gc.MaterialCitation{ref}},
		{"fact [[C1]]", make([]gc.MaterialCitation, 201)},
		{"fact [[unlisted]]", nil},
	} {
		if _, err := RenderCitations(tc.body, tc.refs, input); !errors.Is(err, ErrInvalid) {
			t.Fatal(tc.body, err)
		}
	}
	input.Materials[0].SourceURL = ""
	if _, err := RenderCitations("fact [[C1]]", []gc.MaterialCitation{ref}, input); !errors.Is(err, ErrPermission) {
		t.Fatal("source link invented", err)
	}
	if body, err := RenderCitations("附件无法解析，未据其得出结论", nil, gc.MaterialInput{}); err != nil || body == "" {
		t.Fatal(body, err)
	}
}
