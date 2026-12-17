package napi

import (
	"bytes"
	"errors"
	"fmt"
	http "github.com/bogdanfinn/fhttp"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// RequestLogger dumps every request/response that flows through napi.do()
// into sequenced files under the configured output directory.
type RequestLogger struct {
	Dir     string
	counter uint64
	mu      sync.Mutex
}

// NewRequestLogger keeps each run/login in its own directory so restarting to
// recover a failure never overwrites the evidence from the previous session.
func NewRequestLogger(dir string) *RequestLogger {
	if err := os.MkdirAll(dir, 0755); err != nil {
		slog.Error("cannot create DeviantArt request log directory", "error", err)
		return nil
	}
	runDir, err := os.MkdirTemp(dir, time.Now().Format("20060102-150405")+"-")
	if err != nil {
		slog.Error("cannot create DeviantArt request log session", "error", err)
		return nil
	}
	return &RequestLogger{Dir: runDir}
}

func (l *RequestLogger) nextIndex() uint64 {
	return atomic.AddUint64(&l.counter, 1) - 1
}

func timeTag() string {
	return time.Now().Format("150405") // HHMMSS
}

// sanitizeEndpoint turns a URL path like /_puppy/dadeviation/init into _puppy_dadeviation_init
func sanitizeEndpoint(u *url.URL) string {
	p := strings.ReplaceAll(u.Path, "/", "_")
	if len(p) > 80 {
		p = p[:80]
	}
	return p
}

// LogRequest writes the request file.
func (l *RequestLogger) LogRequest(req *http.Request, proxyURL string) {
	idx := l.nextIndex()
	ts := timeTag()
	endpoint := sanitizeEndpoint(req.URL)

	name := fmt.Sprintf("%05d_%s_%s_%s_req.txt", idx, ts, req.Method, endpoint)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "%s %s\n", req.Method, req.URL.String())
	fmt.Fprintf(&buf, "Time: %s\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(&buf, "Proxy: %s\n", proxyEndpoint(proxyURL))
	buf.WriteString("\n=== Headers ===\n")

	keys := make([]string, 0, len(req.Header))
	for k := range req.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&buf, "%s: %s\n", k, strings.Join(req.Header[k], "; "))
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	_ = os.WriteFile(filepath.Join(l.Dir, name), buf.Bytes(), 0644)
}

// LogRequestResult also records failures with no HTTP response (such as EOF).
// Elapsed includes the session's rate-limit waits and retries. Proxy credentials
// are excluded; only the scheme and endpoint are useful for diagnosis.
func (l *RequestLogger) LogRequestResult(req *http.Request, resp *http.Response, requestErr error, proxyURL string, started time.Time) {
	idx := l.nextIndex()
	name := fmt.Sprintf("%05d_%s_%s_result.txt", idx, timeTag(), sanitizeEndpoint(req.URL))
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "%s %s\n", req.Method, req.URL.String())
	fmt.Fprintf(&buf, "Started: %s\nTime: %s\nElapsed: %s\nProxy: %s\n",
		started.Format(time.RFC3339Nano), time.Now().Format(time.RFC3339Nano), time.Since(started), proxyEndpoint(proxyURL))
	if resp != nil {
		fmt.Fprintf(&buf, "Status: %d %s\n", resp.StatusCode, resp.Status)
	} else {
		buf.WriteString("Status: no HTTP response\n")
	}
	for depth, err := 0, requestErr; err != nil; depth, err = depth+1, errors.Unwrap(err) {
		fmt.Fprintf(&buf, "Error[%d]: %T: %v\n", depth, err, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = os.WriteFile(filepath.Join(l.Dir, name), buf.Bytes(), 0644)
}

func proxyEndpoint(rawURL string) string {
	if rawURL == "" {
		return "direct"
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "invalid proxy URL"
	}
	return u.Scheme + "://" + u.Host
}

// LogDownloadRequest writes a request log for a file download (wixmp CDN etc).
func (l *RequestLogger) LogDownloadRequest(method string, uri string) {
	idx := l.nextIndex()
	ts := timeTag()

	parsed, _ := url.Parse(uri)
	endpoint := "download"
	if parsed != nil {
		endpoint = sanitizeEndpoint(parsed)
	}

	name := fmt.Sprintf("%05d_%s_%s_%s_req.txt", idx, ts, method, endpoint)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "%s %s\n", method, uri)
	fmt.Fprintf(&buf, "Time: %s\n", time.Now().Format(time.RFC3339))
	buf.WriteString("\n=== Download Request (via TlsClientSession) ===\n")

	l.mu.Lock()
	defer l.mu.Unlock()
	_ = os.WriteFile(filepath.Join(l.Dir, name), buf.Bytes(), 0644)
}

