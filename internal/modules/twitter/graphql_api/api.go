// Package graphql_api is the implementation of the public API (be aware it's against Twitters ToS to use it)
package graphql_api

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/DaRealFreak/watcher-go/internal/http/tls_session"
	"github.com/DaRealFreak/watcher-go/internal/modules/twitter/graphql_api/x_transaction_id"
	"github.com/DaRealFreak/watcher-go/internal/modules/twitter/graphql_api/xpff"
	"github.com/DaRealFreak/watcher-go/internal/modules/twitter/twitter_settings"
	"github.com/DaRealFreak/watcher-go/internal/raven"
	http "github.com/bogdanfinn/fhttp"
	"io"
	"net/url"
	"time"

	watcherHttp "github.com/DaRealFreak/watcher-go/internal/http"
	"golang.org/x/time/rate"
	"log/slog"
)

const CookieAuth = "auth_token"

// maxSessionRefreshes is the amount of times a request is retried with a refreshed session,
// before a rejected x-client-transaction-id is treated as an error
const maxSessionRefreshes = 3

// TwitterGraphQlAPI contains all required items to communicate with the GraphQL API
type TwitterGraphQlAPI struct {
	settings               twitter_settings.TwitterSettings
	xTransactionIdHandler  *x_transaction_id.XTransactionIdHandler
	xpffHandler            *xpff.Handler
	authTokenFallbackIndex int
	moduleKey              string
	Session                watcherHttp.TlsClientSessionInterface
	rateLimiter            *rate.Limiter
	ctx                    context.Context
}

// NewTwitterAPI returns the settings of the Twitter API
func NewTwitterAPI(moduleKey string, settings twitter_settings.TwitterSettings, proxySettings *watcherHttp.ProxySettings) *TwitterGraphQlAPI {
	graphQLSession := tls_session.NewTlsClientSession(moduleKey, TwitterErrorHandler{})
	raven.CheckError(graphQLSession.SetProxy(proxySettings))

	return &TwitterGraphQlAPI{
		settings:               settings,
		xTransactionIdHandler:  x_transaction_id.NewXTransactionIdHandler(graphQLSession, settings),
		authTokenFallbackIndex: 0,
		moduleKey:              moduleKey,
		Session:                graphQLSession,
		rateLimiter:            rate.NewLimiter(rate.Every(5000*time.Millisecond), 1),
		ctx:                    context.Background(),
	}
}

// SetCookies adds the passed cookies to both sessions, the graphql and the x-transaction id session
func (a *TwitterGraphQlAPI) SetCookies(cookies []*http.Cookie) {
	requestUrl, _ := url.Parse("https://x.com/")
	a.Session.GetClient().SetCookies(
		requestUrl,
		cookies,
	)
}

// mapAPIResponse maps the API response into the passed APIResponse type.
// Always closes res.Body so the global proxy connection budget slot is
// released even on parse / status errors.
func (a *TwitterGraphQlAPI) mapAPIResponse(res *http.Response, apiRes interface{}) (err error) {
	defer func() { _ = res.Body.Close() }()

	out, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}

	content := string(out)

	if res.StatusCode >= 400 {
		var apiErr TwitterError

		if err = json.Unmarshal([]byte(content), &apiErr); err == nil {
			return apiErr
		}

		return fmt.Errorf(`unknown error response: "%s"`, content)
	}

	// unmarshal the request content into the response struct
	if err = json.Unmarshal([]byte(content), &apiRes); err != nil {
		return err
	}

	return nil
}

// applyRateLimit waits until the leaky bucket can pass another request again
func (a *TwitterGraphQlAPI) applyRateLimit() {
	raven.CheckError(a.rateLimiter.Wait(a.ctx))
}

func (a *TwitterGraphQlAPI) handleGetRequest(apiRequestURL string, values url.Values) (*http.Response, error) {
	requestURL, _ := url.Parse(apiRequestURL)
	existingValues := requestURL.Query()

	for key, group := range values {
		for _, value := range group {
			existingValues.Add(key, value)
		}
	}

	requestURL.RawQuery = existingValues.Encode()

	return a.handleRequest(requestURL.String(), func() (*http.Response, error) {
		return a.apiGet(requestURL.String())
	})
}

func (a *TwitterGraphQlAPI) handlePostRequest(apiRequestURL string, values url.Values) (*http.Response, error) {
	return a.handleRequest(apiRequestURL, func() (*http.Response, error) {
		return a.apiPost(apiRequestURL, values)
	})
}

// handleRequest sends the request and retries it after recovering from a terminated session
// (fallback auth token) or a rejected x-client-transaction-id (session refresh)
func (a *TwitterGraphQlAPI) handleRequest(requestURL string, send func() (*http.Response, error)) (*http.Response, error) {
	sessionRefreshes := 0

	for {
		res, err := send()

		switch err.(type) {
		case SessionTerminatedError:
			// try to use a fallback auth token if available
			if a.authTokenFallbackIndex >= len(a.settings.FallbackAuthTokens) {
				return res, err
			}

			// inform user about the session termination
			slog.Warn(fmt.Sprintf("received 401 status code for URI \"%s\", session got probably terminated",
				requestURL), "module", a.moduleKey)

			a.useFallbackAuthToken()
		case SessionRefreshError:
			if sessionRefreshes >= maxSessionRefreshes {
				return res, fmt.Errorf("%w (URI \"%s\", still rejected after %d session refreshes)",
					err, requestURL, sessionRefreshes)
			}
			sessionRefreshes++

			slog.Warn(fmt.Sprintf(
				"received 404 status code with an empty response for URI \"%s\", "+
					"the x-client-transaction-id got most likely rejected, refreshing the session (%d/%d)",
				requestURL, sessionRefreshes, maxSessionRefreshes), "module", a.moduleKey)

			if err = a.InitializeSession(); err != nil {
				return nil, err
			}
		default:
			return res, err
		}
	}
}

// useFallbackAuthToken replaces the auth token of the session with the next fallback auth token
func (a *TwitterGraphQlAPI) useFallbackAuthToken() {
	twitterURL, _ := url.Parse("https://x.com")
	authCookie := &http.Cookie{Name: CookieAuth}

	for _, cookie := range a.Session.GetCookies(twitterURL) {
		if cookie.Name == CookieAuth {
			authCookie = cookie
			break
		}
	}

	authCookie.Value = a.settings.FallbackAuthTokens[a.authTokenFallbackIndex]
	a.authTokenFallbackIndex++

	// update cookie with new value for the session
	a.Session.SetCookies(twitterURL, []*http.Cookie{authCookie})
}

func (a *TwitterGraphQlAPI) InitializeSession() error {
	err := a.xTransactionIdHandler.ExtractAnimationKey()
	if err != nil {
		return err
	}

	return nil
}
