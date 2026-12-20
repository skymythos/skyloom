package executionenvironmenthttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMiddlewareRejectsMachineWithoutCallingCloud(t *testing.T) {
	for _, input := range []struct{ path, header string }{
		{"/api/v1/chat/events?machineId=machine-a", ""},
		{"/api/v1/chat/events", "machine-a"},
		{"/api/v1/chat/send", "machine-a"},
		{"/api/v1/chat/send", "machine-a/escape"},
	} {
		t.Run(input.path+input.header, func(t *testing.T) {
			handler := Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("disabled machine request reached cloud handler") }))
			request := httptest.NewRequest(http.MethodGet, input.path, nil)
			request.Header.Set("X-Fusion-Machine-ID", input.header)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusGone {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestMiddlewareAllowsCloud(t *testing.T) {
	handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/chat/events", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("status=%d", response.Code)
	}
}
