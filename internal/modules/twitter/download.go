package twitter

import (
	"errors"
	"fmt"
	"path"

	"github.com/DaRealFreak/watcher-go/internal/models"
	"github.com/DaRealFreak/watcher-go/internal/modules/twitter/graphql_api"
	"github.com/DaRealFreak/watcher-go/pkg/fp"
	"log/slog"
)

func (m *twitter) processDownloadQueueGraphQL(downloadQueue []*graphql_api.Tweet, trackedItem *models.TrackedItem) error {
	slog.Info(fmt.Sprintf("found %d new items for uri: \"%s\"", len(downloadQueue), trackedItem.URI), "module", m.Key)

	for index, tweet := range downloadQueue {
		slog.Info(fmt.Sprintf(
			"downloading updates for uri: \"%s\" (%0.2f%%)",
			trackedItem.URI,
			float64(index+1)/float64(len(downloadQueue))*100,
		), "module", m.Key)

		// tweets of a media grid can be returned with videos without their files
		tweet, completeErr := m.completeTweetMedia(tweet)
		if completeErr != nil {
			return completeErr
		}

		downloadItems := tweet.DownloadItems()
		for i := range downloadItems {
			// iterate reverse over the download items to download the cover image last
			downloadItem := downloadItems[i]
			err := m.twitterGraphQlAPI.Session.DownloadFile(
				path.Join(
					m.GetDownloadDirectory(),
					m.Key,
					fp.TruncateMaxLength(fp.SanitizePath(m.getDownloadTag(trackedItem, downloadItem), false)),
					fp.TruncateMaxLength(fp.SanitizePath(downloadItem.FileName, false)),
				),
				downloadItem.FileURI,
			)
			if err != nil {
				switch err.(type) {
				case graphql_api.DMCAError:
					slog.Warn(fmt.Sprintf("received 403 status code for URI \"%s\", content got most likely DMCA'd, skipping",
						downloadItem.FileURI), "module", m.ModuleKey())
				case graphql_api.DeletedMediaError:
					slog.Warn(fmt.Sprintf("received 404 status code for URI \"%s\", content got most likely deleted, skipping",
						downloadItem.FileURI), "module", m.ModuleKey())
				default:
					return err
				}
			}
		}
		m.DbIO.UpdateTrackedItem(trackedItem, tweet.Data().RestID.String())
	}

	return nil
}

// completeTweetMedia requests the details of tweets, which got returned with videos without their files.
// The media grid of the photo timeline is only defined with the previews of videos and GIFs (the search returns
// their files), the web client requests the details of a tweet too as soon as it gets opened
func (m *twitter) completeTweetMedia(tweet *graphql_api.Tweet) (*graphql_api.Tweet, error) {
	if !tweet.Data().HasIncompleteMedia() {
		return tweet, nil
	}

	tweetID := tweet.Data().RestID.String()

	status, err := m.twitterGraphQlAPI.StatusTweet(tweetID)
	if err != nil {
		var apiErrors graphql_api.GraphQLErrors
		if !errors.As(err, &apiErrors) {
			return nil, err
		}

		slog.Warn(fmt.Sprintf("unable to retrieve the details of tweet %s (%s)",
			tweetID, err.Error()), "module", m.ModuleKey())
	}

	if detailedTweet := status.Tweet(tweetID); detailedTweet != nil && !detailedTweet.Data().HasIncompleteMedia() {
		return detailedTweet, nil
	}

	slog.Warn(fmt.Sprintf("unable to retrieve the video files of tweet %s, skipping its videos",
		tweetID), "module", m.ModuleKey())

	return tweet, nil
}

func (m *twitter) getDownloadTag(item *models.TrackedItem, downloadItem *models.DownloadQueueItem) string {
	if m.settings.UseSubFolderForAuthorName && item.SubFolder != "" {
		return item.SubFolder
	}

	return downloadItem.DownloadTag
}
