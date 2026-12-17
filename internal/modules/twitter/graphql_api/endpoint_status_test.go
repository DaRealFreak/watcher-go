package graphql_api

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTwitterGraphQlAPI_StatusTweet(t *testing.T) {
	requireLiveSession(t)

	res, err := twitterAPI.StatusTweet("1734483472612462626")
	assert.New(t).NoError(err)
	assert.New(t).GreaterOrEqual(len(res.TweetEntries()), 1)
}

// The details of a tweet contain the replies to it in conversation modules,
// only the tweet itself has to be returned (the media of the replies must not be downloaded)
func TestStatusTweetReturnsOnlyTheTweetItself(t *testing.T) {
	status := &StatusTweet{}
	loadFixture(t, "tweet_detail.json", status)

	assert.Equal(t, []string{"2132163081526493577"}, tweetIDs(status.TweetEntries()))

	tweet := status.Tweet("2132163081526493577")
	require.NotNil(t, tweet)
	assert.False(t, tweet.Data().HasIncompleteMedia())
	assert.Len(t, tweet.DownloadItems(), 1)

	assert.Nil(t, status.Tweet("2132206588270436387"), "replies are not part of the status")
}

// TestStatusTweetTweetEntriesSkipsNonTweetEntries guards the
// `parseStatusGraphQLApi` panic: TweetDetail responses include cursor and
// conversation-module entries whose content has no tweet payload, and the old
// implementation nil-deref'd on Result.RestID for those entries.
func TestStatusTweetTweetEntriesSkipsNonTweetEntries(t *testing.T) {
	status := &StatusTweet{}
	require.NoError(t, json.Unmarshal([]byte(`{"data": {"threaded_conversation_with_injections_v2": {"instructions": [
		{"__typename": "TimelineAddEntries", "entries": [
			{"entry_id": "cursor-bottom-xyz", "content": {
				"__typename": "TimelineTimelineCursor", "cursor_type": "Bottom", "value": "xyz"}},
			{"entry_id": "tweet-deleted", "content": {"__typename": "TimelineTimelineItem", "itemContent": {
				"__typename": "TimelineTweet", "tweet_results": {}}}},
			{"entry_id": "tweet-1734483472612462626", "content": {"__typename": "TimelineTimelineItem", "itemContent": {
				"__typename": "TimelineTweet", "tweet_results": {"result": {"rest_id": "1734483472612462626"}}}}}
		]}
	]}}}`), status))

	var tweets []*Tweet
	assert.NotPanics(t, func() {
		tweets = status.TweetEntries()
	})

	assert.Len(t, tweets, 1)
	assert.Equal(t, "tweet-1734483472612462626", tweets[0].EntryID)

	// responses without the conversation (f.e. after an API error) contain no tweets
	assert.Empty(t, (&StatusTweet{}).TweetEntries())
}