// LogDownloadResponse writes response meta for a download attempt.
// For error responses (status >= 400) it also captures the body.
func (l *RequestLogger) LogDownloadResponse(uri string, statusCode int, statusText string, headers http.Header, body []byte) {
	idx := l.nextIndex()
	ts := timeTag()

	parsed, _ := url.Parse(uri)
	endpoint := "download"
	if parsed != nil {
		endpoint = sanitizeEndpoint(parsed)
	}

	metaName := fmt.Sprintf("%05d_%s_%s_download_resp_meta.txt", idx, ts, endpoint)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Status: %d %s\n", statusCode, statusText)
	fmt.Fprintf(&buf, "URL: %s\n", uri)
	fmt.Fprintf(&buf, "Time: %s\n", time.Now().Format(time.RFC3339))

	if headers != nil {
		buf.WriteString("\n=== Response Headers ===\n")
		keys := make([]string, 0, len(headers))
		for k := range headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&buf, "%s: %s\n", k, strings.Join(headers[k], "; "))
		}
	}

	buf.WriteString("\n")

	l.mu.Lock()
	defer l.mu.Unlock()
	_ = os.WriteFile(filepath.Join(l.Dir, metaName), buf.Bytes(), 0644)

	// Also dump body for error responses
	if statusCode >= 400 && len(body) > 0 {
		bodyName := fmt.Sprintf("%05d_%s_%s_download_resp_body.txt", idx, ts, endpoint)
		_ = os.WriteFile(filepath.Join(l.Dir, bodyName), body, 0644)
	}
}

// LogResponse writes the response meta and body files.
// It reads and re-buffers the body so the caller can still consume it.
func (l *RequestLogger) LogResponse(req *http.Request, resp *http.Response, csrfToken string, jar func(u *url.URL) []*http.Cookie) {
	idx := l.nextIndex()
	ts := timeTag()
	endpoint := sanitizeEndpoint(req.URL)

	// --- response body ---
	originalBody := resp.Body
	body, readErr := io.ReadAll(originalBody)
	var reader io.Reader = bytes.NewReader(body)
	if readErr != nil {
		reader = io.MultiReader(reader, responseReadError{readErr})
	}
	// Retain Close on the original body: it releases the proxy budget slot.
	// Replay read failures too, so logging cannot turn a truncated response into
	// a successful parse or silently advance the tracked-item watermark.
	resp.Body = &loggedResponseBody{Reader: reader, Closer: originalBody}

	bodyName := fmt.Sprintf("%05d_%s_%s_resp_body.json", idx, ts, endpoint)
	_ = os.WriteFile(filepath.Join(l.Dir, bodyName), body, 0644)

	// --- response meta ---
	metaName := fmt.Sprintf("%05d_%s_%s_resp_meta.txt", idx, ts, endpoint)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Status: %d %s\n", resp.StatusCode, resp.Status)
	fmt.Fprintf(&buf, "URL: %s\n", req.URL.String())
	fmt.Fprintf(&buf, "Time: %s\n", time.Now().Format(time.RFC3339))
	if readErr != nil {
		fmt.Fprintf(&buf, "Body read error: %T: %v\n", readErr, readErr)
	}

	buf.WriteString("\n=== Response Headers ===\n")
	keys := make([]string, 0, len(resp.Header))
	for k := range resp.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&buf, "%s: %s\n", k, strings.Join(resp.Header[k], "; "))
	}

	fmt.Fprintf(&buf, "\n=== Current NAPI CSRFToken ===\n%s\n", csrfToken)

	if jar != nil {
		buf.WriteString("\n=== Cookies In Jar (after response) ===\n")
		for _, c := range jar(req.URL) {
			fmt.Fprintf(&buf, "%s = %s\n", c.Name, c.Value)
		}
	}

	buf.WriteString("\n")

	l.mu.Lock()
	defer l.mu.Unlock()
	_ = os.WriteFile(filepath.Join(l.Dir, metaName), buf.Bytes(), 0644)
}

type loggedResponseBody struct {
	io.Reader
	io.Closer
}

type responseReadError struct{ err error }

func (r responseReadError) Read(_ []byte) (int, error) { return 0, r.err }
