package graphql_api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nasaUserID is the ID of the author of the tweets in the timeline fixtures
const nasaUserID = "11348282"

// loadFixture unmarshals a response of the API, which got captured 2026-12 and reduced to a few entries
func loadFixture(t *testing.T, name string, target interface{}) {
	t.Helper()

	content, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(content, target))
}

func tweetIDs(tweets []*Tweet) (ids []string) {
	for _, tweet := range tweets {
		ids = append(ids, tweet.Data().RestID.String())
	}

	return ids
}

// The video timeline returns its tweets as single entries with all details of the tweets
func TestUserVideoTimeline(t *testing.T) {
	timeline := &TwitterUserTimeline{}
	loadFixture(t, "user_video_timeline.json", timeline)

	tweets := timeline.TweetEntries(nasaUserID)
	require.Equal(t, []string{"2132163081526493577", "2131478582140494288"}, tweetIDs(tweets))

	assert.Empty(t, timeline.TweetEntries("1"), "tweets of other users have to be ignored")
	assert.Equal(t, "DAABCgABHZtNX____-wKAAIdVaT01tbBkQgAAwAAAAIAAA", timeline.BottomCursor())
	assert.Empty(t, timeline.TombstoneEntries())
	assert.Zero(t, timeline.NilItemCount())

	assert.Equal(t, time.UnixMilli(1797182266000).UTC(), tweets[0].Data().CreatedAt())
	assert.False(t, tweets[0].Data().HasIncompleteMedia())

	// the variant with the highest bitrate is downloaded, the playlist (without bitrate) is ignored
	items := tweets[0].DownloadItems()
	require.Len(t, items, 1)
	assert.Equal(t, "2132163081526493577", items[0].ItemID)
	assert.Equal(t, "NASA", items[0].DownloadTag)
	assert.Equal(t, "2132163081526493577_11348282_1_JgF_xRMQeu6kIza0.mp4", items[0].FileName)
	assert.Equal(t,
		"https://video.twimg.com/amplify_video/2132162894628290560/vid/avc1/1920x1080/JgF_xRMQeu6kIza0.mp4?tag=16",
		items[0].FileURI,
	)
}

// The photo timeline returns its tweets as items of a grid module, which contain no creation date
func TestUserPhotoTimeline(t *testing.T) {
	timeline := &TwitterUserTimeline{}
	loadFixture(t, "user_photo_timeline.json", timeline)

	tweets := timeline.TweetEntries(nasaUserID)
	require.Equal(t,
		[]string{"2133232115403628798", "2132963448946307412", "2130415726422802618"},
		tweetIDs(tweets),
	)

	assert.Equal(t, "DAAHCgABHZtNWxT___8LAAIAAAATMjEyODIzODU3MTg0ODg4NDQ1NwgAAwAAAAIAAA", timeline.BottomCursor())

	// the creation date is read from the tweet ID, the search for older tweets depends on it
	assert.Equal(t, time.Date(2026, time.December, 16, 16, 5, 44, 505000000, time.UTC), tweets[0].Data().CreatedAt())

	// all photos of a tweet are downloaded in their original size
	items := tweets[2].DownloadItems()
	require.Len(t, items, 3)
	assert.Equal(t, "2130415726422802618_11348282_1_HZDBziQXsAEMi2D.jpg", items[0].FileName)
	assert.Equal(t, "https://pbs.twimg.com/media/HZDBziQXsAEMi2D.jpg?format=jpg&name=orig", items[0].FileURI)
	assert.Equal(t, "2130415726422802618_11348282_3_HZDB0AEWwAEOQC8.jpg", items[2].FileName)
	assert.Equal(t, "https://pbs.twimg.com/media/HZDB0AEWwAEOQC8.jpg?format=jpg&name=orig", items[2].FileURI)
}

// The following pages of the photo timeline add their tweets to the grid module of the first page
func TestUserPhotoTimelineFollowingPage(t *testing.T) {
	timeline := &TwitterUserTimeline{}
	loadFixture(t, "user_photo_timeline_page2.json", timeline)

	assert.Equal(t,
		[]string{"2127782287756386468", "2127445862754222188"},
		tweetIDs(timeline.TweetEntries(nasaUserID)),
	)
	assert.Equal(t, "DAAHCgABHZtNWxT___4LAAIAAAATMjEyMzA5Mjk3MjI5NjE2MzQ0MwgAAwAAAAIAAA", timeline.BottomCursor())
}

