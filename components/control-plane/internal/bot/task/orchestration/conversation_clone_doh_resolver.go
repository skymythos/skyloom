package remotetask

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"golang.org/x/net/dns/dnsmessage"
)

const (
	cloneDoHRequestTimeout = 8 * time.Second
	cloneDoHResponseLimit  = 64 << 10
)

// newCloneDNSOverHTTPSResolver creates the optional resolver used only before
// a conversation clone lease is issued. Its client deliberately ignores proxy
// environment variables so a local proxy cannot rewrite the DNS answer.
func newCloneDNSOverHTTPSResolver(endpoint string) (func(context.Context, string) ([]net.IP, error), error) {
	return newCloneDNSOverHTTPSResolverWithTransport(endpoint, nil)
}

func newCloneDNSOverHTTPSResolverWithTransport(endpoint string, transport *http.Transport) (func(context.Context, string) ([]net.IP, error), error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("Git clone DNS-over-HTTPS endpoint must be a credential-free HTTPS URL")
	}
	if transport == nil {
		transport = &http.Transport{}
	} else {
		transport = transport.Clone()
	}
	transport.Proxy = nil
	transport.TLSHandshakeTimeout = cloneDoHRequestTimeout
	transport.ResponseHeaderTimeout = cloneDoHRequestTimeout
	client := safehttp.NewWithTransport(transport, cloneDoHRequestTimeout, true)
	return func(ctx context.Context, host string) ([]net.IP, error) {
		if literal := net.ParseIP(strings.TrimSpace(host)); literal != nil {
			return []net.IP{append(net.IP(nil), literal...)}, nil
		}
		name, nameErr := cloneDNSName(host)
		if nameErr != nil {
			return nil, errors.New("invalid conversation clone egress authority")
		}
		addresses := make([]net.IP, 0, 2)
		for _, queryType := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
			resolved, resolveErr := resolveCloneDNSOverHTTPS(ctx, client, parsed.String(), name, queryType)
			if resolveErr != nil {
				return nil, resolveErr
			}
			addresses = append(addresses, resolved...)
		}
		return addresses, nil
	}, nil
}

func resolveCloneDNSOverHTTPS(ctx context.Context, client *http.Client, endpoint string, name dnsmessage.Name, queryType dnsmessage.Type) ([]net.IP, error) {
	query := dnsmessage.Message{Header: dnsmessage.Header{ID: cloneDoHQueryID(name, queryType), RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: name, Type: queryType, Class: dnsmessage.ClassINET}}}
	body, err := query.Pack()
	if err != nil {
		return nil, fmt.Errorf("pack conversation clone DNS query: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("create conversation clone DNS request")
	}
	request.Header.Set("Accept", "application/dns-message")
	request.Header.Set("Content-Type", "application/dns-message")
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("request conversation clone DNS")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.EqualFold(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]), "application/dns-message") {
		return nil, errors.New("invalid conversation clone DNS response")
	}
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, cloneDoHResponseLimit+1))
	if err != nil || len(responseBody) > cloneDoHResponseLimit {
		return nil, errors.New("read conversation clone DNS response")
	}
	var message dnsmessage.Message
	if err = message.Unpack(responseBody); err != nil || !validCloneDoHResponse(message, query.Header.ID, name, queryType) {
		return nil, errors.New("invalid conversation clone DNS response")
	}
	allowed := cloneDoHCNAMEChain(message.Answers, name)
	addresses := make([]net.IP, 0, len(message.Answers))
	for _, answer := range message.Answers {
		if !allowed[cloneDNSNameString(answer.Header.Name)] || answer.Header.Class != dnsmessage.ClassINET {
			continue
		}
		switch value := answer.Body.(type) {
		case *dnsmessage.AResource:
			if queryType == dnsmessage.TypeA {
				addresses = append(addresses, net.IP(value.A[:]))
			}
		case *dnsmessage.AAAAResource:
			if queryType == dnsmessage.TypeAAAA {
				addresses = append(addresses, net.IP(value.AAAA[:]))
			}
		}
	}
	return addresses, nil
}

func validCloneDoHResponse(message dnsmessage.Message, id uint16, name dnsmessage.Name, queryType dnsmessage.Type) bool {
	return message.Response && !message.Truncated && message.ID == id && message.OpCode == 0 && message.RCode == dnsmessage.RCodeSuccess && len(message.Questions) == 1 && cloneDNSNameString(message.Questions[0].Name) == cloneDNSNameString(name) && message.Questions[0].Type == queryType && message.Questions[0].Class == dnsmessage.ClassINET
}

func cloneDoHCNAMEChain(answers []dnsmessage.Resource, name dnsmessage.Name) map[string]bool {
	current := cloneDNSNameString(name)
	seen := map[string]bool{current: true}
	for hops := 0; hops <= 8; hops++ {
		target := ""
		for _, answer := range answers {
			value, ok := answer.Body.(*dnsmessage.CNAMEResource)
			if !ok || answer.Header.Class != dnsmessage.ClassINET || cloneDNSNameString(answer.Header.Name) != current {
				continue
			}
			next := cloneDNSNameString(value.CNAME)
			if target != "" && target != next {
				return nil
			}
			target = next
		}
		if target == "" {
			return map[string]bool{current: true}
		}
		if hops == 8 || seen[target] {
			return nil
		}
		seen[target] = true
		current = target
	}
	return nil
}

func cloneDNSName(host string) (dnsmessage.Name, error) {
	return dnsmessage.NewName(strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), ".")) + ".")
}

func cloneDNSNameString(name dnsmessage.Name) string {
	return strings.ToLower(strings.TrimSuffix(name.String(), "."))
}

func cloneDoHQueryID(name dnsmessage.Name, queryType dnsmessage.Type) uint16 {
	value := uint16(queryType)
	for _, character := range name.String() {
		value = value*31 + uint16(character)
	}
	return value
}
