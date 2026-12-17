package twitter

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DaRealFreak/watcher-go/internal/models"
	"github.com/DaRealFreak/watcher-go/internal/modules/twitter/graphql_api"
	"log/slog"
)

// timelineRequest requests a page of a timeline of the user
type timelineRequest func(screenName string, cursor string) (graphql_api.TimelineInterface, error)

// searchRequest requests a page of the search for tweets of the user before the passed date
type searchRequest func(untilDate time.Time, cursor string) (graphql_api.TimelineInterface, error)

// timelineResult is the outcome of collecting the tweets of a timeline
type timelineResult struct {
	// the timeline reached the current item of the tracked item
	foundCurrentItem bool
	// the timeline contains tombstones, the tracked item should be skipped
	hasTombstones bool
	// the oldest tweet of the user the timeline returned
	oldestTweet *graphql_api.Tweet
}

func (m *twitter) parsePageGraphQLApi(item *models.TrackedItem, screenName string) (err error) {
	if m.settings.UseSubFolderForAuthorName && item.SubFolder == "" {
		m.DbIO.ChangeTrackedItemSubFolder(item, screenName)
	}

	user, err := m.resolveUser(item, screenName)
	if err != nil || user == nil {
		return err
	}

	userId := user.RestID.String()
	screenName = user.Core.ScreenName

	if applyErr := m.applyProfileResponse(item, userId, screenName, *user); applyErr != nil {
		return applyErr
	}

	currentItemID, _ := strconv.ParseInt(item.CurrentItem, 10, 64)
	newMediaTweets := newTweetCollection(currentItemID)

	var (
		foundCurrentItem bool
		// the newest of the oldest tweets of the timelines, older tweets are not covered by all timelines
		searchStart *graphql_api.Tweet
	)

	// the web client splits the media of a user into a video and a photo timeline.
	// the video timeline is requested first, since it returns the tweets with all details, while the
	// videos of the tweets of the photo timeline (GIFs, mixed media) can miss their files
	for _, timeline := range []timelineRequest{
		m.twitterGraphQlAPI.UserVideoTimeline,
		m.twitterGraphQlAPI.UserPhotoTimeline,
	} {
		result, timelineErr := m.collectTimelineTweets(item, userId, screenName, timeline, newMediaTweets)
		if timelineErr != nil {
			return timelineErr
		}

		if result.hasTombstones {
			return nil
		}

		foundCurrentItem = foundCurrentItem || result.foundCurrentItem

		if result.oldestTweet != nil && (searchStart == nil || tweetID(result.oldestTweet) > tweetID(searchStart)) {
			searchStart = result.oldestTweet
		}
	}

	if searchStart == nil {
		m.logEmptyTimelines(screenName, *user)

		return nil
	}

	// the timelines ended before they reached the current item (they don't return all tweets of a user),
	// so search for the tweets which are older than the ones the timelines returned
	if !foundCurrentItem && newMediaTweets.len() > 0 {
		// tweets before the day of the current item are not required, its ID contains the time of its creation
		sinceDate, _ := graphql_api.TweetIDTime(currentItemID)

		search := func(untilDate time.Time, cursor string) (graphql_api.TimelineInterface, error) {
			return m.twitterGraphQlAPI.Search(screenName, sinceDate, untilDate, cursor)
		}

		// search before the next day of the oldest post (in case of multiple posts on the same day)
		searchTime := nextDay(searchStart.Data().CreatedAt())

		skipItem, searchErr := m.collectSearchedTweets(item, userId, screenName, searchTime, search, newMediaTweets)
		if searchErr != nil || skipItem {
			return searchErr
		}
	}

	return m.processDownloadQueueGraphQL(newMediaTweets.sorted(), item)
}

