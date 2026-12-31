package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mccutchen/go-httpbin/v2/httpbin"
	"github.com/mccutchen/go-httpbin/v2/internal/testing/assert"
	proxylib "github.com/pires/go-proxyproto"
)

type resultRecorder struct {
	results chan httpbin.Result
}

func newResultRecorder() *resultRecorder {
	return &resultRecorder{results: make(chan httpbin.Result, 4)}
}

func (r *resultRecorder) observe(_ context.Context, res httpbin.Result) {
	r.results <- res
}

func (r *resultRecorder) next(t *testing.T) httpbin.Result {
	t.Helper()
	select {
	case res := <-r.results:
		return res
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for observer result")
		return httpbin.Result{}
	}
}

type proxyTestServer struct {
	*httptest.Server
	results *resultRecorder
	logs    *bytes.Buffer
}

func startProxyTestServer(t *testing.T, trustedSources []string, useTLS bool) *proxyTestServer {
	t.Helper()

	results := newResultRecorder()
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	app := httpbin.New(httpbin.WithObserver(results.observe))
	mux := http.NewServeMux()
	mux.Handle("/ip", app)
	mux.HandleFunc("/raw", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.RemoteAddr)
	})

	srv := httptest.NewUnstartedServer(mux)
	ln, err := wrapProxyProtocolListener(srv.Config, srv.Listener, trustedSources, logger)
	assert.NilError(t, err)
	srv.Listener = ln

	if useTLS {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)

	return &proxyTestServer{Server: srv, results: results, logs: logs}
}

func proxyTCPAddr(ip string, port int) *net.TCPAddr {
	return &net.TCPAddr{IP: net.ParseIP(ip), Port: port}
}

func makeProxyHeader(source *net.TCPAddr, version byte) *proxylib.Header {
	destinationIP := net.ParseIP("192.0.2.1")
	if source.IP.To4() == nil {
		destinationIP = net.ParseIP("2001:db8::2")
	}
	return proxylib.HeaderProxyFromAddrs(version, source, &net.TCPAddr{IP: destinationIP, Port: 8080})
}

func newProxyTestClient(srv *httptest.Server, source *net.TCPAddr, version byte, rawHeader string) *http.Client {
	client := srv.Client()
	client.Timeout = 5 * time.Second

	transport := client.Transport.(*http.Transport)
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}

		switch {
		case rawHeader != "":
			if _, err := io.WriteString(conn, rawHeader); err != nil {
				_ = conn.Close()
				return nil, err
			}
		case source != nil:
			if _, err := makeProxyHeader(source, version).WriteTo(conn); err != nil {
				_ = conn.Close()
				return nil, err
			}
		}
		return conn, nil
	}
	return client
}

func doProxyRequest(t *testing.T, client *http.Client, url string, headers map[string]string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	assert.NilError(t, err)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	assert.NilError(t, err)
	defer resp.Body.Close()
	assert.StatusCode(t, resp, http.StatusOK)
	body, err := io.ReadAll(resp.Body)
	assert.NilError(t, err)
	return string(body)
}

func proxyOrigin(t *testing.T, body string) string {
	t.Helper()
	var response struct {
		Origin string `json:"origin"`
	}
	assert.NilError(t, json.Unmarshal([]byte(body), &response))
	return response.Origin
}

func TestProxyProtocolClientIP(t *testing.T) {
	t.Parallel()

	trusted := []string{"127.0.0.0/8"}

	testCases := []struct {
		name                       string
		trustedSources             []string
		source                     *net.TCPAddr
		version                    byte
		rawHeader                  string
		headers                    map[string]string
		useTLS                     bool
		want                       string
		wantClientIPSource         string
		wantUntrustedHeaderMessage bool
		checkRaw                   bool
	}{
		{
			name:               "trusted proxy preferred over XFF",
			trustedSources:     trusted,
			source:             proxyTCPAddr("203.0.113.10", 1234),
			version:            2,
			headers:            map[string]string{"X-Forwarded-For": "198.51.100.20"},
			want:               "203.0.113.10",
			wantClientIPSource: "proxy-protocol",
			checkRaw:           true,
		},
		{
			name:               "trusted headerless connection uses XFF",
			trustedSources:     trusted,
			headers:            map[string]string{"X-Forwarded-For": "198.51.100.20"},
			want:               "198.51.100.20",
			wantClientIPSource: "header_X-Forwarded-For",
		},
		{
			name:               "trusted headerless connection uses socket",
			trustedSources:     trusted,
			want:               "127.0.0.1",
			wantClientIPSource: "remote-addr",
		},
		{
			name:               "trusted v1 UNKNOWN header is ignored",
			trustedSources:     trusted,
			rawHeader:          "PROXY UNKNOWN\r\n",
			want:               "127.0.0.1",
			wantClientIPSource: "remote-addr",
		},
		{
			name:                       "untrusted proxy is ignored with debug message",
			trustedSources:             []string{"10.0.0.0/8"},
			source:                     proxyTCPAddr("203.0.113.10", 1234),
			version:                    2,
			headers:                    map[string]string{"X-Forwarded-For": "198.51.100.20"},
			want:                       "198.51.100.20",
			wantClientIPSource:         "header_X-Forwarded-For",
			wantUntrustedHeaderMessage: true,
		},
		{
			name:               "trusted TLS proxy preferred over XFF",
			trustedSources:     trusted,
			source:             proxyTCPAddr("203.0.113.10", 1234),
			version:            2,
			headers:            map[string]string{"X-Forwarded-For": "198.51.100.20"},
			useTLS:             true,
			want:               "203.0.113.10",
			wantClientIPSource: "proxy-protocol",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := startProxyTestServer(t, tc.trustedSources, tc.useTLS)
			client := newProxyTestClient(srv.Server, tc.source, tc.version, tc.rawHeader)
			body := doProxyRequest(t, client, srv.URL+"/ip", tc.headers)
			assert.Equal(t, proxyOrigin(t, body), tc.want, "incorrect client IP")

			result := srv.results.next(t)
			assert.Equal(t, result.ClientIPSource, tc.wantClientIPSource, "incorrect client IP source")

			if tc.checkRaw {
				rawBody := doProxyRequest(t, client, srv.URL+"/raw", nil)
				host, _, err := net.SplitHostPort(rawBody)
				assert.NilError(t, err)
				assert.Equal(t, host, "127.0.0.1", "request remote address was replaced")
			}

			untrustedMessage := strings.Contains(srv.logs.String(), "ignoring PROXY protocol header from untrusted peer")
			assert.Equal(t, untrustedMessage, tc.wantUntrustedHeaderMessage, "unexpected untrusted-header log state")
		})
	}
}
