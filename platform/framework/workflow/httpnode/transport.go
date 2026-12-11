// Package httpnode sends bounded workflow requests to public HTTP services.
package httpnode

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var ErrInternalAddress = errors.New("目标为内网地址，外网目标不受限制")
var errTarget = errors.New("HTTP 目标地址无效")

// Keep the DNS and socket checks independent. Dial only checked numeric addresses,
// and verify the connected peer before the transport can send any HTTP bytes.
var lookupIP = net.DefaultResolver.LookupNetIP
var dialTCP = (&net.Dialer{}).DialContext
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:10::/28"), netip.MustParsePrefix("2001:20::/28"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}
var globalV6 = netip.MustParsePrefix("2000::/3")

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || (ip.Is6() && !globalV6.Contains(ip)) {
		return false
	}
	// Globally reachable anycast exceptions in the IETF protocol assignments block.
	if ip == netip.MustParseAddr("192.0.0.9") || ip == netip.MustParseAddr("192.0.0.10") {
		return true
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errTarget
	}
	ips, err := lookupIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("HTTP 目标解析失败")
	}
	for _, ip := range ips {
		if !public(ip) {
			return nil, ErrInternalAddress
		}
	}
	for _, ip := range ips {
		conn, err := dialTCP(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err != nil {
			continue
		}
		peer, ok := conn.RemoteAddr().(*net.TCPAddr)
		if !ok || !public(peer.AddrPort().Addr()) || peer.AddrPort().Addr().Unmap() != ip.Unmap() {
			conn.Close()
			return nil, ErrInternalAddress
		}
		return conn, nil
	}
	return nil, errors.New("HTTP 目标连接失败")
}

var transport = &http.Transport{DialContext: dialPublic, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10, TLSHandshakeTimeout: 10 * time.Second}

func target(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errTarget
	}
	return u, nil
}

// Origin identifies the service a credential was issued for, including its port.
func Origin(raw string) (string, error) {
	u, err := target(raw)
	if err != nil {
		return "", err
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port), nil
}