// resolveUser returns the profile of the tracked user, nil if the user is not available (anymore).
//
// Tracked items with a normalized URI are followed by the ID of the user, while the timelines can only be
// requested by the screen name. Twitter does NOT redirect old screen names after a rename (they can even get
// reused by other users), so the current screen name gets looked up by the user ID as soon as the user
// of the screen name is not the tracked user anymore.
func (m *twitter) resolveUser(item *models.TrackedItem, screenName string) (*graphql_api.User, error) {
	userInformation, err := m.twitterGraphQlAPI.UserByUsername(screenName)
	if err != nil {
		return nil, err
	}

	user := userInformation.Data.User.Result
	isNormalizedURI := m.normalizedUriRegexp.MatchString(item.URI)

	if isNormalizedURI {
		userId, idErr := m.extractId(item.URI)
		if idErr != nil {
			return nil, idErr
		}

		if user.RestID.String() != userId {
			renamedUser, renameErr := m.resolveRenamedUser(userId, screenName, user)
			if renameErr != nil || renamedUser == nil {
				return nil, renameErr
			}

			user = *renamedUser
		}
	} else if user.RestID.String() == "" {
		m.logUnavailableUser(screenName, user)

		return nil, nil
	}

	// tracked URLs are only converted on demand, the name of the URIs with the user ID is always kept up to date
	if user.Core.ScreenName != "" && user.Core.ScreenName != screenName &&
		(isNormalizedURI || m.settings.ConvertNameToId) {
		uri := fmt.Sprintf("twitter:graphQL/%s/%s", user.RestID.String(), user.Core.ScreenName)

		slog.Warn(fmt.Sprintf("author changed its name, updated tracked uri from \"%s\" to \"%s\"",
			item.URI,
			uri), "module", m.ModuleKey())

		m.DbIO.ChangeTrackedItemUri(item, uri)
	}

	return &user, nil
}

// resolveRenamedUser looks up the profile of the user with the passed ID, after the passed screen name
// turned out to belong to nobody or to someone else (the passed user) by now.
// It returns nil if the user doesn't exist anymore or is unavailable (f.e. suspended)
func (m *twitter) resolveRenamedUser(
	userId string, screenName string, screenNameUser graphql_api.User,
) (*graphql_api.User, error) {
	currentScreenName, err := m.twitterGraphQlAPI.ScreenNameByUserID(userId)
	if err != nil {
		return nil, err
	}

	if currentScreenName == "" || strings.EqualFold(currentScreenName, screenName) {
		m.logUnavailableUser(screenName, screenNameUser)

		return nil, nil
	}

	userInformation, err := m.twitterGraphQlAPI.UserByUsername(currentScreenName)
	if err != nil {
		return nil, err
	}

	user := userInformation.Data.User.Result
	if user.RestID.String() != userId {
		m.logUnavailableUser(currentScreenName, user)

		return nil, nil
	}

	return &user, nil
}

func (m *twitter) logUnavailableUser(screenName string, user graphql_api.User) {
	if user.IsUnavailable() {
		slog.Warn(fmt.Sprintf("user %s is unavailable anymore, reason from twitter: %s",
			screenName,
			user.UnavailableInfo()), "module", m.ModuleKey())
	} else {
		slog.Warn(fmt.Sprintf("user %s not found, possibly deleted",
			screenName), "module", m.ModuleKey())
	}
}

func (m *twitter) logEmptyTimelines(screenName string, user graphql_api.User) {
	switch {
	case user.Privacy.Protected && !user.FollowRequestSent:
		slog.Warn(fmt.Sprintf("user %s is protected, but no follow request sent, skipping",
			screenName), "module", m.ModuleKey())
	case user.Privacy.Protected:
		slog.Warn(fmt.Sprintf("user %s is protected, but follow request sent, waiting for approval",
			screenName), "module", m.ModuleKey())
	default:
		slog.Warn(fmt.Sprintf("no tweet entries found for user %s",
			screenName), "module", m.ModuleKey())
	}
}

// hasTombstones checks the page of a timeline for tombstones and logs its issues
func (m *twitter) hasTombstones(
	timeline graphql_api.TimelineInterface, item *models.TrackedItem, screenName string, cursor string,
) bool {
	if nilCount := timeline.NilItemCount(); nilCount > 0 {
		slog.Warn(fmt.Sprintf("encountered %d nil tweet items in timeline response for user %s (uri: %s, cursor: %s)",
			nilCount, screenName, item.URI, cursor), "module", m.ModuleKey())
	}

	tombstoneEntries := timeline.TombstoneEntries()
	if len(tombstoneEntries) > 0 {
		slog.Warn(fmt.Sprintf("found %d tombstone entries for user %s, check your profile for location settings and IP location, skipping",
			len(tombstoneEntries),
			screenName), "module", m.ModuleKey())

		return true
	}

	return false
}

