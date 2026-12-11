// This file is added only to the integration test binary with go test -overlay.
// It supplies DNS and TCP fixtures below the real transport and redirect policy.
package httpnode

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
)

type fixtureConn struct {
	net.Conn
	peer *net.TCPAddr
}

func (c fixtureConn) RemoteAddr() net.Addr { return c.peer }

func init() {
	lookupIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if ip, err := netip.ParseAddr(host); err == nil {
			return []netip.Addr{ip}, nil
		}
		switch host {
		case "orders.workflow.test", "other.workflow.test":
			return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
		case "rebound.workflow.test":
			return []netip.Addr{netip.MustParseAddr("8.8.4.4")}, nil
		case "mixed.workflow.test":
			return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("127.0.0.1")}, nil
		}
		return nil, errors.New("unknown fixture host")
	}
	dialTCP = func(ctx context.Context, network, address string) (net.Conn, error) {
		server := os.Getenv("WORKFLOW_TEST_HTTP_SOCKET")
		if !strings.HasPrefix(server, "127.0.0.1:") {
			return nil, errors.New("missing test listener")
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, network, server)
		if err != nil {
			return nil, err
		}
		host, _, _ := net.SplitHostPort(address)
		if host == "8.8.4.4" {
			return conn, nil
		} // DNS was public but the connected peer is private.
		return fixtureConn{conn, &net.TCPAddr{IP: net.ParseIP(host), Port: 80}}, nil
	}
}
