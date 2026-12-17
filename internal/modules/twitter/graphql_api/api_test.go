package graphql_api

import (
	"os"
	"testing"

	"github.com/DaRealFreak/watcher-go/internal/modules/twitter/twitter_settings"
	http "github.com/bogdanfinn/fhttp"
)

// nolint: gochecknoglobals
var twitterAPI *TwitterGraphQlAPI

// TestMain is the constructor for the test functions to use a shared API instance
// to prevent multiple logins for every test. Live initialization is skipped when no
// TWITTER_AUTH_COOKIE is provided so that offline tests in this package (e.g. the
// profile formatting test) can still run without network access.
func TestMain(m *testing.M) {
	// initialize the shared API instance
	twitterAPI = NewTwitterAPI("twitter API", twitter_settings.TwitterSettings{
		UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:138.0) Gecko/20100101 Firefox/138.0",
	}, nil)

	if os.Getenv("TWITTER_AUTH_COOKIE") != "" {
		twitterAPI.SetCookies([]*http.Cookie{
			{
				Name:   "auth_token",
				Value:  os.Getenv("TWITTER_AUTH_COOKIE"),
				MaxAge: 0,
			},
		})

		if os.Getenv("TWITTER_SESSION_COOKIE") != "" {
			twitterAPI.SetCookies([]*http.Cookie{
				{
					Name:   "ct0",
					Value:  os.Getenv("TWITTER_SESSION_COOKIE"),
					MaxAge: 0,
				},
			})
		}

		if err := twitterAPI.InitializeSession(); err != nil {
			panic(err)
		}
	}

	// run the unit tests
	os.Exit(m.Run())
}

// requireLiveSession skips tests, which send requests to the API, if no session got configured for them
func requireLiveSession(t *testing.T) {
	t.Helper()

	if os.Getenv("TWITTER_AUTH_COOKIE") == "" {
		t.Skip("TWITTER_AUTH_COOKIE is not set, skipping test against the live API")
	}
}
