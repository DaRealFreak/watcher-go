package twitter

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/DaRealFreak/watcher-go/internal/modules/twitter/graphql_api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestTweet returns a tweet with a video, which has its files only if it's not returned by a media grid
func newTestTweet(t *testing.T, id int64, fromMediaGrid bool) *graphql_api.Tweet {
	t.Helper()

	videoInfo := `{"variants": [{"bitrate": 832000, "url": "https://video.twimg.com/video.mp4"}]}`
	if fromMediaGrid {
		videoInfo = `{"duration_millis": 1000}`
	}

	tweet := &graphql_api.Tweet{}
	require.NoError(t, json.Unmarshal([]byte(fmt.Sprintf(
		`{"item": {"itemContent": {"tweet_results": {"result": {"rest_id": "%d", "media_entities2": [
			{"type": "video", "media_url_https": "https://pbs.twimg.com/media/preview.jpg", "video_info": %s}
		]}}}}}`, id, videoInfo,
	)), tweet))

	return tweet
}

// The photo and the video timeline of a user overlap (f.e. tweets with photos and videos) and only one of them
// returns the files of the videos. Every new tweet has to be downloaded once, with its videos and in the
// order of the tweets, since the last downloaded tweet becomes the current item of the tracked item.
func TestTweetCollectionMergesTimelines(t *testing.T) {
	collection := newTweetCollection(10)

	// video timeline: didn't reach the current item
	assert.False(t, collection.add([]*graphql_api.Tweet{
		newTestTweet(t, 14, false),
		newTestTweet(t, 12, false),
	}))

	// photo timeline: contains the same tweets without the video files and reaches the current item
	assert.True(t, collection.add([]*graphql_api.Tweet{
		newTestTweet(t, 14, true),
		newTestTweet(t, 13, true),
		newTestTweet(t, 10, true),
		newTestTweet(t, 9, true),
	}))

	// the details of a tweet replace the version of the media grid
	assert.False(t, collection.add([]*graphql_api.Tweet{newTestTweet(t, 13, false)}))

	tweets := collection.sorted()
	require.Len(t, tweets, 3)

	for index, expectedID := range []int64{12, 13, 14} {
		assert.Equal(t, expectedID, tweetID(tweets[index]))
		assert.False(t, tweets[index].Data().HasIncompleteMedia(), "tweet %d lost its video files", expectedID)
	}
}