// Tweets of a media grid can be returned with videos and GIFs without their files (the photo timeline is defined
// without them). They must not be downloaded as photo or crash the download, the tweet details are requested instead.
func TestGridTweetWithVideoHasIncompleteMedia(t *testing.T) {
	tweet := &Tweet{}
	require.NoError(t, json.Unmarshal([]byte(`{"entry_id": "profile-photo-grid-0-tweet-5", "item": {
		"itemContent": {"__typename": "TimelineTweet", "display_type": "MediaGrid", "tweet_results": {"result": {
			"__typename": "Tweet", "rest_id": "5",
			"core": {"user_results": {"result": {"rest_id": "7", "core": {"screen_name": "author"}}}},
			"media_entities2": [
				{"id_str": "1", "type": "photo", "media_url_https": "https://pbs.twimg.com/media/photo.png"},
				{"id_str": "2", "type": "animated_gif", "media_url_https": "https://pbs.twimg.com/tweet_video_thumb/gif.jpg",
					"video_info": {"duration_millis": 0}},
				{"id_str": "3", "type": "video", "media_url_https": "https://pbs.twimg.com/media/video.jpg"}
			]
		}}}
	}}`), tweet))

	assert.True(t, tweet.Data().HasIncompleteMedia())

	items := tweet.DownloadItems()
	require.Len(t, items, 1)
	assert.Equal(t, "5_7_1_photo.png", items[0].FileName)
	assert.Equal(t, "https://pbs.twimg.com/media/photo.png?format=png&name=orig", items[0].FileURI)
}

// Timelines contain entries without (usable) tweets, which must not break the parsing of the other tweets
func TestTimelineEntriesWithoutTweets(t *testing.T) {
	timeline := &Timeline{}
	require.NoError(t, json.Unmarshal([]byte(`{"instructions": [
		{"__typename": "TimelineAddEntries", "entries": [
			{"entry_id": "tweet-1", "content": {"__typename": "TimelineTimelineItem", "itemContent": {
				"__typename": "TimelineTweet", "tweet_results": {"result": {
					"__typename": "TweetWithVisibilityResults", "tweet": {"__typename": "Tweet", "rest_id": "1"}}}}}},
			{"entry_id": "tweet-2", "content": {"__typename": "TimelineTimelineItem", "itemContent": {
				"__typename": "TimelineTweet", "tweet_results": {"result": {
					"__typename": "TweetTombstone", "tombstone": {"text": {"text": "withheld"}}}}}}},
			{"entry_id": "tweet-3", "content": {"__typename": "TimelineTimelineItem", "itemContent": {
				"__typename": "TimelineTweet", "tweet_results": {}}}},
			{"entry_id": "grid", "content": {"__typename": "TimelineTimelineModule", "items": [
				null,
				{"entry_id": "grid-tweet-4", "item": {"itemContent": {"tweet_results": {"result": {"rest_id": "4"}}}}}
			]}},
			{"entry_id": "cursor-bottom-1", "content": {
				"__typename": "TimelineTimelineCursor", "cursor_type": "Bottom", "value": "next"}}
		]}
	]}`), timeline))

	// the tweet of visibility results is unwrapped, the tombstone has no ID but is still a tweet result
	assert.Equal(t, []string{"1", "", "4"}, tweetIDs(timeline.TweetEntries()))
	assert.Len(t, timeline.TombstoneEntries(), 1)
	assert.Equal(t, 1, timeline.NilItemCount())
	assert.Equal(t, "next", timeline.BottomCursor())
}

