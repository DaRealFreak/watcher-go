package deviantart

import (
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DaRealFreak/watcher-go/internal/models"
	"github.com/DaRealFreak/watcher-go/internal/modules/deviantart/napi"
	fhttp "github.com/bogdanfinn/fhttp"
	"github.com/stretchr/testify/require"
)

type failingLogBody struct {
	data   io.Reader
	err    error
	closed bool
}

func (b *failingLogBody) Read(p []byte) (int, error) {
	if b.data != nil {
		n, err := b.data.Read(p)
		if err != io.EOF {
			return n, err
		}
		b.data = nil
		return n, b.err
	}
	return 0, b.err
}
func (b *failingLogBody) Close() error { b.closed = true; return nil }

func readRequestLogs(t *testing.T, dir string) string {
	t.Helper()
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	var content strings.Builder
	for _, file := range files {
		if file.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, file.Name()))
		require.NoError(t, err)
		content.Write(data)
	}
	return content.String()
}

func TestProfileRequestDumpsTransportErrorsAndProxy(t *testing.T) {
	s := &profileSession{request: func(_, uri string) (*fhttp.Response, error) {
		return nil, &url.Error{Op: "Get", URL: uri, Err: io.EOF}
	}}
	m := newProfileModule(t, s)
	m.settings.Loop = false
	m.nAPI.Logger = napi.NewRequestLogger(t.TempDir())
	_, err := m.extractCsrfToken(&models.TrackedItem{URI: "https://www.deviantart.com/example"})
	require.ErrorIs(t, err, io.EOF)
	logs := readRequestLogs(t, m.nAPI.Logger.Dir)
	require.Contains(t, logs, "https://www.deviantart.com/example")
	require.Contains(t, logs, "EOF")
	require.Contains(t, logs, "https://broken.example:89")
	require.Contains(t, logs, "Elapsed:")
	require.NotContains(t, logs, "secret")
}

func TestAPIRequestDumpsTransportErrors(t *testing.T) {
	s := &profileSession{request: func(_, uri string) (*fhttp.Response, error) {
		return nil, &url.Error{Op: "Get", URL: uri, Err: io.EOF}
	}}
	m := newProfileModule(t, s)
	m.nAPI.Logger = napi.NewRequestLogger(t.TempDir())
	_, err := m.nAPI.UserInfo("example", "")
	require.ErrorIs(t, err, io.EOF)
	logs := readRequestLogs(t, m.nAPI.Logger.Dir)
	require.Contains(t, logs, "EOF")
	require.Contains(t, logs, "https://broken.example:89")
}

func TestRequestDumpPreservesBodyReadErrorAndClose(t *testing.T) {
	bodyErr := errors.New("response interrupted")
	for _, tc := range []struct {
		name    string
		body    string
		readErr error
		wantErr error
	}{
		{"empty failure", "", bodyErr, bodyErr},
		{"partial failure", "partial body", bodyErr, bodyErr},
		{"success", "complete body", io.EOF, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &failingLogBody{data: strings.NewReader(tc.body), err: tc.readErr}
			logger := napi.NewRequestLogger(t.TempDir())
			req, err := fhttp.NewRequest("GET", "https://www.deviantart.com/example", nil)
			require.NoError(t, err)
			resp := profileResponse(body)
			logger.LogResponse(req, resp, "", nil)
			content, err := io.ReadAll(resp.Body)
			require.Equal(t, tc.body, string(content))
			require.ErrorIs(t, err, tc.wantErr)
			require.NoError(t, resp.Body.Close())
			require.True(t, body.closed, "logging must retain the original body closer (proxy budget release)")
		})
	}
}

func TestRequestDumpSessionsKeepPreviousLogs(t *testing.T) {
	dir := t.TempDir()
	first := napi.NewRequestLogger(dir)
	second := napi.NewRequestLogger(dir)
	require.NotNil(t, first)
	require.NotNil(t, second)
	require.NotEqual(t, first.Dir, second.Dir)
	req, err := fhttp.NewRequest("GET", "https://www.deviantart.com/example", nil)
	require.NoError(t, err)
	first.LogRequest(req, "")
	second.LogRequest(req, "")
	require.Contains(t, readRequestLogs(t, first.Dir), req.URL.String())
	require.Contains(t, readRequestLogs(t, second.Dir), req.URL.String())
}
