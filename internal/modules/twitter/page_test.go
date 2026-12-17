package twitter

import (
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/DaRealFreak/watcher-go/internal/models"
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

// searchPage is a page of search results in a test
type searchPage struct {
	tweets []*graphql_api.Tweet
	cursor string
}

func (p *searchPage) TweetEntries(_ ...string) []*graphql_api.Tweet { return p.tweets }
func (p *searchPage) TombstoneEntries() []*graphql_api.Tweet        { return nil }
func (p *searchPage) BottomCursor() string                          { return p.cursor }
func (p *searchPage) NilItemCount() int                             { return 0 }

// The search returns its results in no chronological order and ends with an empty page, which still has a cursor.
// Results which are older than the current item must not end the search (the following results can be newer),
// and the search has to come to an end after it found all tweets.
func TestCollectSearchedTweetsFromUnorderedResults(t *testing.T) {
	// ID of a tweet of the passed day of 2026-01 (the IDs of the tweets contain their creation time)
	day := func(dayOfMonth int) int64 {
		return (time.Date(2026, time.January, dayOfMonth, 12, 0, 0, 0, time.UTC).UnixMilli() - 1288834974657) << 22
	}

	// order of the search results, the tweets of the days 1 and 2 are not newer than the current item
	results := []int64{day(7), day(2), day(5), day(1), day(6), day(3), day(4)}

	const pageSize = 2

	requests := 0
	search := func(untilDate time.Time, cursor string) (graphql_api.TimelineInterface, error) {
		requests++
		require.Less(t, requests, 50, "the search doesn't come to an end")

		var matching []*graphql_api.Tweet

		for _, id := range results {
			if createdAt, _ := graphql_api.TweetIDTime(id); createdAt.Before(untilDate) {
				matching = append(matching, newTestTweet(t, id, false))
			}
		}

		page, _ := strconv.Atoi(cursor)
		start := min(page*pageSize, len(matching))
		end := min(start+pageSize, len(matching))

		return &searchPage{tweets: matching[start:end], cursor: strconv.Itoa(page + 1)}, nil
	}

	// the timelines returned only the tweet of day 8, the current item is the tweet of day 2
	collection := newTweetCollection(day(2))
	collection.add([]*graphql_api.Tweet{newTestTweet(t, day(8), false)})

	module := NewBareModule().ModuleInterface.(*twitter)

	skipItem, err := module.collectSearchedTweets(
		&models.TrackedItem{}, "7", "author", nextDay(time.Date(2026, time.January, 8, 12, 0, 0, 0, time.UTC)),
		search, collection,
	)
	require.NoError(t, err)
	assert.False(t, skipItem)

	var collected []int64
	for _, tweet := range collection.sorted() {
		collected = append(collected, tweetID(tweet))
	}

	assert.Equal(t, []int64{day(3), day(4), day(5), day(6), day(7), day(8)}, collected)
}
