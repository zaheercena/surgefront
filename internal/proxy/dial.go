package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// ErrUpstreamBlocked means the resolved address is not an allowed origin.
var ErrUpstreamBlocked = errors.New("upstream address is blocked")

type lookupFunc func(ctx context.Context, host string) ([]net.IP, error)

func defaultLookup(ctx context.Context, host string) ([]net.IP, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, addr.IP)
	}
	return out, nil
}

func newDialer(allowLoopback bool, timeout time.Duration, lookup lookupFunc) func(context.Context, string, string) (net.Conn, error) {
	if lookup == nil {
		lookup = defaultLookup
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("upstream address: %w", err)
		}
		ips, err := lookup(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, ErrUpstreamBlocked
		}
		for _, ip := range ips {
			if !ipAllowed(ip, allowLoopback) {
				return nil, ErrUpstreamBlocked
			}
		}
		dialer := net.Dialer{Timeout: timeout}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
	}
}

// ParseUpstreamURL checks the URL shape and literal addresses.
// A hostname is accepted here. The proxy resolves it again on every dial and
// refuses the connection if any answer is blocked.
func ParseUpstreamURL(raw string, allowLoopback bool) error {
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Hostname() == "" || u.Host == "" {
		return errors.New("upstream url must be an absolute http or https url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("upstream url must be http or https")
	}
	if u.User != nil {
		return errors.New("upstream url must not include userinfo")
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("upstream url must not include a path, query, or fragment")
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		if !allowLoopback {
			return ErrUpstreamBlocked
		}
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && !ipAllowed(ip, allowLoopback) {
		return ErrUpstreamBlocked
	}
	if net.ParseIP(host) == nil && strings.ContainsAny(host, " /\\@") {
		return errors.New("upstream host is invalid")
	}
	return nil
}

func ipAllowed(ip net.IP, allowLoopback bool) bool {
	ip = ip.To16()
	if ip == nil {
		return false
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 0 {
		return false
	}
	if ip.IsLoopback() {
		return allowLoopback
	}
	return true
}