// collectTimelineTweets requests the pages of the timeline until it reaches the current item or its end
// and collects the new tweets of the user
func (m *twitter) collectTimelineTweets(
	item *models.TrackedItem,
	userId string,
	screenName string,
	request timelineRequest,
	newMediaTweets *tweetCollection,
) (result timelineResult, err error) {
	cursor := ""

	for {
		timeline, timelineErr := request(screenName, cursor)
		if timelineErr != nil {
			return result, timelineErr
		}

		if m.hasTombstones(timeline, item, screenName, cursor) {
			result.hasTombstones = true

			return result, nil
		}

		tweetEntries := timeline.TweetEntries(userId)
		if len(tweetEntries) == 0 {
			return result, nil
		}

		for _, tweet := range tweetEntries {
			if result.oldestTweet == nil || tweetID(tweet) < tweetID(result.oldestTweet) {
				result.oldestTweet = tweet
			}
		}

		if newMediaTweets.add(tweetEntries) {
			result.foundCurrentItem = true

			return result, nil
		}

		if cursor = timeline.BottomCursor(); cursor == "" {
			return result, nil
		}
	}
}

// collectSearchedTweets searches for the tweets of the user before the passed time and collects the new ones,
// until no older tweets are found anymore. It returns true if the tracked item should be skipped.
//
// The results of the search are not in chronological order (a page mixes tweets of multiple years), so tweets
// which are older than the current item don't mean that the following results are older too.
// All pages of a search are requested and the search is repeated before the oldest found tweet afterward,
// since the amount of the results of a search is limited
func (m *twitter) collectSearchedTweets(
	item *models.TrackedItem,
	userId string,
	screenName string,
	searchTime time.Time,
	search searchRequest,
	newMediaTweets *tweetCollection,
) (skipItem bool, err error) {
	for {
		var oldestSearchedTweet *graphql_api.Tweet

		searchedTweets := make(map[int64]bool)
		cursor := ""

		for {
			timeline, timelineErr := search(searchTime, cursor)
			if timelineErr != nil {
				return false, timelineErr
			}

			if m.hasTombstones(timeline, item, screenName, cursor) {
				return true, nil
			}

			foundUnknownTweet := false

			tweetEntries := timeline.TweetEntries(userId)
			for _, tweet := range tweetEntries {
				if !searchedTweets[tweetID(tweet)] {
					searchedTweets[tweetID(tweet)] = true
					foundUnknownTweet = true
				}

				if newMediaTweets.isNew(tweet) &&
					(oldestSearchedTweet == nil || tweetID(tweet) < tweetID(oldestSearchedTweet)) {
					oldestSearchedTweet = tweet
				}
			}

			newMediaTweets.add(tweetEntries)

			// the last page of a search contains no tweets (anymore), pages repeating themselves are a safeguard
			cursor = timeline.BottomCursor()
			if !foundUnknownTweet || cursor == "" {
				break
			}
		}

		// the search returned no new tweets at all
		if oldestSearchedTweet == nil {
			return false, nil
		}

		// search again before the next day of the oldest found post (in case of multiple posts on the same day)
		nextSearchTime := nextDay(oldestSearchedTweet.Data().CreatedAt())
		// the search reached this day before already, so no older posts got found
		if !nextSearchTime.Before(searchTime) {
			return false, nil
		}

		searchTime = nextSearchTime
	}
}

// nextDay returns the start of the day (UTC) after the passed time
func nextDay(t time.Time) time.Time {
	year, month, day := t.UTC().Date()

	return time.Date(year, month, day+1, 0, 0, 0, 0, time.UTC)
}

// tweetCollection collects the new tweets of a tracked item from the different timelines without duplicates
type tweetCollection struct {
	currentItemID int64
	tweets        map[int64]*graphql_api.Tweet
}

func newTweetCollection(currentItemID int64) *tweetCollection {
	return &tweetCollection{
		currentItemID: currentItemID,
		tweets:        make(map[int64]*graphql_api.Tweet),
	}
}

func tweetID(tweet *graphql_api.Tweet) int64 {
	id, _ := strconv.ParseInt(tweet.Data().RestID.String(), 10, 64)

	return id
}

// isNew returns if the tweet is newer than the current item of the tracked item
func (c *tweetCollection) isNew(tweet *graphql_api.Tweet) bool {
	return tweetID(tweet) > c.currentItemID
}

