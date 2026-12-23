package groupchat

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInvocationAtomicLogReferenceAndCrashLeaseRecovery(t *testing.T) {
	s, b, p, g := serviceFixture(t)
	channel := Channel{Provider: "slack", InstallationID: "verified-installation", ExternalGroupID: "channel"}
	if err := s.BindChannel(t.Context(), p, g.ID, channel); err != nil {
		t.Fatal(err)
	}
	ordinary := IngressRequest{Channel: channel, ExternalMessageID: "ordinary", Text: "普通讨论不应创建工作"}
	if _, err := s.Ingress(t.Context(), p, ordinary); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_invocations`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("ordinary created job %d %v", count, err)
	}
	source := &InvocationSource{Provider: "slack", InstallationID: channel.InstallationID, TenantID: "team", ExternalGroupID: "channel", ExternalMessageID: "directed", SenderID: "external-human"}
	request := IngressRequest{Channel: channel, ExternalMessageID: "directed", Text: "共享正文不复制进执行队列", TargetActorID: "personal-employee", Invocation: source}
	invalid := *source
	invalid.SenderID = ""
	request.Invocation = &invalid
	if _, err := s.Ingress(t.Context(), p, request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid metadata accepted %v", err)
	}
	var events int
	if err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_events`).Scan(&events); err != nil || events != 1 {
		t.Fatalf("queue failure left orphan log events=%d %v", events, err)
	}
	request.Invocation = source
	first, err := s.Ingress(t.Context(), p, request)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if again, err := s.Ingress(t.Context(), p, request); err != nil || again.Event.MessageID != first.Event.MessageID {
			t.Fatalf("duplicate log %+v %v", again, err)
		}
	}
	var metadata string
	if err = s.db.QueryRow(t.Context(), `SELECT source::text FROM fusion_group_invocations`).Scan(&metadata); err != nil || strings.Contains(metadata, request.Text) {
		t.Fatalf("queue copied body %q %v", metadata, err)
	}
	if err = Migrate(t.Context(), s.db); err != nil {
		t.Fatalf("migration not idempotent %v", err)
	}
	// 新Service没有进程内历史，仍能恢复原持久任务。
	recovered, err := Open(s.db, b)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var claimed []Invocation
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job, ok, e := recovered.ClaimInvocation(t.Context(), "slack", channel.InstallationID, time.Minute)
			if e != nil {
				t.Error(e)
			}
			if ok {
				mu.Lock()
				claimed = append(claimed, job)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(claimed) != 1 {
		t.Fatalf("concurrent claims=%d", len(claimed))
	}
	old := claimed[0]
	if old.MessageID != first.Event.MessageID || old.EmployeeID != "personal-employee" || old.Seq != first.Event.Seq || old.OwnerID != p.SubjectID {
		t.Fatalf("queue changed original reference %+v", old)
	}
	if err = recovered.FreezeInvocationSnapshot(t.Context(), old, "snapshot"); err != nil {
		t.Fatal(err)
	}
	if err = recovered.FreezeInvocationSnapshot(t.Context(), old, "another"); !errors.Is(err, ErrConflict) {
		t.Fatalf("snapshot changed after freeze %v", err)
	}
	if _, err = s.db.Exec(t.Context(), `UPDATE fusion_group_invocations SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, old.ID); err != nil {
		t.Fatal(err)
	}
	next, ok, err := recovered.ClaimInvocation(t.Context(), "slack", channel.InstallationID, time.Minute)
	if err != nil || !ok || next.Token == old.Token || next.SnapshotID != "snapshot" || next.ID != old.ID {
		t.Fatalf("crash recovery %+v %v", next, err)
	}
	if err = recovered.ValidateInvocation(t.Context(), old); !errors.Is(err, ErrConflict) {
		t.Fatalf("old claim authority retained %v", err)
	}
	if err = recovered.FinishInvocation(t.Context(), old, "succeeded", "", 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale completion accepted %v", err)
	}
	if err = recovered.FinishInvocation(t.Context(), next, "succeeded", "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Ingress(t.Context(), p, request); err != nil {
		t.Fatal(err)
	}
	if _, ok, err = recovered.ClaimInvocation(t.Context(), "slack", channel.InstallationID, time.Minute); err != nil || ok {
		t.Fatalf("duplicate callback resurrected completed job %v %v", ok, err)
	}
}
