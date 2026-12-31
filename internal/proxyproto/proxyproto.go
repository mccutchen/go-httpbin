// Package proxyproto adapts PROXY protocol connections to net/http.
package proxyproto

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"

	proxylib "github.com/pires/go-proxyproto"
)

// ValidateTrustedSources checks a list of trusted IPs or CIDRs.
func ValidateTrustedSources(entries []string) error {
	_, err := proxylib.PolicyFromRanges(entries, proxylib.USE, proxylib.IGNORE)
	return err
}

type listener struct {
	net.Listener
	policy proxylib.ConnPolicyFunc
	logger *slog.Logger
}

// NewListener wraps ln with PROXY protocol v1 and v2 support. A header is used only
// when the immediate peer belongs to trustedSources. Headerless connections are
// accepted for compatibility with direct HTTP clients. Header detection uses the
// library's default read timeout.
func NewListener(ln net.Listener, trustedSources []string, logger *slog.Logger) (net.Listener, error) {
	policy, err := proxylib.PolicyFromRanges(trustedSources, proxylib.USE, proxylib.IGNORE)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &listener{
		Listener: ln,
		policy:   policy,
		logger:   logger,
	}, nil
}

// Accept accepts a connection and wraps it with PROXY protocol detection.
func (l *listener) Accept() (net.Conn, error) {
	raw, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	policy, err := l.policy(proxylib.ConnPolicyOptions{
		Upstream:   raw.RemoteAddr(),
		Downstream: raw.LocalAddr(),
	})
	trusted := err == nil && policy == proxylib.USE
	pc := proxylib.NewConn(
		raw,
		proxylib.WithPolicy(proxylib.USE),
		proxylib.ValidateHeader(func(header *proxylib.Header) error {
			if !trusted {
				l.logger.Debug(
					"ignoring PROXY protocol header from untrusted peer",
					"remote_addr", raw.RemoteAddr(),
					"proxy_source", header.SourceAddr,
				)
			}
			return nil
		}),
	)
	return &proxyConn{
		Conn:    pc,
		trusted: trusted,
	}, nil
}

// proxyConn wraps a proxylib.Conn to preserve the socket peer as LocalAddr and
// RemoteAddr instead of the addresses claimed by the PROXY header. The PROXY
// source is exposed separately via ClientIP.
type proxyConn struct {
	*proxylib.Conn
	trusted bool
}

func (c *proxyConn) LocalAddr() net.Addr  { return c.Raw().LocalAddr() }
func (c *proxyConn) RemoteAddr() net.Addr { return c.Raw().RemoteAddr() }

// CloseWrite forwards half-close to the underlying connection so net/http can
// send a TCP FIN before closing when aborting a request early.
func (c *proxyConn) CloseWrite() error {
	if cw, ok := c.Raw().(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

type contextKey struct{}

var clientIPContextKey contextKey

// ConnContext attaches PROXY connection metadata to ctx. It does not read from
// the connection, so it is safe to call synchronously from http.Server's accept
// loop. TLS connections are unwrapped to find the underlying proxyConn.
func ConnContext(ctx context.Context, conn net.Conn) context.Context {
	if tlsConn, ok := conn.(*tls.Conn); ok {
		conn = tlsConn.NetConn()
	}
	if c, ok := conn.(*proxyConn); ok {
		return context.WithValue(ctx, clientIPContextKey, c)
	}
	return ctx
}

// ClientIP returns the trusted PROXY source IP from ctx, or an empty string if
// no trusted PROXY source is available.
func ClientIP(ctx context.Context) string {
	c, _ := ctx.Value(clientIPContextKey).(*proxyConn)
	if c == nil || !c.trusted {
		return ""
	}
	header := c.ProxyHeader()
	if header == nil || !header.Command.IsProxy() {
		return ""
	}
	sourceIP, _, ok := header.IPs()
	if !ok || len(sourceIP) == 0 {
		return ""
	}
	return sourceIP.String()
}
