package graphql_api

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTwitterGraphQlAPI_UserMediaTimelines(t *testing.T) {
	requireLiveSession(t)

	photos, err := twitterAPI.UserPhotoTimeline("NASA", "")
	assert.New(t).NoError(err)
	assert.New(t).GreaterOrEqual(len(photos.TweetEntries(nasaUserID)), 1)

	videos, err := twitterAPI.UserVideoTimeline("NASA", "")
	assert.New(t).NoError(err)
	assert.New(t).GreaterOrEqual(len(videos.TweetEntries(nasaUserID)), 1)
}

func TestTwitterGraphQlAPI_UserByUsername(t *testing.T) {
	requireLiveSession(t)

	res, err := twitterAPI.UserByUsername("NASA")
	assert.New(t).NoError(err)
	assert.New(t).Equal(nasaUserID, res.Data.User.Result.RestID.String())
}

func TestTwitterGraphQlAPI_ScreenNameByUserID(t *testing.T) {
	requireLiveSession(t)

	screenName, err := twitterAPI.ScreenNameByUserID(nasaUserID)
	assert.New(t).NoError(err)
	assert.New(t).Equal("NASA", screenName)
}
