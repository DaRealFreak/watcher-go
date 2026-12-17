package deviantart

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	watcherHTTP "github.com/DaRealFreak/watcher-go/internal/http"
	fhttp "github.com/bogdanfinn/fhttp"
	"golang.org/x/time/rate"
)

func proxyEndpointKey(proxy *watcherHTTP.ProxySettings) string {
	return net.JoinHostPort(strings.ToLower(proxy.Host), strconv.Itoa(proxy.Port))
}

func (m *deviantArt) isProxyAvailable(proxy *watcherHTTP.ProxySettings) bool {
	return proxy.Enable && !m.evictedProxies[proxyEndpointKey(proxy)]
}

func (m *deviantArt) availableLoopProxyCount() int {
	count := 0
	for i := range m.settings.LoopProxies {
		if m.isProxyAvailable(&m.settings.LoopProxies[i]) {
			count++
		}
	}
	return count
}

// Profile requests and queue scheduling run serially for a module. Keep the
// eviction set here, outside the HTTP sessions rebuilt by Login, and leave the
// configured Enable flags untouched so the next run starts with the full pool.
func (m *deviantArt) evictCurrentProxy() {
	proxy := &m.settings.LoopProxies[m.ProxyLoopIndex]
	key := proxyEndpointKey(proxy)
	if m.evictedProxies == nil {
		m.evictedProxies = make(map[string]bool)
	}
	m.evictedProxies[key] = true
	remaining := m.availableLoopProxyCount()
	slog.Warn(fmt.Sprintf("evicting proxy %s for the rest of this run after transport retries failed (%d proxies remain)",
		key, remaining), "module", m.Key)

	// The main session's rate was scaled by pool size at login. Reduce it with
	// the surviving pool so each exit retains the configured request spacing.
	if m.mainRateLimiter != nil && m.settings.MultiProxy {
		m.mainRateLimiter.SetLimit(rate.Every(time.Duration(m.rateLimit/max(1, remaining)) * time.Millisecond))
	}
	for _, worker := range m.proxies {
		if proxyEndpointKey(&worker.proxy) == key && !worker.inUse && worker.session != nil {
			worker.session.GetClient().CloseIdleConnections()
		}
	}
}

func isProxyTransportFailure(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var opErr *net.OpError
	var dnsErr *net.DNSError
	if errors.As(err, &opErr) || errors.As(err, &dnsErr) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// getProfilePage keeps transport failures during CSRF extraction from pinning
// every subsequent item to the same proxy. The session already retries each
// request; after those retries, evict the failed exit for this run and retry
// through the remaining pool. Cookies stay on the same session.
func (m *deviantArt) getProfilePage(uri string) (*fhttp.Response, error) {
	attempts := 1
	if m.settings.Loop {
		attempts = m.availableLoopProxyCount()
		if attempts == 0 {
			return nil, fmt.Errorf("no usable loop proxies remaining (all disabled or evicted for this run)")
		}
		if m.ProxyLoopIndex < 0 || m.ProxyLoopIndex >= len(m.settings.LoopProxies) ||
			!m.isProxyAvailable(&m.settings.LoopProxies[m.ProxyLoopIndex]) {
			if err := m.setProxyMethod(); err != nil {
				return nil, err
			}
		}
	}

	for attempt := 1; ; attempt++ {
		resp, err := m.nAPI.GetPage(uri)
		if err == nil || !m.settings.Loop || !isProxyTransportFailure(err) {
			return resp, err
		}
		m.evictCurrentProxy()
		if attempt >= attempts || m.availableLoopProxyCount() == 0 {
			return resp, errors.Join(err, fmt.Errorf("no usable loop proxies remaining for this run"))
		}

		// A response accompanying an error is discarded by this retry path.
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		previousProxy := m.settings.LoopProxies[m.ProxyLoopIndex].Host
		if proxyErr := m.setProxyMethod(); proxyErr != nil {
			return nil, errors.Join(err, proxyErr)
		}
		slog.Warn(fmt.Sprintf("profile request failed via %s: %v; retrying %s via %s (proxy %d/%d)",
			previousProxy, err, uri, m.settings.LoopProxies[m.ProxyLoopIndex].Host, attempt+1, attempts),
			"module", m.Key)
	}
}
