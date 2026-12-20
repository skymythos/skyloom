package agentsservice

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	notifications "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
)

func TestHTTPCallbackReachesReceiver(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, nil)
	var received atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		if r.Method != http.MethodPost || r.URL.RequestURI() != "/callback?token=test" || r.Header.Get("X-Cowork-Signature") == "" {
			t.Error("callback destination or signing changed")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()
	c, err := q.Connections.Resolve(t.Context(), principal(iam.WorkspaceAdmin), "w", binding.ConnectionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.URL = receiver.URL + "/callback?token=test"
	c, err = q.Connections.Save(t.Context(), principal(iam.WorkspaceAdmin), notifications.SaveRequest{Connection: c, ExpectedRevision: c.Revision})
	if err != nil {
		t.Fatal(err)
	}
	binding.ConnectionRevision = c.Revision
	if _, err = q.Accept(t.Context(), notificationFixtureEvent("http-callback", binding)); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	// 仅测试客户端允许本机接收器；生产投递仍使用公网地址策略。
	q.DeliveryClient = receiver.Client()
	if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || len(rows) != 1 || rows[0]["status"] != "delivered" || received.Load() != 1 {
		t.Fatal("HTTP callback was not delivered exactly once", err)
	}
}