// The media search returns its tweets as items of a grid module like the photo timeline,
// but with the creation date and the files of the videos (fixtures: responses captured 2026-12)
func TestSearchTimeline(t *testing.T) {
	search := &SearchTimelineData{}
	loadFixture(t, "search_timeline.json", search)

	tweets := search.TweetEntries(nasaUserID)
	require.Equal(t,
		[]string{"2132853825924993370", "2132163081526493577", "2131513609939272163"},
		tweetIDs(tweets),
	)

	assert.NoError(t, search.requestError())
	assert.Equal(t, "search-cursor-bottom-page-1", search.BottomCursor())
	assert.Equal(t, time.UnixMilli(1797346953000).UTC(), tweets[0].Data().CreatedAt())

	for _, tweet := range tweets {
		assert.False(t, tweet.Data().HasIncompleteMedia())
	}

	video := tweets[1].DownloadItems()
	require.Len(t, video, 1)
	assert.Equal(t, "2132163081526493577_11348282_1_JgF_xRMQeu6kIza0.mp4", video[0].FileName)

	// GIFs are returned as video files
	gif := tweets[2].DownloadItems()
	require.Len(t, gif, 1)
	assert.Equal(t, "https://video.twimg.com/tweet_video/HZSSEogXkAAPfP3.mp4", gif[0].FileURI)
}

// The following pages of the search add their tweets to the module of the first page and replace its cursors
func TestSearchTimelineFollowingPage(t *testing.T) {
	search := &SearchTimelineData{}
	loadFixture(t, "search_timeline_page2.json", search)

	assert.Equal(t,
		[]string{"1964688048483963110", "1644040425731158041"},
		tweetIDs(search.TweetEntries(nasaUserID)),
	)
	assert.Equal(t, "search-cursor-bottom-page-2", search.BottomCursor())

	// the replaced cursor is the valid one, even if the page doesn't add the cursor itself (again)
	timeline := &Timeline{}
	require.NoError(t, json.Unmarshal([]byte(`{"instructions": [
		{"__typename": "TimelineAddEntries", "entries": [{"entry_id": "cursor-bottom-0", "content": {
			"__typename": "TimelineTimelineCursor", "cursor_type": "Bottom", "value": "added"}}]},
		{"__typename": "TimelineReplaceEntry", "entry_id_to_replace": "cursor-top-0", "entry": {"content": {
			"__typename": "TimelineTimelineCursor", "cursor_type": "Top", "value": "top"}}},
		{"__typename": "TimelineReplaceEntry", "entry_id_to_replace": "cursor-bottom-0", "entry": {"content": {
			"__typename": "TimelineTimelineCursor", "cursor_type": "Bottom", "value": "replaced"}}}
	]}`), timeline))
	assert.Equal(t, "replaced", timeline.BottomCursor())
}

// The search is limited to the days since the current item of a tracked item, whose date is read from its ID.
// A wrong date would exclude new tweets from the search (or return every tweet of the user again).
func TestSearchRawQuery(t *testing.T) {
	until := time.Date(2026, time.December, 18, 0, 0, 0, 0, time.UTC)

	// tweet of 2026-12-11 19:57 UTC, which is the next day already in time zones ahead of UTC
	since, ok := TweetIDTime(2131478582140494288)
	require.True(t, ok)
	assert.Equal(t, "(from:NASA) until:2026-12-18 since:2026-12-11 filter:links", searchRawQuery("NASA", since, until))
	assert.Equal(t,
		"(from:NASA) until:2026-12-18 since:2026-12-11 filter:links",
		searchRawQuery("NASA", since.In(time.FixedZone("UTC+8", 8*60*60)), until),
	)

	// items without current item and IDs before the introduction of the snowflakes (which contain no time)
	// are not limited
	for _, tweetID := range []int64{0, 29700859247} {
		since, ok = TweetIDTime(tweetID)
		assert.False(t, ok)
		assert.Equal(t, "(from:NASA) until:2026-12-18 filter:links", searchRawQuery("NASA", since, until))
	}
}

// Suspended accounts are not allowed to search anymore, the API returns the reason with a 200 status code
// and without a timeline. This has to be an error instead of a search without results,
// which would be handled like "no older tweets exist".
func TestSearchDeniedForSuspendedAccount(t *testing.T) {
	search := &SearchTimelineData{}
	loadFixture(t, "search_account_suspended.json", search)

	assert.Nil(t, search.timeline())
	assert.Empty(t, search.TweetEntries())
	assert.Empty(t, search.BottomCursor())

	var suspendedErr AccountSuspendedError
	assert.ErrorAs(t, search.requestError(), &suspendedErr)

	// other errors are returned as they are
	var apiErrors GraphQLErrors
	assert.ErrorAs(t,
		responseErrors{Errors: []GraphQLError{{Message: "Internal: Unspecified"}}}.requestError(),
		&apiErrors,
	)
	assert.NoError(t, responseErrors{}.requestError())
}
