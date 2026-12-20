package agentsservice

import (
	"context"
	"errors"
	"testing"
)

// 真实数据库保存最新指纹，并按工作区和 Connector 隔离验证证据。
func TestPostgresConnectorEventVerificationIsolationAndRotation(t *testing.T) {
	q, _ := flowTriggerFixture(t)
	ctx := t.Context()
	for _, fingerprint := range []string{"old-fingerprint", "current-fingerprint"} {
		if err := q.RecordConnectorEventVerification(ctx, "w", "github-com", "github", fingerprint); err != nil {
			t.Fatal(err)
		}
	}
	value, found, err := q.ConnectorEventVerification(ctx, "w", "github-com")
	if err != nil || !found || value.Provider != "github" || value.SecretFingerprint != "current-fingerprint" || value.VerifiedAt.IsZero() {
		t.Fatalf("verification = %#v, found = %v, err = %v", value, found, err)
	}
	for _, key := range [][2]string{{"other-workspace", "github-com"}, {"w", "other-connector"}} {
		if _, found, err := q.ConnectorEventVerification(ctx, key[0], key[1]); err != nil || found {
			t.Fatalf("verification leaked to %v: found = %v, err = %v", key, found, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, found, err := q.ConnectorEventVerification(canceled, "w", "github-com"); found || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lookup: found = %v, err = %v", found, err)
	}
	if err := q.RecordConnectorEventVerification(canceled, "w", "github-com", "github", "ignored"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled record = %v", err)
	}
	if err := q.RecordConnectorEventVerification(ctx, "w", "github-com", "", "fingerprint"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing provider = %v", err)
	}
}

// 缺少持久化端口时不得记录或读取成功。
func TestConnectorEventVerificationRequiresDatabase(t *testing.T) {
	for _, q := range []*EventQueue{nil, {}} {
		if err := q.RecordConnectorEventVerification(t.Context(), "w", "github-com", "github", "fingerprint"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("record without database = %v", err)
		}
		if _, found, err := q.ConnectorEventVerification(t.Context(), "w", "github-com"); found || !errors.Is(err, ErrUnavailable) {
			t.Fatalf("lookup without database: found = %v, err = %v", found, err)
		}
	}
}
