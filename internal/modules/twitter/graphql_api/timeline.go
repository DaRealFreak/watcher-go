package graphql_api

// types of the timeline instructions and entries
const (
	instructionAddEntries   = "TimelineAddEntries"
	instructionAddToModule  = "TimelineAddToModule"
	instructionReplaceEntry = "TimelineReplaceEntry"
	entryTypeItem           = "TimelineTimelineItem"
	cursorTypeBottom        = "Bottom"
)

type TimelineInterface interface {
	TweetEntries(userIDs ...string) (tweets []*Tweet)
	TombstoneEntries() (tweets []*Tweet)
	BottomCursor() string
	NilItemCount() int
}

type TimelineEntry struct {
	EntryID string `json:"entry_id"`
	Content struct {
		Type       string `json:"__typename"`
		Value      string `json:"value"`
		CursorType string `json:"cursor_type"`
		// tweets of a module (f.e. the grid of the photo timeline or a conversation)
		Items []*Tweet `json:"items"`
		// tweet of a single item entry
		ItemContent *TweetItemContent `json:"itemContent"`
	} `json:"content"`
}

type TimelineInstruction struct {
	Type    string          `json:"__typename"`
	Entries []TimelineEntry `json:"entries"`
	// following pages of a module get added to the module of the first page instead of being new entries
	ModuleItems []*Tweet `json:"module_items"`
	// following pages of the search replace the cursors of the first page
	Entry *TimelineEntry `json:"entry"`
}

// Timeline is the timeline structure all queries of the web client share
type Timeline struct {
	Instructions []TimelineInstruction `json:"instructions"`
}

// items returns the items of all entries and modules of the timeline in their order (including nil items)
func (t *Timeline) items() (items []*Tweet) {
	if t == nil {
		return items
	}

	for _, instruction := range t.Instructions {
		if instruction.Type != instructionAddEntries && instruction.Type != instructionAddToModule {
			continue
		}

		for _, entry := range instruction.Entries {
			if entry.Content.Type == entryTypeItem && entry.Content.ItemContent != nil {
				items = append(items, newTweet(entry.EntryID, *entry.Content.ItemContent))
			}

			items = append(items, entry.Content.Items...)
		}

		items = append(items, instruction.ModuleItems...)
	}

	return items
}

func (t *Timeline) TombstoneEntries() (tweets []*Tweet) {
	for _, item := range t.items() {
		if item == nil {
			continue
		}

		if item.Item.ItemContent.TweetResults.Result != nil &&
			item.Item.ItemContent.TweetResults.Result.Tombstone != nil {
			tweets = append(tweets, item)
		}
	}

	return tweets
}

// TweetEntries returns all tweets of the timeline, limited to the tweets of the passed users if any got passed
func (t *Timeline) TweetEntries(userIDs ...string) (tweets []*Tweet) {
	for _, item := range t.items() {
		// possibly blocked tweet in your region or you got blocked
		if item.Data() == nil {
			continue
		}

		if len(userIDs) != 0 {
			inAllowedUsers := false
			for _, userID := range userIDs {
				if item.Data().Core.UserResults.Result != nil &&
					userID == item.Data().Core.UserResults.Result.RestID.String() {
					inAllowedUsers = true
					break
				}
			}

			// not in allowed users, skip entry (most likely advertisement entries)
			if !inAllowedUsers {
				continue
			}
		}

		tweets = append(tweets, item)
	}

	return tweets
}

func (t *Timeline) NilItemCount() int {
	count := 0
	for _, item := range t.items() {
		if item == nil {
			count++
		}
	}

	return count
}

// BottomCursor returns the cursor of the next page of the timeline.
// The instructions are applied in their order like the web client does, so the last cursor is the valid one
func (t *Timeline) BottomCursor() (cursor string) {
	if t == nil {
		return ""
	}

	for _, instruction := range t.Instructions {
		switch instruction.Type {
		case instructionAddEntries:
			for _, entry := range instruction.Entries {
				if entry.Content.CursorType == cursorTypeBottom {
					cursor = entry.Content.Value
				}
			}
		case instructionReplaceEntry:
			if instruction.Entry != nil && instruction.Entry.Content.CursorType == cursorTypeBottom {
				cursor = instruction.Entry.Content.Value
			}
		}
	}

	return cursor
}
