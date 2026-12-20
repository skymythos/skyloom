package agentsandbox

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func TestWorkflowSourceCASResponseLossAndConflictPreserveOneConsumer(t *testing.T) {
	for _, mode := range []string{"loss", "conflict", "conflict burst", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			a, api, handle, record := newWorkflowSource(t)
			var calls atomic.Int32
			api.fail = func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodPatch || !strings.HasSuffix(r.URL.Path, "/"+handle.Properties["sandbox"]) {
					return false
				}
				call := calls.Add(1)
				if mode == "unavailable" {
					http.Error(w, "down", http.StatusInternalServerError)
					return true
				}
				if mode == "conflict burst" && call <= 4 {
					http.Error(w, "controller status update", http.StatusConflict)
					return true
				}
				if call != 1 {
					return false
				}
				if mode == "loss" {
					api.serve(httptest.NewRecorder(), r)
					http.Error(w, "response lost", http.StatusInternalServerError)
				} else {
					http.Error(w, "CAS conflict", http.StatusConflict)
				}
				return true
			}
			err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle))
			if mode == "unavailable" {
				if err == nil {
					t.Fatal("uncommitted consumer published")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			result := readWorkflowResult(t, a, api, record.Binding.Nonce)
			if result.Status != "ready" || result.Binding.PodUID != "workflow-pod-uid" {
				t.Fatal(result)
			}
		})
	}
}

func TestWorkflowSourceCASStopsOnCancellation(t *testing.T) {
	a, api, handle, _ := newWorkflowSource(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	api.fail = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPatch {
			return false
		}
		cancel()
		http.Error(w, "CAS conflict", http.StatusConflict)
		return true
	}
	if err := a.reconcileWorkspaceSource(ctx, handle, sourceReadResource(t, a, handle)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled source CAS: %v", err)
	}
}

func TestWorkflowSourceCASExhaustionDoesNotPublishProof(t *testing.T) {
	a, api, handle, record := newWorkflowSource(t)
	var calls atomic.Int32
	api.fail = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPatch || !strings.HasSuffix(r.URL.Path, "/"+handle.Properties["sandbox"]) {
			return false
		}
		calls.Add(1)
		http.Error(w, "controller status update", http.StatusConflict)
		return true
	}
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err == nil || calls.Load() != 5 {
		t.Fatalf("conflict exhaustion: calls=%d err=%v", calls.Load(), err)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if api.objects[a.coreResourcePath("configmaps", source.ConfigMapPrefix+record.Binding.Nonce[:40])] != nil {
		t.Fatal("uncommitted consumer gained source proof")
	}
}

func TestWorkflowSourcePublicationResponseLossReusesImmutableResult(t *testing.T) {
	a, api, handle, record := newWorkflowSource(t)
	var calls atomic.Int32
	api.fail = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/configmaps") || calls.Add(1) != 1 {
			return false
		}
		api.serve(httptest.NewRecorder(), r)
		http.Error(w, "response lost", http.StatusInternalServerError)
		return true
	}
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err != nil {
		t.Fatal(err)
	}
	if result := readWorkflowResult(t, a, api, record.Binding.Nonce); result.Status != "ready" {
		t.Fatal(result)
	}
}
