package safehttp

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func FuzzCloneWithTimeoutAndHeaders(f *testing.F) {
	f.Add(int64(-5), int64(-1), int64(5000), true, true)
	f.Add(int64(45000), int64(45000), int64(15000), false, false)
	f.Add(int64(0), int64(0), int64(0), false, true)

	f.Fuzz(func(t *testing.T, baseMs, hdrMs, clampMs int64, noRedirect, nilSource bool) {
		clampTimeout := time.Duration(clampMs%120000) * time.Millisecond
		var source *http.Client
		if !nilSource {
			baseTimeout := time.Duration(baseMs%120000) * time.Millisecond
			hdrTimeout := time.Duration(hdrMs%120000) * time.Millisecond
			source = NewWithHeaderTimeout(baseTimeout, hdrTimeout, !noRedirect)
			if source.Timeout <= 0 || source.Transport == nil {
				t.Fatalf("invalid client from NewWithHeaderTimeout: %+v", source)
			}
		}
		cloned := CloneWithTimeout(source, clampTimeout, noRedirect)
		if cloned == nil || cloned.Timeout <= 0 || cloned.Transport == nil {
			t.Fatalf("invalid cloned client: %+v", cloned)
		}
		expectedMax := clampTimeout
		if expectedMax <= 0 {
			expectedMax = DefaultTimeout
		}
		if cloned.Timeout > expectedMax {
			t.Fatalf("cloned timeout %v exceeds clamp %v", cloned.Timeout, expectedMax)
		}
		if noRedirect {
			req, _ := http.NewRequest(http.MethodGet, "https://example.invalid", nil)
			if cloned.CheckRedirect == nil || !errors.Is(cloned.CheckRedirect(req, []*http.Request{req}), http.ErrUseLastResponse) {
				t.Fatalf("expected ErrUseLastResponse when noRedirect=true")
			}
		}
		direct := NewDirect(clampTimeout)
		if direct == nil || direct.Timeout <= 0 || direct.CheckRedirect == nil {
			t.Fatalf("invalid NewDirect client: %+v", direct)
		}
		unixClient := NewUnix("/tmp/nonexistent.sock", clampTimeout)
		if unixClient == nil || unixClient.Timeout <= 0 || unixClient.Transport == nil {
			t.Fatalf("invalid NewUnix client: %+v", unixClient)
		}
	})
}
