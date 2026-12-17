package graphql_api

import (
	http "github.com/bogdanfinn/fhttp"
	"net/url"
	"strings"
)

func (a *TwitterGraphQlAPI) apiGet(requestUrl string) (*http.Response, error) {
	req, err := http.NewRequest("GET", requestUrl, nil)
	if err != nil {
		return nil, err
	}

	return a.apiDo(req)
}

func (a *TwitterGraphQlAPI) apiPost(requestUrl string, values url.Values) (*http.Response, error) {
	req, err := http.NewRequest("POST", requestUrl, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, err
	}

	req.Header.Set("content-type", "application/x-www-form-urlencoded")

	return a.apiDo(req)
}

func (a *TwitterGraphQlAPI) apiDo(req *http.Request) (*http.Response, error) {
	// set the headers the web client sends with its API requests
	req.Header.Set("User-Agent", a.settings.UserAgent)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	req.Header.Set("Accept-Language", "en-US,en;q=0.5")

	if req.Header.Get("content-type") == "" {
		req.Header.Set("content-type", "application/json")
	}

	// the API is on a different host than the web client,
	// so the browsers add the origin and mark the requests as same-site
	req.Header.Set("Referer", "https://x.com/")
	req.Header.Set("Origin", "https://x.com")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "same-site")

	// the web client sends the token URL encoded ("%3D" instead of "="), the API accepts both forms
	req.Header.Set("authorization", "Bearer AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA")
	req.Header.Set("x-twitter-auth-type", "OAuth2Session")
	req.Header.Set("x-twitter-client-language", "en")
	req.Header.Set("x-twitter-active-user", "yes")

	// the web client sends the time zone of the browser
	if a.settings.Timezone != "" {
		req.Header.Set("timezone", a.settings.Timezone)
	}

	// set the csrf token header if available
	if csrfToken := a.cookieValue(req.URL, "ct0"); csrfToken != "" {
		req.Header.Set("x-csrf-token", csrfToken)
	}

	// generate and set x-client-transaction-id header
	txID, err := a.xTransactionIdHandler.GenerateTransactionId(
		req.Method, req.URL.Path, nil, "", "", 0, 0,
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-client-transaction-id", txID)

	return a.Session.Do(req)
}

// cookieValue returns the value of the cookie the session would send to the passed URL
func (a *TwitterGraphQlAPI) cookieValue(requestURL *url.URL, name string) string {
	for _, cookie := range a.Session.GetClient().GetCookies(requestURL) {
		if cookie.Name == name {
			return cookie.Value
		}
	}

	return ""
}
