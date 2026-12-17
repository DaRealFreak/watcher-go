package graphql_api

type StatusTweet struct {
	responseErrors
	Data struct {
		Thread *Timeline `json:"threaded_conversation_with_injections_v2"`
	} `json:"data"`
}

// TweetEntries returns the tweets of the status itself and of the tweets it replied to.
// The replies to the status are part of conversation modules and are not returned
func (t *StatusTweet) TweetEntries() (tweets []*Tweet) {
	if t == nil || t.Data.Thread == nil {
		return tweets
	}

	for _, instruction := range t.Data.Thread.Instructions {
		if instruction.Type != instructionAddEntries {
			continue
		}

		for _, entry := range instruction.Entries {
			// TweetDetail entries also include cursors and conversation modules
			// whose content does not deserialize into a tweet payload — skip them
			// before we try to read tweet fields.
			if entry.Content.Type != entryTypeItem || entry.Content.ItemContent == nil {
				continue
			}

			// blocked/deleted/region-restricted tweets come back with a nil
			// result (or a wrapper around a nil inner tweet); either way there
			// is nothing to download
			if entry.Content.ItemContent.TweetResults.Result.TweetData() == nil {
				continue
			}

			tweets = append(tweets, newTweet(entry.EntryID, *entry.Content.ItemContent))
		}
	}

	return tweets
}

// Tweet returns the tweet with the passed ID from the tweets of the status, nil if it's not part of them
func (t *StatusTweet) Tweet(tweetID string) *Tweet {
	for _, tweet := range t.TweetEntries() {
		if tweet.Data().RestID.String() == tweetID {
			return tweet
		}
	}

	return nil
}

// StatusTweet returns the conversation of the tweet with all details of the tweet itself
func (a *TwitterGraphQlAPI) StatusTweet(
	tweetID string,
) (*StatusTweet, error) {
	a.applyRateLimit()

	queryVariables := append(variables{
		{"cursor", nil},
		{"focalTweetId", tweetID},
		{"rankingMode", nil},
		{"referrer", nil},
		{"withFocalTweet", true},
	}, timelineProvidedVariables(a.isLoggedIn())...)

	res, err := a.handleGraphQLQuery(queryTweetDetail, queryVariables)
	if err != nil {
		return nil, err
	}

	detail := &StatusTweet{}
	if err = a.mapAPIResponse(res, detail); err != nil {
		return nil, err
	}

	if detail.Data.Thread == nil {
		if err = detail.requestError(); err != nil {
			return nil, err
		}
	}

	return detail, nil
}
