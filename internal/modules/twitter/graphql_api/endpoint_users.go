package graphql_api

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/DaRealFreak/watcher-go/internal/models"
	"github.com/DaRealFreak/watcher-go/pkg/fp"
)

// timelinePageSize is the amount of tweets the web client requests per page of a timeline
const timelinePageSize = 20

// TwitterUserTimeline is the response of the media timelines of a user,
// the web client splits the media of a user into a photo and a video timeline
type TwitterUserTimeline struct {
	responseErrors
	Data struct {
		User struct {
			Result struct {
				PhotoTimeline struct {
					Timeline *Timeline `json:"timeline"`
				} `json:"profile_user_photo_timeline"`
				VideoTimeline struct {
					Timeline *Timeline `json:"timeline"`
				} `json:"profile_user_video_timeline"`
			} `json:"result"`
		} `json:"user_result_by_screen_name"`
	} `json:"data"`
}

// timeline returns the timeline of the response, every response contains only the requested one
func (t *TwitterUserTimeline) timeline() *Timeline {
	if t == nil {
		return nil
	}

	if t.Data.User.Result.PhotoTimeline.Timeline != nil {
		return t.Data.User.Result.PhotoTimeline.Timeline
	}

	return t.Data.User.Result.VideoTimeline.Timeline
}

// TweetEntries returns all tweet entries from the entries in the timeline response
func (t *TwitterUserTimeline) TweetEntries(userIDs ...string) (tweets []*Tweet) {
	return t.timeline().TweetEntries(userIDs...)
}

func (t *TwitterUserTimeline) TombstoneEntries() (tweets []*Tweet) {
	return t.timeline().TombstoneEntries()
}

func (t *TwitterUserTimeline) NilItemCount() int {
	return t.timeline().NilItemCount()
}

// BottomCursor checks for the next cursor in the timeline response
func (t *TwitterUserTimeline) BottomCursor() string {
	return t.timeline().BottomCursor()
}

// DownloadItems returns the normalized DownloadQueueItems from the tweet objects.
// Videos without known files (see HasIncompleteMedia) are skipped
func (tw *Tweet) DownloadItems() (items []*models.DownloadQueueItem) {
	tweet := tw.Data()
	if tweet == nil {
		return items
	}

	var authorID, authorName string
	if author := tweet.Core.UserResults.Result; author != nil {
		authorID = author.RestID.String()
		authorName = author.Core.ScreenName
	}

	for index, mediaEntry := range tweet.MediaEntities {
		var fileURI string

		if mediaEntry.IsVideo() {
			if !mediaEntry.HasVideoVariants() {
				continue
			}

			highestBitRateIndex := 0
			highestBitRate := 0
			for bitRateIndex, variant := range mediaEntry.VideoInfo.Variants {
				if variant.Bitrate >= highestBitRate {
					highestBitRateIndex = bitRateIndex
					highestBitRate = variant.Bitrate
				}
			}

			fileURI = mediaEntry.VideoInfo.Variants[highestBitRateIndex].URL
		} else {
			fileType := strings.TrimLeft(fp.GetFileExtension(mediaEntry.MediaURL), ".")
			fileURI = mediaEntry.MediaURL + "?format=" + fileType + "&name=orig"
		}

		items = append(items, &models.DownloadQueueItem{
			ItemID:      tweet.RestID.String(),
			DownloadTag: authorName,
			FileName: fmt.Sprintf(
				"%s_%s_%d_%s",
				tweet.RestID.String(),
				authorID,
				index+1,
				fp.GetFileName(fileURI),
			),
			FileURI: fileURI,
		})
	}

	return items
}

// UserPhotoTimeline returns a page of the tweets with photos of the user.
// The tweets are returned as media grid items without creation date, their videos can miss the files
func (a *TwitterGraphQlAPI) UserPhotoTimeline(screenName string, cursor string) (TimelineInterface, error) {
	return a.userMediaTimeline(queryUserPhotoTimeline, screenName, cursor)
}

// UserVideoTimeline returns a page of the tweets with videos of the user
func (a *TwitterGraphQlAPI) UserVideoTimeline(screenName string, cursor string) (TimelineInterface, error) {
	return a.userMediaTimeline(queryUserVideoTimeline, screenName, cursor)
}

func (a *TwitterGraphQlAPI) userMediaTimeline(
	query graphQLQuery, screenName string, cursor string,
) (TimelineInterface, error) {
	a.applyRateLimit()

	queryVariables := append(variables{
		{"screenName", screenName},
		{"count", timelinePageSize},
		{"cursor", optionalString(cursor)},
	}, timelineProvidedVariables(a.isLoggedIn())...)

	res, err := a.handleGraphQLQuery(query, queryVariables)
	if err != nil {
		return nil, err
	}

	timeline := &TwitterUserTimeline{}
	if err = a.mapAPIResponse(res, timeline); err != nil {
		return nil, err
	}

	if timeline.timeline() == nil {
		if err = timeline.requestError(); err != nil {
			return nil, err
		}
	}

	return timeline, nil
}

// UserByUsername returns the profile of the user, the result has no ID if no user with the screen name exists
// (twitter doesn't redirect the previous screen names of renamed users)
func (a *TwitterGraphQlAPI) UserByUsername(username string) (*UserInformation, error) {
	a.applyRateLimit()

	queryVariables := append(variables{
		{"screenName", username},
		{"withIdentity", true},
	}, userProvidedVariables(a.isLoggedIn())...)

	res, err := a.handleGraphQLQuery(queryUserByScreenName, queryVariables)
	if err != nil {
		return nil, err
	}

	userInformation := &UserInformation{}
	if err = a.mapAPIResponse(res, userInformation); err != nil {
		return nil, err
	}

	if userInformation.Data.User.Result.TypeName == "" {
		if err = userInformation.requestError(); err != nil {
			return nil, err
		}
	}

	return userInformation, nil
}

// ScreenNameByUserID returns the current screen name of the user with the passed ID,
// an empty screen name is returned if the user doesn't exist anymore or is unavailable (f.e. suspended)
func (a *TwitterGraphQlAPI) ScreenNameByUserID(userID string) (string, error) {
	a.applyRateLimit()

	res, err := a.handleGraphQLQuery(queryUserIDRedirect, variables{{"userId", userID}})
	if err != nil {
		return "", err
	}

	redirect := &struct {
		responseErrors
		Data struct {
			User *struct {
				Result User `json:"result"`
			} `json:"user_result_by_rest_id"`
		} `json:"data"`
	}{}

	if err = a.mapAPIResponse(res, redirect); err != nil {
		return "", err
	}

	if redirect.Data.User == nil {
		return "", redirect.requestError()
	}

	return redirect.Data.User.Result.Core.ScreenName, nil
}

// FollowUser follows the user with the passed ID, protected users receive a follow request instead
func (a *TwitterGraphQlAPI) FollowUser(userId string) error {
	a.applyRateLimit()

	res, err := a.handlePostRequest(apiBaseURL+"/1.1/friendships/create.json", url.Values{
		"user_id": {userId},
	})
	if err != nil {
		return err
	}

	return res.Body.Close()
}

// optionalString returns nil for empty strings, unset variables are sent as null by the web client
func optionalString(value string) interface{} {
	if value == "" {
		return nil
	}

	return value
}
