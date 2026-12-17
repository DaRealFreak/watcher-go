package graphql_api

import (
	"fmt"
	"time"
)

type SearchTimelineData struct {
	responseErrors
	Data struct {
		SearchByRawQuery struct {
			SearchTimeline struct {
				Timeline *Timeline `json:"timeline"`
			} `json:"search_timeline"`
		} `json:"search_by_raw_query"`
	} `json:"data"`
}

func (t *SearchTimelineData) timeline() *Timeline {
	if t == nil {
		return nil
	}

	return t.Data.SearchByRawQuery.SearchTimeline.Timeline
}

// TweetEntries returns all tweet entries from the entries in the timeline response
func (t *SearchTimelineData) TweetEntries(userIDs ...string) (tweets []*Tweet) {
	return t.timeline().TweetEntries(userIDs...)
}

func (t *SearchTimelineData) TombstoneEntries() (tweets []*Tweet) {
	return t.timeline().TombstoneEntries()
}

func (t *SearchTimelineData) NilItemCount() int {
	return t.timeline().NilItemCount()
}

// BottomCursor checks for the next cursor in the timeline response
func (t *SearchTimelineData) BottomCursor() string {
	return t.timeline().BottomCursor()
}

// Search returns a page of the media search for tweets of the author before the until date
// and, if it's set, from the since date on. The results are NOT in chronological order.
// An AccountSuspendedError is returned if the account of the session is not allowed to search
func (a *TwitterGraphQlAPI) Search(
	authorName string,
	sinceDate time.Time,
	untilDate time.Time,
	cursor string,
) (TimelineInterface, error) {
	a.applyRateLimit()

	queryVariables := a.searchVariables(authorName, sinceDate, untilDate, cursor)

	res, err := a.handleGraphQLQuery(querySearchByRawQuery, queryVariables)
	if err != nil {
		return nil, err
	}

	timeline := &SearchTimelineData{}
	if err = a.mapAPIResponse(res, timeline); err != nil {
		return nil, err
	}

	// f.e. the search is disabled for suspended accounts, the response contains only the error in this case
	if timeline.timeline() == nil {
		if err = timeline.requestError(); err != nil {
			return nil, err
		}
	}

	return timeline, nil
}

// searchRawQuery returns the search query for tweets of the author before the until date (UTC),
// limited to the tweets from the since date on if it's set
func searchRawQuery(authorName string, sinceDate time.Time, untilDate time.Time) string {
	const dateFormat = "2006-01-02"

	if sinceDate.IsZero() {
		return fmt.Sprintf("(from:%s) until:%s filter:links", authorName, untilDate.UTC().Format(dateFormat))
	}

	return fmt.Sprintf(
		"(from:%s) until:%s since:%s filter:links",
		authorName, untilDate.UTC().Format(dateFormat), sinceDate.UTC().Format(dateFormat),
	)
}

// searchVariables returns the variables of the media search for tweets of the author in the passed time frame
func (a *TwitterGraphQlAPI) searchVariables(
	authorName string, sinceDate time.Time, untilDate time.Time, cursor string,
) variables {
	return append(variables{
		{"rawQuery", searchRawQuery(authorName, sinceDate, untilDate)},
		{"product", "Media"},
		{"querySource", "typed_query"},
		{"count", timelinePageSize},
		{"cursor", optionalString(cursor)},
		// the web client requests the results of the media search always as media grid
		{"withMediaGridTweet", true},
	}, timelineProvidedVariables(a.isLoggedIn())...)
}
