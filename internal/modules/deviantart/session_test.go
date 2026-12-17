package deviantart

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	watcherHTTP "github.com/DaRealFreak/watcher-go/internal/http"
	"github.com/DaRealFreak/watcher-go/internal/http/tls_session"
	"github.com/DaRealFreak/watcher-go/internal/models"
	"github.com/DaRealFreak/watcher-go/internal/modules/deviantart/napi"
	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
)

// Only the external request is simulated; parsing and proxy selection are real.
type profileSession struct {
	watcherHTTP.TlsClientSessionInterface
	proxy    string
	requests []string
	request  func(string, string) (*fhttp.Response, error)
}

func (s *profileSession) Get(uri string, _ ...watcherHTTP.TlsClientErrorHandler) (*fhttp.Response, error) {
	s.requests = append(s.requests, s.proxy)
	return s.request(s.proxy, uri)
}

func (s *profileSession) Do(req *fhttp.Request, _ ...watcherHTTP.TlsClientErrorHandler) (*fhttp.Response, error) {
	return s.Get(req.URL.String())
}

func (s *profileSession) SetProxy(ps *watcherHTTP.ProxySettings) error {
	s.proxy = ps.Host
	return nil
}

func (s *profileSession) GetCookies(_ *url.URL) []*fhttp.Cookie { return nil }

func (s *profileSession) GetClient() tls_client.HttpClient {
	return &profileClient{proxy: "https://user:secret@" + s.proxy + ":89"}
}

type profileClient struct {
	tls_client.HttpClient
	proxy string
}

func (c *profileClient) GetProxy() string { return c.proxy }

type noCookieDatabase struct{ models.DatabaseInterface }

func (noCookieDatabase) GetAllCookies(models.ModuleInterface) []*models.Cookie { return nil }

type proxyRecordingClient struct {
	tls_client.HttpClient
	requestedProxies []string
}

func (c *proxyRecordingClient) Do(_ *fhttp.Request) (*fhttp.Response, error) {
	c.requestedProxies = append(c.requestedProxies, c.GetProxy())
	return goodProfileResponse(), nil
}

func TestLoginReplacementAppliesProxyBeforeNextProfileRequest(t *testing.T) {
	m := newProfileModule(t, &profileSession{})
	m.DbIO = noCookieDatabase{}
	// No credentials means no external login/browser request; Login still
	// replaces the main HTTP session, just as an authenticated re-login does.
	require.False(t, m.Login(nil))
	session := m.nAPI.UserSession.(*tls_session.TlsClientSession)
	client := &proxyRecordingClient{HttpClient: session.GetClient()}
	session.SetClient(client)
	_, err := m.extractCsrfToken(&models.TrackedItem{URI: "https://www.deviantart.com/example"})
	require.NoError(t, err)
	require.Equal(t, []string{"https://broken.example:89"}, client.requestedProxies,
		"a retained proxy index must not let the new session silently send directly")
}

func profileResponse(body io.ReadCloser) *fhttp.Response {
	return &fhttp.Response{StatusCode: 200, Status: "200 OK", Body: body}
}

func goodProfileResponse() *fhttp.Response {
	return profileResponse(io.NopCloser(strings.NewReader("<script>window.__CSRF_TOKEN__ = 'fresh-token';</script>")))
}

func newProfileModule(t *testing.T, session *profileSession) *deviantArt {
	t.Helper()
	m := NewBareModule().ModuleInterface.(*deviantArt)
	m.settings.Loop = true
	m.settings.MultiProxy = true
	m.settings.LoopProxies = []watcherHTTP.ProxySettings{
		proxy("broken.example", 89, true),
		proxy("disabled.example", 89, false),
		proxy("healthy.example", 89, true),
	}
	m.nAPI = &napi.DeviantartNAPI{UserSession: session}
	require.NoError(t, m.setProxyMethod())
	return m
}

func TestProfileRequestFailsOverAfterEOF(t *testing.T) {
	s := &profileSession{request: func(host, uri string) (*fhttp.Response, error) {
		if host == "broken.example" {
			return nil, &url.Error{Op: "Get", URL: uri, Err: io.EOF}
		}
		return goodProfileResponse(), nil
	}}
	m := newProfileModule(t, s)
	item := &models.TrackedItem{URI: "https://www.deviantart.com/example", CurrentItem: "123"}
	token, err := m.extractCsrfToken(item)
	require.NoError(t, err)
	require.Equal(t, "fresh-token", token)
	require.Equal(t, []string{"broken.example", "healthy.example"}, s.requests)
	require.Same(t, s, m.nAPI.UserSession, "failover must keep the authenticated session")
	require.Equal(t, "123", item.CurrentItem)
}

