package remotetask

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestCloneDNSOverHTTPSResolvesAAndAAAA(t *testing.T) {
	server := newCloneDoHTestServer(t, func(query dnsmessage.Message) dnsmessage.Message {
		return cloneDoHResponse(query, dnsmessage.RCodeSuccess,
			dnsmessage.Resource{Header: dnsResourceHeader(query), Body: &dnsmessage.AResource{A: [4]byte{20, 27, 177, 113}}},
			dnsmessage.Resource{Header: dnsResourceHeader(query), Body: &dnsmessage.AAAAResource{AAAA: [16]byte{0x26, 0x06, 0x47, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}}},
		)
	})
	defer server.Close()

	resolve, err := newCloneDoHTestResolver(server)
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := resolve(t.Context(), "github.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(addresses) != 2 || !addresses[0].Equal(net.IP{20, 27, 177, 113}) || !addresses[1].Equal(net.ParseIP("2606:4700::1")) {
		t.Fatalf("addresses = %v", addresses)
	}
}

func TestCloneDNSOverHTTPSFollowsBoundedCaseInsensitiveCNAMEChain(t *testing.T) {
	alias := dnsmessage.MustNewName("GitHub-Edge.Example.")
	server := newCloneDoHTestServer(t, func(query dnsmessage.Message) dnsmessage.Message {
		answers := []dnsmessage.Resource{{Header: dnsResourceHeader(query), Body: &dnsmessage.CNAMEResource{CNAME: alias}}}
		if query.Questions[0].Type == dnsmessage.TypeA {
			answers = append(answers, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: alias, Class: dnsmessage.ClassINET, TTL: 60}, Body: &dnsmessage.AResource{A: [4]byte{20, 27, 177, 113}}})
		}
		return cloneDoHResponse(query, dnsmessage.RCodeSuccess, answers...)
	})
	defer server.Close()
	resolve, err := newCloneDoHTestResolver(server)
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := resolve(t.Context(), "GITHUB.COM")
	if err != nil || len(addresses) != 1 || !addresses[0].Equal(net.IP{20, 27, 177, 113}) {
		t.Fatalf("CNAME resolution = %v, %v", addresses, err)
	}
}

func TestCloneDNSOverHTTPSRejectsBadResponsesAndRedirects(t *testing.T) {
	t.Run("DNS error", func(t *testing.T) {
		server := newCloneDoHTestServer(t, func(query dnsmessage.Message) dnsmessage.Message {
			return cloneDoHResponse(query, dnsmessage.RCodeNameError)
		})
		defer server.Close()
		resolve, err := newCloneDoHTestResolver(server)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = resolve(t.Context(), "github.com"); err == nil {
			t.Fatal("DNS error response resolved")
		}
	})
	t.Run("HTTP error", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			http.Error(writer, "unavailable", http.StatusServiceUnavailable)
		}))
		defer server.Close()
		resolve, err := newCloneDoHTestResolver(server)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = resolve(t.Context(), "github.com"); err == nil {
			t.Fatal("HTTP error response resolved")
		}
	})
	t.Run("redirect", func(t *testing.T) {
		redirected := 0
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.URL.Path == "/other" {
				redirected++
			}
			http.Redirect(writer, request, "/other", http.StatusFound)
		}))
		defer server.Close()
		resolve, err := newCloneDoHTestResolver(server)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = resolve(t.Context(), "github.com"); err == nil {
			t.Fatal("redirect response resolved")
		}
		if redirected != 0 {
			t.Fatal("DoH client followed a redirect")
		}
	})
	t.Run("oversize", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.Header().Set("Content-Type", "application/dns-message")
			_, _ = writer.Write(make([]byte, cloneDoHResponseLimit+1))
		}))
		defer server.Close()
		resolve, err := newCloneDoHTestResolver(server)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = resolve(t.Context(), "github.com"); err == nil {
			t.Fatal("oversized response resolved")
		}
	})
	t.Run("wrong DNS question", func(t *testing.T) {
		server := newCloneDoHTestServer(t, func(query dnsmessage.Message) dnsmessage.Message {
			response := cloneDoHResponse(query, dnsmessage.RCodeSuccess)
			response.Questions[0].Name = dnsmessage.MustNewName("attacker.example.")
			return response
		})
		defer server.Close()
		resolve, err := newCloneDoHTestResolver(server)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = resolve(t.Context(), "github.com"); err == nil {
			t.Fatal("wrong question response resolved")
		}
	})
	t.Run("wrong DNS ID", func(t *testing.T) {
		server := newCloneDoHTestServer(t, func(query dnsmessage.Message) dnsmessage.Message {
			response := cloneDoHResponse(query, dnsmessage.RCodeSuccess)
			response.ID++
			return response
		})
		defer server.Close()
		resolve, err := newCloneDoHTestResolver(server)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = resolve(t.Context(), "github.com"); err == nil {
			t.Fatal("wrong ID response resolved")
		}
	})
	t.Run("untrusted TLS", func(t *testing.T) {
		server := newCloneDoHTestServer(t, func(query dnsmessage.Message) dnsmessage.Message {
			return cloneDoHResponse(query, dnsmessage.RCodeSuccess)
		})
		defer server.Close()
		resolve, err := newCloneDNSOverHTTPSResolver(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = resolve(t.Context(), "github.com"); err == nil {
			t.Fatal("untrusted TLS endpoint resolved")
		}
	})
}

