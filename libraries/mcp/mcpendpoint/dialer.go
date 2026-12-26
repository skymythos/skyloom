package mcpendpoint

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

var (
	ErrHostBlocked = errors.New("mcpendpoint: destination host or IP blocked by policy")
	ErrDNSFailed   = errors.New("mcpendpoint: destination DNS lookup failed")
)

type SafeDialer struct {
	Policy   Policy
	Timeout  time.Duration
	LookupIP func(ctx context.Context, host string) ([]netip.Addr, error)
}

func NewSafeDialer(policy Policy, lookup func(context.Context, string) ([]netip.Addr, error)) *SafeDialer {
	return &SafeDialer{
		Policy:   policy,
		Timeout:  5 * time.Second,
		LookupIP: lookup,
	}
}

func (d *SafeDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid target %q", ErrHostBlocked, address)
	}
	ips, err := d.resolveAndValidate(ctx, host)
	if err != nil {
		return nil, err
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
}

func (d *SafeDialer) resolveAndValidate(ctx context.Context, host string) ([]netip.Addr, error) {
	if literal, err := netip.ParseAddr(host); err == nil {
		if !d.Policy.AllowsAddress(literal) {
			return nil, fmt.Errorf("%w: %s", ErrHostBlocked, literal)
		}
		return []netip.Addr{literal}, nil
	}
	lookup := d.LookupIP
	if lookup == nil {
		lookup = func(lctx context.Context, h string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(lctx, "ip", h)
		}
	}
	ips, err := lookup(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrDNSFailed, host)
	}
	for _, ip := range ips {
		if !d.Policy.AllowsAddress(ip) {
			return nil, fmt.Errorf("%w: %s resolved to %s", ErrHostBlocked, host, ip)
		}
	}
	return ips, nil
}

func NewSafeHTTPClient(policy Policy, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	sd := NewSafeDialer(policy, nil)
	tr := &http.Transport{
		DialContext:            sd.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		ResponseHeaderTimeout:  30 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	}
	return safehttp.NewWithTransport(tr, timeout, true)
}