// add adds the new tweets to the collection and returns if the tweets reached the current item.
// Tweets can be part of multiple timelines, the version with the downloadable videos is kept in this case
func (c *tweetCollection) add(tweets []*graphql_api.Tweet) (foundCurrentItem bool) {
	for _, tweet := range tweets {
		if !c.isNew(tweet) {
			foundCurrentItem = true

			continue
		}

		if existing, exists := c.tweets[tweetID(tweet)]; exists && !existing.Data().HasIncompleteMedia() {
			continue
		}

		c.tweets[tweetID(tweet)] = tweet
	}

	return foundCurrentItem
}

func (c *tweetCollection) len() int {
	return len(c.tweets)
}

// sorted returns the collected tweets from the oldest to the newest one
func (c *tweetCollection) sorted() []*graphql_api.Tweet {
	tweets := make([]*graphql_api.Tweet, 0, len(c.tweets))
	for _, tweet := range c.tweets {
		tweets = append(tweets, tweet)
	}

	sort.Slice(tweets, func(i, j int) bool {
		return tweetID(tweets[i]) < tweetID(tweets[j])
	})

	return tweets
}

// applyProfileResponse persists the resolved profile to generated_notes and applies
// the auto-follow rules for a single UserByUsername response.
func (m *twitter) applyProfileResponse(item *models.TrackedItem, userId string, screenName string, user graphql_api.User) error {
	m.persistGeneratedNotes(item, userId, user)

	if !user.RelationshipPerspectives.Following && !user.FollowRequestSent {
		if m.settings.FollowUser || (m.settings.FollowFavorites && item.Favorite) {
			if followErr := m.twitterGraphQlAPI.FollowUser(userId); followErr != nil {
				return followErr
			}

			slog.Info(fmt.Sprintf("followed user %s", screenName), "module", m.ModuleKey())
		}
	}

	return nil
}

func (m *twitter) parsePage(item *models.TrackedItem) error {
	screenName, screenNameErr := m.extractScreenName(item.URI)
	if screenNameErr != nil {
		return screenNameErr
	}

	return m.parsePageGraphQLApi(item, screenName)
}

func (m *twitter) extractId(uri string) (string, error) {
	if m.normalizedUriRegexp.MatchString(uri) {
		results := regexp.MustCompile(`twitter:(?:graphQL|api)/(\d+)/.*`).FindStringSubmatch(uri)
		if len(results) != 2 {
			return "", fmt.Errorf("unexpected amount of results during screen name extraction of uri %s", uri)
		}

		return results[1], nil
	}

	return "", fmt.Errorf("uri \"%s\" not matching the regular expression", uri)
}

// persistGeneratedNotes renders the resolved twitter user as a profile-view-style
// snapshot and stores it in the generated_notes column of the tracked item. Used to
// keep a local snapshot of the profile around so we still have something readable
// after the upstream profile is deleted or suspended.
//
// The expectedUserId guard protects against handle reuse: twitter does not redirect
// renamed screen names, so a stale screen name we still hold in a URI may now be
// owned by an unrelated user. Saving that user's profile to OUR tracked item would
// be wrong, so we skip when the response's rest_id does not match.
//
// Also skipped when the response does not contain a real user (UserUnavailable, or
// rest_id missing entirely) to avoid clobbering previously captured data.
func (m *twitter) persistGeneratedNotes(item *models.TrackedItem, expectedUserId string, user graphql_api.User) {
	if user.RestID.String() == "" {
		return
	}
	if expectedUserId != "" && user.RestID.String() != expectedUserId {
		return
	}
	if user.IsUnavailable() {
		return
	}

	notes := user.FormatProfile()
	if notes == "" || notes == item.GeneratedNotes {
		return
	}

	m.DbIO.UpdateTrackedItemGeneratedNotes(item, notes)
}

func (m *twitter) extractScreenName(uri string) (string, error) {
	var results []string
	if m.normalizedUriRegexp.MatchString(uri) {
		results = regexp.MustCompile(`twitter:(?:graphQL|api)/\d+/(.*)`).FindStringSubmatch(uri)
	} else {
		results = regexp.MustCompile(`.*x.com/([^/]+)?(?:$|/)`).FindStringSubmatch(uri)
	}

	if len(results) != 2 {
		return "", fmt.Errorf("unexpected amount of results during screen name extraction of uri %s", uri)
	}

	return results[1], nil
}