func TestCloneDNSOverHTTPSHonorsContextCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		close(started)
		select {
		case <-request.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	resolve, err := newCloneDoHTestResolver(server)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, resolveErr := resolve(ctx, "github.com"); done <- resolveErr }()
	<-started
	cancel()
	select {
	case err = <-done:
		if err == nil {
			t.Fatal("cancelled request resolved")
		}
	case <-time.After(time.Second):
		t.Fatal("resolver ignored context cancellation")
	}
}

func TestConversationCloneDoHResolverRejectsFakeIP(t *testing.T) {
	server := newCloneDoHTestServer(t, func(query dnsmessage.Message) dnsmessage.Message {
		return cloneDoHResponse(query, dnsmessage.RCodeSuccess, dnsmessage.Resource{Header: dnsResourceHeader(query), Body: &dnsmessage.AResource{A: [4]byte{198, 18, 0, 234}}})
	})
	defer server.Close()
	resolve, err := newCloneDoHTestResolver(server)
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{gitProxyAddress: "control-plane:8082", now: time.Now, cloneLeases: make(map[[32]byte]*conversationCloneEgressLease), cloneResolveIPs: resolve}
	remote, _ := url.Parse("https://github.com/example/repo.git")
	if _, err = manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 1, remote); err == nil {
		t.Fatal("Fake-IP received an egress lease")
	}
}

func TestConversationCloneDoHResolverRejectsMixedPublicAndPrivateAnswers(t *testing.T) {
	server := newCloneDoHTestServer(t, func(query dnsmessage.Message) dnsmessage.Message {
		return cloneDoHResponse(query, dnsmessage.RCodeSuccess,
			dnsmessage.Resource{Header: dnsResourceHeader(query), Body: &dnsmessage.AResource{A: [4]byte{20, 27, 177, 113}}},
			dnsmessage.Resource{Header: dnsResourceHeader(query), Body: &dnsmessage.AResource{A: [4]byte{198, 18, 0, 234}}},
		)
	})
	defer server.Close()
	resolve, err := newCloneDoHTestResolver(server)
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{gitProxyAddress: "control-plane:8082", now: time.Now, cloneLeases: make(map[[32]byte]*conversationCloneEgressLease), cloneResolveIPs: resolve}
	remote, _ := url.Parse("https://github.com/example/repo.git")
	if _, err = manager.IssueConversationCloneEgress(t.Context(), "owner", "sandbox", 1, remote); err == nil {
		t.Fatal("mixed public and Fake-IP answers received an egress lease")
	}
}

