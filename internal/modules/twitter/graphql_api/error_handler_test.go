package graphql_api

import (
	"io"
	"net/url"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
	"github.com/stretchr/testify/assert"
)

// The API answers a rejected x-client-transaction-id and an unknown query ID both with a 404 status code,
// only the response body tells them apart (bodies observed 2026-12). Mixing them up retries
// requests which can't succeed or reports the wrong cause.
func TestTwitterErrorHandlerClassifies404Responses(t *testing.T) {
	tests := []struct {
		name string
		uri  string
		body string
		want error
	}{
		{
			name: "rejected transaction id",
			uri:  "https://api.x.com/graphql/4wKDHuoq6WAjrJg21z5VAg/SearchByRawQuery?variables=%7B%7D",
			body: "",
			want: SessionRefreshError{},
		},
		{
			name: "unknown query id",
			uri:  "https://api.x.com/graphql/AAAAAAAAAAAAAAAAAAAAAA/SearchByRawQuery?variables=%7B%7D",
			body: `{"message":"Query not found"}`,
			want: QueryNotFoundError{},
		},
		{
			name: "deleted media",
			uri:  "https://pbs.twimg.com/media/deleted.jpg",
			body: "",
			want: DeletedMediaError{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requestURL, err := url.Parse(tt.uri)
			assert.NoError(t, err)

			err, fatal := TwitterErrorHandler{}.CheckResponse(&http.Response{
				StatusCode: 404,
				Body:       io.NopCloser(strings.NewReader(tt.body)),
				Request:    &http.Request{URL: requestURL},
			})

			assert.Equal(t, tt.want, err)
			// neither can be solved by sending the same request again
			assert.True(t, fatal)
		})
	}
}