func TestProfileRequestFailoverIsBoundedAcrossItems(t *testing.T) {
	s := &profileSession{request: func(_ string, uri string) (*fhttp.Response, error) {
		return nil, &url.Error{Op: "Get", URL: uri, Err: io.EOF}
	}}
	m := newProfileModule(t, s)
	m.proxies = []*proxySession{{proxy: m.settings.LoopProxies[0]}, {proxy: m.settings.LoopProxies[2]}}
	err := m.Parse(&models.TrackedItem{URI: "https://www.deviantart.com/first"})
	require.ErrorIs(t, err, io.EOF)
	err = m.Parse(&models.TrackedItem{URI: "https://www.deviantart.com/second"})
	require.ErrorContains(t, err, "no usable loop proxies")
	require.Equal(t, []string{"broken.example", "healthy.example"}, s.requests,
		"all exhausted proxies stay evicted; the next profile must not retry them")
	err = m.processDownloadQueueMultiProxy([]downloadQueueItemNAPI{{itemID: "123"}}, &models.TrackedItem{})
	require.ErrorContains(t, err, "no usable download proxies")
}

func TestProfileFailureEvictsProxyForRunWithoutChangingConfiguration(t *testing.T) {
	s := &profileSession{request: func(host, uri string) (*fhttp.Response, error) {
		if host == "broken.example" {
			return nil, &url.Error{Op: "Get", URL: uri, Err: io.EOF}
		}
		return goodProfileResponse(), nil
	}}
	m := newProfileModule(t, s)
	m.rateLimit = 15500
	m.mainRateLimiter = rate.NewLimiter(rate.Every(7750*time.Millisecond), 1)
	originalConfig := append([]watcherHTTP.ProxySettings(nil), m.settings.LoopProxies...)
	_, err := m.extractCsrfToken(&models.TrackedItem{URI: "https://www.deviantart.com/example"})
	require.NoError(t, err)
	for i := 0; i < 5; i++ {
		require.NoError(t, m.setProxyMethod())
		require.Equal(t, "healthy.example", s.proxy, "later API rotations must skip the failed proxy")
	}
	require.Equal(t, originalConfig, m.settings.LoopProxies, "eviction must not disable proxies in saved configuration")
	require.Equal(t, rate.Every(15500*time.Millisecond), m.mainRateLimiter.Limit(),
		"the remaining exit retains its configured request spacing")

	fresh := newProfileModule(t, &profileSession{})
	require.Equal(t, 0, fresh.ProxyLoopIndex, "a new module run starts with the configured proxies available")
}

func TestProfileEvictionAlsoExcludesDownloadWorker(t *testing.T) {
	s := &profileSession{request: func(host, uri string) (*fhttp.Response, error) {
		if host == "broken.example" {
			return nil, &url.Error{Op: "Get", URL: uri, Err: io.EOF}
		}
		return goodProfileResponse(), nil
	}}
	m := newProfileModule(t, s)
	blockedWorker := &proxySession{proxy: m.settings.LoopProxies[0]}
	workingWorker := &proxySession{proxy: m.settings.LoopProxies[2]}
	m.proxies = []*proxySession{blockedWorker, workingWorker}
	_, err := m.extractCsrfToken(&models.TrackedItem{URI: "https://www.deviantart.com/example"})
	require.NoError(t, err)
	m.resetProxies()
	require.Same(t, workingWorker, m.getFreeProxy(), "resetting a download queue must not revive an evicted proxy")
	workingWorker.inUse = true
	require.False(t, m.hasFreeProxy(), "only the evicted worker is idle")
	require.Nil(t, m.getFreeProxy())

	// Re-login creates a new HTTP session and worker pool within the same run.
	m.proxies = nil
	m.nAPI.UserSession = tls_session.NewTlsClientSession(m.Key)
	m.initializeProxySessions()
	require.Len(t, m.proxies, 1, "rebuilding sessions must retain run-scoped evictions")
	require.Equal(t, "healthy.example", m.proxies[0].proxy.Host)
}

