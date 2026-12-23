package nativereport

import (
	"context"
	"errors"
	"testing"
)

type faultyBodies struct {
	Bodies
	putErr, getErr error
	corrupt        bool
}

func (b faultyBodies) Put(ctx context.Context, key string, body []byte, mime string) (string, error) {
	if b.putErr != nil {
		return "", b.putErr
	}
	return b.Bodies.Put(ctx, key, body, mime)
}
func (b faultyBodies) Get(ctx context.Context, key string, max int64) ([]byte, error) {
	if b.getErr != nil {
		return nil, b.getErr
	}
	body, err := b.Bodies.Get(ctx, key, max)
	if b.corrupt {
		body = []byte("tampered source")
	}
	return body, err
}

func TestSourceStorageFailureOrTamperingNeverCreatesNativeDocument(t *testing.T) {
	for _, mode := range []string{"write-offline", "read-offline", "corrupt", "invalid-provider"} {
		t.Run(mode, func(t *testing.T) {
			f := newReportFixture(t)
			fault := faultyBodies{Bodies: f.service.Bodies}
			switch mode {
			case "write-offline":
				fault.putErr = errors.New("storage unavailable")
			case "read-offline":
				fault.getErr = errors.New("storage unavailable")
			case "corrupt":
				fault.corrupt = true
			case "invalid-provider":
				f.scope.Provider = "unsupported"
			}
			f.service.Bodies = fault
			if _, err := f.service.Publish(t.Context(), f.scope, f.input); err == nil {
				t.Fatal("invalid source accepted")
			}
			if f.native.creates != 0 {
				t.Fatal("unverified source became a native document")
			}
		})
	}
}

func TestConnectionAndQueueFailureRetainSameVersionForDeliveryRetry(t *testing.T) {
	f := newReportFixture(t)
	connect := f.service.Connect
	f.service.Connect = func(context.Context, Scope, Connection) (Native, error) { return nil, ErrCapabilities }
	v, err := f.service.Publish(t.Context(), f.scope, f.input)
	if !errors.Is(err, ErrCapabilities) || v.FailureCode != "report.mcp_capabilities_unavailable" || v.State != "generated" {
		t.Fatalf("connection failure=%+v %v", v, err)
	}
	f.service.Connect = connect
	queue := f.service.Queue
	f.service.Queue = func(context.Context, Version) (int64, error) { return 0, errors.New("outbox unavailable") }
	v, err = f.service.Retry(t.Context(), v.ID)
	if err == nil || v.FailureCode != "report.publish_pending" || v.State != "document_created" {
		t.Fatalf("queue failure=%+v %v", v, err)
	}
	f.service.Queue = queue
	v, err = f.service.Retry(t.Context(), v.ID)
	if err != nil || v.State != "queued" || f.native.creates != 1 {
		t.Fatalf("retry regenerated report: %+v %v", v, err)
	}
	if _, err = f.service.Retry(t.Context(), "missing-report"); err == nil {
		t.Fatal("missing version was recreated")
	}
}

func TestStaleRequirementAndInvalidTransitionsCannotAdvanceReport(t *testing.T) {
	f := newReportFixture(t)
	scope := f.scope
	scope.RequirementRevision++
	if _, err := f.service.Publish(t.Context(), scope, f.input); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale requirement published: %v", err)
	}
	if _, err := f.store.Advance(t.Context(), "missing", "generated", "queued", "doc", "https://team.larksuite.com/docx/doc", 1); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := f.store.Advance(t.Context(), "missing", "generated", "creating_unknown", "", "", 0); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err := f.store.Failure(t.Context(), "missing", "untrusted failure text"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := f.store.Title(t.Context(), f.scope.RootID, ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
