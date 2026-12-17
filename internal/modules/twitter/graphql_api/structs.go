package graphql_api

import (
	"encoding/json"
	"time"
)

const (
	// snowflakeEpoch is the epoch of the tweet IDs (snowflakes) in milliseconds
	snowflakeEpoch = 1288834974657
	// firstSnowflakeID is an ID after the introduction of the snowflakes (2010-11-04),
	// which is higher than every sequential ID of the tweets before them
	firstSnowflakeID = 1 << 36
)

// TweetIDTime returns the creation time of a tweet from its ID.
// The IDs of tweets before the introduction of the snowflakes contain no time, false is returned for them
func TweetIDTime(tweetID int64) (time.Time, bool) {
	if tweetID < firstSnowflakeID {
		return time.Time{}, false
	}

	return time.UnixMilli(tweetID>>22 + snowflakeEpoch).UTC(), true
}

// MediaEntity is a media attachment of a tweet
type MediaEntity struct {
	ID        json.Number `json:"id_str"`
	Type      string      `json:"type"`
	MediaURL  string      `json:"media_url_https"`
	VideoInfo *struct {
		Variants []struct {
			Bitrate int    `json:"bitrate"`
			URL     string `json:"url"`
		} `json:"variants"`
	} `json:"video_info"`
}

// IsVideo returns if the media entity is a video or an animated GIF, which get both returned as video files
func (m MediaEntity) IsVideo() bool {
	return m.Type == "video" || m.Type == "animated_gif"
}

// HasVideoVariants returns if the downloadable files of the video are known.
// The media grid of the photo timeline is defined without them, the one of the search returns them
func (m MediaEntity) HasVideoVariants() bool {
	return m.VideoInfo != nil && len(m.VideoInfo.Variants) > 0
}

type SingleTweet struct {
	Tweet     *SingleTweet `json:"tweet"`
	RestID    json.Number  `json:"rest_id"`
	Tombstone *struct {
		Text struct {
			Text string `json:"text"`
			RTL  bool   `json:"rtl"`
		} `json:"text"`
	} `json:"tombstone"`
	Core struct {
		UserResults struct {
			Result *User `json:"result"`
		} `json:"user_results"`
	} `json:"core"`
	Details struct {
		CreatedAtMs int64 `json:"created_at_ms"`
	} `json:"details"`
	MediaEntities []MediaEntity `json:"media_entities2"`
}

// TweetData returns the actual tweet entry
func (s *SingleTweet) TweetData() *SingleTweet {
	// "__typename": "TweetWithVisibilityResults" wraps the actual tweet data into another tweet object
	// unsure if this is the case for more types currently
	if s == nil || s.Tweet == nil {
		return s
	} else {
		return s.Tweet
	}
}

// CreatedAt returns the creation time of the tweet.
// The tweets of the photo timeline don't contain a creation date, so it's read from the tweet ID in this case.
// Tweets before the introduction of the snowflakes are dated to the introduction (2010-11-04)
func (s *SingleTweet) CreatedAt() time.Time {
	if s.Details.CreatedAtMs > 0 {
		return time.UnixMilli(s.Details.CreatedAtMs).UTC()
	}

	id, _ := s.RestID.Int64()
	if createdAt, ok := TweetIDTime(id); ok {
		return createdAt
	}

	return time.UnixMilli(snowflakeEpoch).UTC()
}

// HasIncompleteMedia returns if the tweet contains videos without their downloadable files
func (s *SingleTweet) HasIncompleteMedia() bool {
	for _, mediaEntity := range s.MediaEntities {
		if mediaEntity.IsVideo() && !mediaEntity.HasVideoVariants() {
			return true
		}
	}

	return false
}

type TweetItemContent struct {
	Type         string `json:"__typename"`
	TweetResults struct {
		Result *SingleTweet `json:"result"`
	} `json:"tweet_results"`
}

type Tweet struct {
	EntryID string `json:"entry_id"`
	Item    struct {
		ItemContent TweetItemContent `json:"itemContent"`
	} `json:"item"`
}

// newTweet wraps the content of a timeline entry into the same structure as the items of the timeline modules
func newTweet(entryID string, itemContent TweetItemContent) *Tweet {
	tweet := &Tweet{EntryID: entryID}
	tweet.Item.ItemContent = itemContent

	return tweet
}

// Data returns the actual tweet of the timeline item, nil if the item contains no tweet
// (f.e. tweets which are blocked in our region or users and other items of a timeline)
func (tw *Tweet) Data() *SingleTweet {
	if tw == nil {
		return nil
	}

	return tw.Item.ItemContent.TweetResults.Result.TweetData()
}

type UserURL struct {
	DisplayURL  string `json:"display_url"`
	ExpandedURL string `json:"expanded_url"`
	URL         string `json:"url"`
	Indices     []int  `json:"indices,omitempty"`
}

type UserEntities struct {
	Description struct {
		URLs []UserURL `json:"urls"`
	} `json:"description"`
	URL struct {
		URLs []UserURL `json:"urls"`
	} `json:"url"`
}

type UserBirthdate struct {
	Day            int    `json:"day"`
	Month          int    `json:"month"`
	Year           int    `json:"year,omitempty"`
	Visibility     string `json:"visibility,omitempty"`
	YearVisibility string `json:"year_visibility,omitempty"`
}

// userUnavailableType is the type of the user results of suspended or otherwise unavailable users
const userUnavailableType = "UserUnavailable"

type User struct {
	ID       string      `json:"id"`
	RestID   json.Number `json:"rest_id"`
	TypeName string      `json:"__typename"`
	Core     struct {
		Name        string `json:"name"`
		ScreenName  string `json:"screen_name"`
		CreatedAtMs int64  `json:"created_at_ms,omitempty"`
	} `json:"core"`
	Privacy struct {
		Protected bool `json:"protected"`
	} `json:"privacy"`
	Location struct {
		Location string `json:"location"`
	} `json:"location"`
	LegacyExtendedProfile struct {
		Birthdate *UserBirthdate `json:"birthdate,omitempty"`
	} `json:"legacy_extended_profile"`
	ProfileBio struct {
		Description string       `json:"description,omitempty"`
		Entities    UserEntities `json:"entities"`
	} `json:"profile_bio"`
	RelationshipPerspectives struct {
		Following bool `json:"following"`
	} `json:"relationship_perspectives"`
	FollowRequestSent bool `json:"follow_request_sent"`
	// only set for unavailable users
	UnavailableReason  string `json:"unavailable_reason,omitempty"`
	UnavailableMessage struct {
		Text string `json:"text,omitempty"`
	} `json:"unavailable_message"`
}

// IsUnavailable returns if the user got suspended or is unavailable due to other reasons
func (u User) IsUnavailable() bool {
	return u.TypeName == userUnavailableType
}

// UnavailableInfo returns the reason twitter gives for unavailable users
func (u User) UnavailableInfo() string {
	if u.UnavailableMessage.Text != "" {
		return u.UnavailableMessage.Text
	}

	if u.UnavailableReason != "" {
		return u.UnavailableReason
	}

	return "unknown"
}

type UserInformation struct {
	responseErrors
	Data struct {
		User struct {
			Result User `json:"result"`
		} `json:"user_result_by_screen_name"`
	} `json:"data"`
}