func TestNoDownloadWorkersReturnsInsteadOfWaiting(t *testing.T) {
	m := NewBareModule().ModuleInterface.(*deviantArt)
	done := make(chan error, 1)
	go func() {
		done <- m.processDownloadQueueMultiProxy([]downloadQueueItemNAPI{{itemID: "123"}}, &models.TrackedItem{})
	}()
	select {
	case err := <-done:
		require.ErrorContains(t, err, "no usable")
	case <-time.After(time.Second):
		t.Fatal("download scheduling waits forever when no proxy workers remain")
	}
}

func TestProfileRequestDoesNotRotateForHTTPStatusOrWithoutLoop(t *testing.T) {
	for _, tc := range []struct {
		name string
		loop bool
		err  error
	}{
		{"not found", true, tls_session.StatusError{StatusCode: 404}},
		{"forbidden", true, tls_session.StatusError{StatusCode: 403}},
		{"rotation disabled", false, &url.Error{Op: "Get", URL: "https://www.deviantart.com/example", Err: io.EOF}},
		{"canceled", true, &url.Error{Op: "Get", URL: "https://www.deviantart.com/example", Err: context.Canceled}},
		{"unsupported scheme", true, &url.Error{Op: "Get", URL: "deviantart://collection/user/id", Err: errors.New("unsupported protocol scheme")}},
		{"redirect policy", true, &url.Error{Op: "Get", URL: "https://www.deviantart.com/example", Err: errors.New("stopped after 10 redirects")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &profileSession{request: func(_, _ string) (*fhttp.Response, error) { return nil, tc.err }}
			m := newProfileModule(t, s)
			m.settings.Loop = tc.loop
			_, err := m.extractCsrfToken(&models.TrackedItem{URI: "https://www.deviantart.com/example"})
			require.ErrorIs(t, err, tc.err)
			require.Equal(t, []string{"broken.example"}, s.requests)
			if tc.loop {
				require.NoError(t, m.setProxyMethod())
				require.NoError(t, m.setProxyMethod())
				require.Equal(t, "broken.example", s.proxy, "HTTP status errors and cancellation must not evict an exit")
			}
		})
	}
}

func TestProxyTransportFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"EOF", io.EOF, true},
		{"truncated response", io.ErrUnexpectedEOF, true},
		{"connection reset", &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset")}, true},
		{"DNS failure", &net.DNSError{Err: "server failure", Name: "proxy.example"}, true},
		{"timeout", context.DeadlineExceeded, true},
		{"canceled", context.Canceled, false},
		{"HTTP error", tls_session.StatusError{StatusCode: 404}, false},
		{"request error", errors.New("unsupported protocol scheme"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := &url.Error{Op: "Get", URL: "https://www.deviantart.com/example", Err: tc.err}
			require.Equal(t, tc.want, isProxyTransportFailure(err))
		})
	}
}

func TestProfileBodyReadErrorIsReturned(t *testing.T) {
	bodyErr := errors.New("profile body interrupted")
	s := &profileSession{request: func(_, _ string) (*fhttp.Response, error) {
		return profileResponse(&failingLogBody{err: bodyErr}), nil
	}}
	m := newProfileModule(t, s)
	_, err := m.extractCsrfToken(&models.TrackedItem{URI: "https://www.deviantart.com/example"})
	require.ErrorIs(t, err, bodyErr)
}

func TestProfileRequestLoopWithoutActiveProxy(t *testing.T) {
	s := &profileSession{request: func(_, _ string) (*fhttp.Response, error) {
		return goodProfileResponse(), nil
	}}
	m := newProfileModule(t, s)
	m.ProxyLoopIndex = -1
	s.proxy = ""
	_, err := m.extractCsrfToken(&models.TrackedItem{URI: "https://www.deviantart.com/example"})
	require.NoError(t, err)
	require.Equal(t, []string{"broken.example"}, s.requests, "initialize the configured proxy instead of falling back to direct access")
}

func TestProfileRequestRejectsAllDisabledProxies(t *testing.T) {
	s := &profileSession{request: func(_, _ string) (*fhttp.Response, error) {
		t.Fatal("must not request a profile without an enabled proxy")
		return nil, nil
	}}
	m := newProfileModule(t, s)
	for i := range m.settings.LoopProxies {
		m.settings.LoopProxies[i].Enable = false
	}
	_, err := m.extractCsrfToken(&models.TrackedItem{URI: "https://www.deviantart.com/example"})
	require.ErrorContains(t, err, "no usable loop proxies")
}
