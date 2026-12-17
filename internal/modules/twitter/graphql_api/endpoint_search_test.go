package graphql_api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTwitterGraphQlAPI_Search(t *testing.T) {
	requireLiveSession(t)

	untilDate := time.Date(2022, time.Month(1), 2, 0, 0, 0, 0, time.UTC)
	res, err := twitterAPI.Search("anybrody", time.Time{}, untilDate, "")
	assert.New(t).NoError(err)
	assert.New(t).Equal(20, len(res.TweetEntries()))
}
