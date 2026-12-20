package safehttp

import (
	"net/http"
	"testing"
	"time"
)

func FuzzClientConstructorsBounds(f *testing.F) {
	f.Add(int64(0), int64(0), false)
	f.Add(int64(-100), int64(5*time.Second), true)
	f.Add(int64(90*time.Second), int64(0), true)
	f.Fuzz(func(t *testing.T, timeoutNs, headerNs int64, noRedirect bool) {
		timeout := time.Duration(timeoutNs)
		header := time.Duration(headerNs)

		for _, client := range []*http.Client{
			New(timeout),
			NewWithHeaderTimeout(timeout, header, noRedirect),
			NewDirect(timeout),
			CloneWithTimeout(nil, timeout, noRedirect),
		} {
			if client == nil || client.Timeout <= 0 || client.Transport == nil {
				t.Fatalf("client missing bounded timeout or transport: %+v", client)
			}
			if tr, ok := client.Transport.(*http.Transport); ok && tr.ResponseHeaderTimeout <= 0 {
				t.Fatalf("transport missing ResponseHeaderTimeout: %v", tr.ResponseHeaderTimeout)
			}
		}
	})
}
