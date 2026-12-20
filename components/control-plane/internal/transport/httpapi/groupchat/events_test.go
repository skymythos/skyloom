package groupchathttp

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/sse"
)

type groupEventsFixture struct {
	group domain.Group
	reads int
	err   error
}

func (f *groupEventsFixture) GetTopic(context.Context, iam.Principal, string, string) (domain.Group, error) {
	f.reads++
	g := f.group
	g.CommittedSeq++
	return g, f.err
}

func TestGroupStreamReauthorizesBeforeEveryHintAndStopsOnRevocation(t *testing.T) {
	f := &groupEventsFixture{group: domain.Group{ID: "group", TopicID: "topic", Generation: "generation", CommittedSeq: 2, AudienceRevision: 1, ProjectionScope: "scoped"}}
	ticks := make(chan time.Time, 2)
	ticks <- time.Time{}
	ticks <- time.Time{}
	close(ticks)
	checks := 0
	resolve := func(context.Context, string) (iam.Principal, error) {
		checks++
		if checks == 2 {
			return iam.Principal{}, domain.ErrForbidden
		}
		return iam.Principal{SubjectID: "owner", Status: iam.UserActive}, nil
	}
	w := httptest.NewRecorder()
	streamGroupChanges(t.Context(), sse.Begin(w), f, resolve, "owner", f.group, ticks)
	body := w.Body.String()
	if f.reads != 1 || strings.Count(body, "event: group.context.available") != 2 || !strings.Contains(body, "group.access.revoked") || !strings.Contains(body, `"committedSeq":3`) {
		t.Fatalf("reads=%d stream=%s", f.reads, body)
	}
	if w.Header().Get("Content-Type") != "text/event-stream" || strings.Contains(body, "messageText") {
		t.Fatalf("invalid stream %s", body)
	}
}

func TestGroupStreamDependencyFailureInvalidatesRatherThanRepeatingOldAuthority(t *testing.T) {
	f := &groupEventsFixture{group: domain.Group{ID: "g", TopicID: "t"}, err: errors.New("database unavailable")}
	ticks := make(chan time.Time, 1)
	ticks <- time.Time{}
	close(ticks)
	w := httptest.NewRecorder()
	streamGroupChanges(t.Context(), sse.Begin(w), f, func(context.Context, string) (iam.Principal, error) {
		return iam.Principal{SubjectID: "u", Status: iam.UserActive}, nil
	}, "u", f.group, ticks)
	if !strings.Contains(w.Body.String(), "groupchat.unavailable") || strings.Count(w.Body.String(), "group.context.available") != 1 {
		t.Fatal(w.Body.String())
	}
}