func TestCloneDNSOverHTTPSValidatesEndpoint(t *testing.T) {
	for _, endpoint := range []string{"http://resolver.example/dns-query", "https:///dns-query", "https://user:secret@resolver.example/dns-query", "https://resolver.example/dns-query?token=secret", "https://resolver.example/dns-query#fragment"} {
		if _, err := newCloneDNSOverHTTPSResolver(endpoint); err == nil {
			t.Fatalf("unsafe endpoint accepted: %q", endpoint)
		}
	}
}

func TestCloneDNSOverHTTPSReturnsLiteralIPWithoutQuery(t *testing.T) {
	resolve, err := newCloneDNSOverHTTPSResolver("https://resolver.example/dns-query")
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := resolve(t.Context(), "198.18.0.234")
	if err != nil || len(addresses) != 1 || !addresses[0].Equal(net.ParseIP("198.18.0.234")) {
		t.Fatalf("literal resolution = %v, %v", addresses, err)
	}
}

func newCloneDoHTestServer(t *testing.T, respond func(dnsmessage.Message) dnsmessage.Message) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.Header.Get("Content-Type") != "application/dns-message" || request.Header.Get("Accept") != "application/dns-message" {
			http.Error(writer, "invalid DoH request", http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			http.Error(writer, "read request", http.StatusBadRequest)
			return
		}
		var query dnsmessage.Message
		if err = query.Unpack(body); err != nil {
			http.Error(writer, "unpack request", http.StatusBadRequest)
			return
		}
		message := respond(query)
		response, err := message.Pack()
		if err != nil {
			http.Error(writer, "pack response", http.StatusInternalServerError)
			return
		}
		writer.Header().Set("Content-Type", "application/dns-message")
		_, _ = writer.Write(response)
	}))
}

func newCloneDoHTestResolver(server *httptest.Server) (func(context.Context, string) ([]net.IP, error), error) {
	transport, ok := server.Client().Transport.(*http.Transport)
	if !ok {
		return nil, io.ErrUnexpectedEOF
	}
	return newCloneDNSOverHTTPSResolverWithTransport(server.URL, transport)
}

func cloneDoHResponse(query dnsmessage.Message, rcode dnsmessage.RCode, answers ...dnsmessage.Resource) dnsmessage.Message {
	return dnsmessage.Message{Header: dnsmessage.Header{ID: query.ID, Response: true, RecursionAvailable: true, RCode: rcode}, Questions: query.Questions, Answers: answers}
}

func dnsResourceHeader(query dnsmessage.Message) dnsmessage.ResourceHeader {
	return dnsmessage.ResourceHeader{Name: query.Questions[0].Name, Class: dnsmessage.ClassINET, TTL: 60}
}

func TestCloneDoHCNAMEChainRejectsCyclesAndExcessHops(t *testing.T) {
	name := dnsmessage.MustNewName("git.example.")
	var answers []dnsmessage.Resource
	previous := name
	for index := 0; index < 9; index++ {
		next := dnsmessage.MustNewName(fmt.Sprintf("alias%d.example.", index))
		answers = append(answers, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: previous, Class: dnsmessage.ClassINET}, Body: &dnsmessage.CNAMEResource{CNAME: next}})
		previous = next
	}
	if result := cloneDoHCNAMEChain(answers, name); len(result) != 0 {
		t.Fatal("accepted more than eight CNAME hops")
	}
	if result := cloneDoHCNAMEChain(answers[:8], name); !result["alias7.example"] || len(result) != 1 {
		t.Fatal("did not limit addresses to terminal CNAME")
	}
	answers[0].Body = &dnsmessage.CNAMEResource{CNAME: name}
	if result := cloneDoHCNAMEChain(answers, name); len(result) != 0 {
		t.Fatal("accepted CNAME cycle")
	}
}
