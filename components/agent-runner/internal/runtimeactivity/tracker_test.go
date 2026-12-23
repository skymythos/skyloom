package runtimeactivity

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTrackerRecordsActivityTransitionsWithoutReadRenewal(t *testing.T) {
	start := time.Date(2026, 9, 12, 1, 2, 3, 0, time.UTC)
	now := start
	sourceActive := false
	tracker := New(func() (bool, error) { return sourceActive, nil })
	tracker.now, tracker.last = func() time.Time { return now }, start
	active, last, err := tracker.Snapshot()
	if err != nil || active || !last.Equal(start) {
		t.Fatalf("initial snapshot = %v %v %v", active, last, err)
	}
	now = now.Add(time.Minute)
	_, unchanged, _ := tracker.Snapshot()
	if !unchanged.Equal(start) {
		t.Fatalf("read renewed activity: %v", unchanged)
	}
	sourceActive = true
	active, began, _ := tracker.Snapshot()
	if !active || !began.Equal(now) {
		t.Fatalf("active transition = %v %v", active, began)
	}
	now = now.Add(time.Minute)
	sourceActive = false
	active, completed, _ := tracker.Snapshot()
	if active || !completed.Equal(now) {
		t.Fatalf("completion transition = %v %v", active, completed)
	}
	now = now.Add(time.Minute)
	_, unchanged, _ = tracker.Snapshot()
	if !unchanged.Equal(completed) {
		t.Fatalf("idle polling renewed activity: %v", unchanged)
	}
}

func TestTrackerTracksLongOperationUntilCompletion(t *testing.T) {
	tracker := New()
	done := tracker.Begin()
	active, _, err := tracker.Snapshot()
	if err != nil || !active {
		t.Fatalf("running operation was not active: %v %v", active, err)
	}
	done()
	active, _, err = tracker.Snapshot()
	if err != nil || active {
		t.Fatalf("completed operation remained active: %v %v", active, err)
	}
}

func TestHandlerChecksOwnerGenerationAndFailsClosed(t *testing.T) {
	tracker := New(func() (bool, error) { return false, errors.New("missing observation") })
	handler := Handler("owner-1", 7, tracker)
	request := httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil)
	request.Header.Set("X-Forwarded-User", "owner-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "6")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("wrong generation status = %d", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil)
	request.Header.Set("X-Forwarded-User", "owner-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), `"active":false`) {
		t.Fatalf("unavailable response = %d %q", response.Code, response.Body.String())
	}
}

func TestHandlerReturnsActiveJSON(t *testing.T) {
	tracker := New(func() (bool, error) { return true, nil })
	handler := Handler("owner-1", 7, tracker)
	request := httptest.NewRequest(http.MethodGet, "/internal/v1/runtime-activity", nil)
	request.Header.Set("X-Forwarded-User", "owner-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"active":true`) || !strings.Contains(response.Body.String(), `"lastActivityAt":"`) {
		t.Fatalf("response = %d %q", response.Code, response.Body.String())
	}
}
