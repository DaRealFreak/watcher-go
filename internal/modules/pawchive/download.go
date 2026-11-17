package pawchive

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"log/slog"

	"github.com/DaRealFreak/watcher-go/internal/jdownloader"
	"github.com/DaRealFreak/watcher-go/internal/models"
	"github.com/DaRealFreak/watcher-go/internal/modules"
	"github.com/DaRealFreak/watcher-go/internal/modules/pawchive/api"
	"github.com/DaRealFreak/watcher-go/pkg/fp"
	"github.com/DaRealFreak/watcher-go/pkg/linkfinder"
	"github.com/PuerkitoBio/goquery"
)

// buildFileURL returns the file-host download URL for a hashed path. The optional
// ?f={name} sets the served filename to match what the website uses.
func (m *pawchive) buildFileURL(path, name string) string {
	u := fmt.Sprintf("%s/data/%s", fileHost, strings.TrimLeft(path, "/"))
	if name != "" {
		u = fmt.Sprintf("%s?f=%s", u, url.QueryEscape(name))
	}
	return u
}

// extractDataPath pulls the hashed path out of any ".../data/<path>" URL,
// dropping any "?f=" query pawchive appends. Returns "" if uri has no /data/.
func extractDataPath(uri string) string {
	if uri == "" {
		return ""
	}
	const marker = "/data/"
	idx := strings.Index(uri, marker)
	if idx < 0 {
		return ""
	}
	p := uri[idx+len(marker):]
	if q := strings.IndexByte(p, '?'); q >= 0 {
		p = p[:q]
	}
	return p
}

// isImageFile is a coarse "can img.pawchive.pw render a thumbnail for this" check;
// the thumbnail host only serves rendered images, not arbitrary content.
func isImageFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

// buildThumbnailURL returns the img.pawchive.pw/thumbnail/data/<path> URL for an
// image download, or "" if the file isn't an image or its path can't be derived.
func (m *pawchive) buildThumbnailURL(item *models.DownloadQueueItem, fileName string) string {
	dataPath := extractDataPath(item.FileURI)
	if dataPath == "" {
		return ""
	}
	// prefer the served filename, falling back to the hashed path's own extension
	// (downloadPost doesn't always have a FileName for inline images).
	if !isImageFile(fileName) && !isImageFile(dataPath) {
		return ""
	}
	return fmt.Sprintf("%s/thumbnail/data/%s", imageHost, strings.TrimLeft(dataPath, "/"))
}

// fileStorage is what the API reports about one stored file, merged across every
// entry of the post sharing its path: post.file is usually repeated in
// attachments, and only one of the copies carries the temp link.
type fileStorage struct {
	hosted      bool   // stored permanently (the entry names its server)
	previewOnly bool   // no permanent full file
	tempURL     string // signed, expiring link to the full file
}

// storageOf looks up how the file stored under dataPath (as returned by
// extractDataPath) can be fetched. The zero value means the post has no entry
// with storage details for it, e.g. an inline image.
func storageOf(post *api.Post, dataPath string) (storage fileStorage) {
	if dataPath == "" {
		return storage
	}

	merge := func(entryPath string, previewOnly bool, tempURL, server string) {
		if strings.TrimLeft(entryPath, "/") != dataPath {
			return
		}
		storage.hosted = storage.hosted || server != ""
		storage.previewOnly = storage.previewOnly || previewOnly
		if storage.tempURL == "" {
			storage.tempURL = tempURL
		}
	}

	merge(post.File.Path, post.File.PreviewOnly, post.File.TempURL, post.File.Server)
	for _, a := range post.Attachments {
		merge(a.Path, a.PreviewOnly, a.TempURL, a.Server)
	}

	return storage
}

// tempLinkRefreshMargin is how close to its expiry a signed temp link is no
// longer used and a fresh one is requested instead.
const tempLinkRefreshMargin = 5 * time.Minute

// tempLinkExpiry reads the unix expiry ("e") a signed temp link carries.
func tempLinkExpiry(tempURL string) (expiry time.Time, ok bool) {
	parsed, err := url.Parse(tempURL)
	if err != nil {
		return expiry, false
	}

	seconds, err := strconv.ParseInt(parsed.Query().Get("e"), 10, 64)
	if err != nil {
		return expiry, false
	}

	return time.Unix(seconds, 0), true
}

// refreshExpiringTempLink fetches the post again when the temp link of item is
// about to expire. Temp links are signed when the API response is generated and
// stay valid for a few hours, but all posts of a user are listed before the first
// download, so a long queue can outlive the links it was listed with.
func (m *pawchive) refreshExpiringTempLink(post *api.Post, item *models.DownloadQueueItem) error {
	tempURL := storageOf(post, extractDataPath(item.FileURI)).tempURL
	if tempURL == "" {
		return nil
	}

	expiry, ok := tempLinkExpiry(tempURL)
	if !ok || time.Until(expiry) > tempLinkRefreshMargin {
		return nil
	}

	fresh, err := m.api.GetPostDetails(post.Service, post.User, post.ID)
	if err != nil {
		return fmt.Errorf("failed to refresh expired temp links: %w", err)
	}
	post.File, post.Attachments, post.HasFull = fresh.File, fresh.Attachments, fresh.HasFull

	return nil
}

// fileDownloadTarget decides how to fetch a single file of a post, returning the
// URL to download, whether that URL is a downscaled thumbnail, and whether the
// file should be skipped entirely.
//
// The full file is downloaded whenever the API says it is available: through its
// temp link, or from the file host when it is stored permanently. The thumbnail
// is only a fallback for files whose full version is not available (preview_only
// without a temp link): requesting those from the file host 404s - or 504s, for
// posts that are not archived at all - which would fail the whole parse. Images
// then fall back to the img.pawchive.pw thumbnail and non-image files (e.g. .rar)
// are skipped, mirroring the site's "Missing N full-res photos, M files" state.
//
// Entries without storage details fall back to the post-level has_full flag.
// Files not hosted on pawchive's own file host (external inline images) are
// always downloaded directly.
func (m *pawchive) fileDownloadTarget(post *api.Post, item *models.DownloadQueueItem, fileName string) (downloadURL string, isThumbnail, skip bool) {
	dataPath := extractDataPath(item.FileURI)
	if dataPath == "" {
		return item.FileURI, false, false
	}

	storage := storageOf(post, dataPath)
	if storage.tempURL != "" {
		return storage.tempURL, false, false
	}
	if storage.hosted || (post.HasFull && !storage.previewOnly) {
		return item.FileURI, false, false
	}

	thumbURL := m.buildThumbnailURL(item, fileName)
	if thumbURL == "" {
		return "", false, true
	}
	return thumbURL, true, false
}

// getDownloadLinks collects the post's own files: post.file (if present), each
// attachment, and any inline <img> in the rendered content.
func (m *pawchive) getDownloadLinks(post *api.Post) (links []*models.DownloadQueueItem) {
	type pendingFile struct {
		Name string
		Path string
	}
	pending := make([]pendingFile, 0)
	if post.File.Path != "" {
		pending = append(pending, pendingFile{Name: post.File.Name, Path: post.File.Path})
	}
	for _, a := range post.Attachments {
		if a.Path != "" {
			pending = append(pending, pendingFile{Name: a.Name, Path: a.Path})
		}
	}

	for _, pf := range pending {
		// ignore mega folder icons
		if pf.Name == "https://mega.nz/rich-file.png" {
			continue
		}
		fileURI := m.buildFileURL(pf.Path, pf.Name)
		links = append(links, &models.DownloadQueueItem{
			ItemID:   fileURI,
			FileURI:  fileURI,
			FileName: pf.Name,
		})
	}

	document, _ := goquery.NewDocumentFromReader(strings.NewReader(post.Content))
	document.Find("img").Each(func(_ int, sel *goquery.Selection) {
		src, exists := sel.Attr("src")
		if !exists {
			return
		}
		fileURI := src
		if !strings.HasPrefix(fileURI, "http://") && !strings.HasPrefix(fileURI, "https://") {
			fileURI = fmt.Sprintf("%s/%s", m.baseUrl.String(), strings.TrimLeft(src, "/"))
		}
		links = append(links, &models.DownloadQueueItem{
			ItemID:  fileURI,
			FileURI: fileURI,
		})
	})

	return links
}

// getExternalLinks extracts external download URLs (mega/gdrive/etc.) from the post
// content, its embed, and comments authored by the creator. Gated by settings.
func (m *pawchive) getExternalLinks(post *api.Post, comments []api.Comment) (links []string) {
	if !m.settings.ExternalURLs.DownloadExternalItems &&
		!m.settings.ExternalURLs.PrintExternalItems &&
		!jdownloader.Enabled() {
		return links
	}

	if post.Embed.Url != "" {
		links = append(links, post.Embed.Url)
	}

	for _, link := range linkfinder.GetLinks(post.Content) {
		if !strings.Contains(link, ".fanbox.cc/") && !strings.Contains(link, "discord.gg/") {
			links = append(links, strings.Replace(link, "http://", "https://", 1))
		}
	}

	for _, comment := range comments {
		if comment.Commenter != post.User || comment.Content == "" {
			continue
		}
		for _, link := range linkfinder.GetLinks(comment.Content) {
			if !strings.Contains(link, ".fanbox.cc/") && !strings.Contains(link, "discord.gg/") {
				links = append(links, strings.Replace(link, "http://", "https://", 1))
			}
		}
	}

	// remove duplicates, preserving order
	var uniqueLinks []string
	for _, link := range links {
		found := false
		for _, ul := range uniqueLinks {
			if ul == link {
				found = true
				break
			}
		}
		if !found {
			uniqueLinks = append(uniqueLinks, link)
		}
	}
	return uniqueLinks
}

func (m *pawchive) processDownloadQueue(item *models.TrackedItem, downloadQueue []api.Post) error {
	slog.Info(fmt.Sprintf("found %d new items for uri: \"%s\"", len(downloadQueue), item.URI), "module", m.Key)

	for index, data := range downloadQueue {
		slog.Info(fmt.Sprintf(
			"downloading updates for uri: \"%s\" (%0.2f%%)",
			item.URI,
			float64(index+1)/float64(len(downloadQueue))*100,
		), "module", m.Key)

		if err := m.downloadPost(item, data); err != nil {
			return err
		}

		m.DbIO.UpdateTrackedItem(item, data.ID)
	}

	return nil
}

func (m *pawchive) downloadPost(item *models.TrackedItem, post api.Post) error {
	webUrl := fmt.Sprintf("%s/%s/user/%s/post/%s", m.baseUrl.String(), post.Service, post.User, post.ID)

	postComments, commentErr := m.api.GetPostComments(post.Service, post.User, post.ID)
	if commentErr != nil {
		return fmt.Errorf("failed to fetch post comments: %w", commentErr)
	}

	postFolderPath := fp.SanitizePath(post.ID, false)
	sanitizedTitle := fp.SanitizePath(post.Title, false)
	if strings.TrimSpace(sanitizedTitle) != "" {
		postFolderPath += " - " + sanitizedTitle
	}

	downloadLinks := m.getDownloadLinks(&post)
	for index, downloadItem := range downloadLinks {
		parsedLink, parsedErr := url.Parse(downloadItem.FileURI)
		if parsedErr != nil {
			return parsedErr
		}

		fileName := fp.GetFileName(downloadItem.FileURI)
		if f := parsedLink.Query().Get("f"); f != "" {
			fileName = f
		}
		if downloadItem.FileName != "" {
			fileName = downloadItem.FileName
		}
		fileName = fp.SanitizePath(fileName, false)

		// ignore mega folder icons
		if strings.Contains(fileName, "mega.nz_rich-folder") {
			continue
		}

		if err := m.refreshExpiringTempLink(&post, downloadItem); err != nil {
			return err
		}

		downloadURL, isThumbnail, skip := m.fileDownloadTarget(&post, downloadItem, fileName)
		if skip {
			slog.Warn(fmt.Sprintf(
				"full file \"%s\" of post \"%s\" is not archived and has no thumbnail fallback, skipping file",
				downloadItem.FileURI, webUrl), "module", m.Key)
			continue
		}

		namePart := fileName
		if isThumbnail {
			slog.Warn(fmt.Sprintf(
				"full file \"%s\" of post \"%s\" is not archived; saving thumbnail \"%s\" as degraded fallback",
				downloadItem.FileURI, webUrl, downloadURL), "module", m.Key)
			namePart = "thumbnail_" + fileName
		}

		file := path.Join(
			m.GetDownloadDirectory(),
			m.Key,
			fp.TruncateMaxLength(m.getSubFolder(item)),
			fp.TruncateMaxLength(postFolderPath),
			fp.TruncateMaxLength(strings.TrimSpace(fmt.Sprintf("%s_%d_%s", post.ID, index+1, namePart))),
		)
		if err := m.Session.DownloadFile(file, downloadURL); err != nil {
			// A thumbnail is already a degraded fallback; if even that fails, warn
			// and move on rather than fataling the parse. A failed full-res download
			// on an archived post is a genuine error and still propagates.
			if isThumbnail {
				slog.Warn(fmt.Sprintf(
					"thumbnail fallback failed for \"%s\": %s, skipping file",
					downloadURL, err.Error()), "module", m.Key)
				continue
			}
			return err
		}
	}

	externalLinks := m.getExternalLinks(&post, postComments)
	factory := modules.GetModuleFactory()
	for _, externalURL := range externalLinks {
		if m.settings.ExternalURLs.PrintExternalItems {
			slog.Info(fmt.Sprintf("found external URL: \"%s\" in post \"%s\"", externalURL, webUrl), "module", m.Key)
		}

		// hand links we can't parse ourselves to JDownloader (independent of DownloadExternalItems)
		if !factory.CanParse(externalURL) {
			downloadFolder := path.Join(
				m.GetDownloadDirectory(),
				m.Key,
				fp.TruncateMaxLength(m.getSubFolder(item)),
				fp.TruncateMaxLength(postFolderPath),
			)
			pkg := fmt.Sprintf("%s - %s", m.Key, postFolderPath)
			if jdownloader.Default().Queue(m.Key, pkg, downloadFolder, webUrl, externalURL) {
				continue
			}
		}

		if m.settings.ExternalURLs.DownloadExternalItems {
			if factory.CanParse(externalURL) {
				module := factory.GetModuleFromURI(externalURL)
				if err := module.Load(); err != nil {
					return err
				}
				newItem := m.DbIO.GetFirstOrCreateTrackedItem(externalURL, "", module)
				// don't delete previously already added items
				deleteAfter := newItem.CurrentItem == ""
				if m.Cfg.Run.Force && newItem.CurrentItem != "" {
					slog.Info(fmt.Sprintf("resetting progress for item %s (current id: %s)", newItem.URI, newItem.CurrentItem), "module", m.Key)
					newItem.CurrentItem = ""
					m.DbIO.ChangeTrackedItemCompleteStatus(newItem, false)
					m.DbIO.UpdateTrackedItem(newItem, "")
				}

				if err := module.Parse(newItem); err != nil {
					slog.Warn(fmt.Sprintf("unable to parse external URL \"%s\" found in post \"%s\" with error \"%s\", skipping",
						newItem.URI, webUrl, err.Error()), "module", m.Key)
					if !m.settings.ExternalURLs.SkipErrorsForExternalURLs {
						if deleteAfter {
							m.DbIO.DeleteTrackedItem(newItem)
						}
						return err
					}
				}

				if deleteAfter {
					m.DbIO.DeleteTrackedItem(newItem)
				}
			} else {
				slog.Warn(fmt.Sprintf("unable to parse URL \"%s\" found in post \"%s\"", externalURL, webUrl), "module", m.Key)
			}
		}
	}

	// create the post folder if we only found external links (no direct downloads)
	if len(downloadLinks) == 0 && len(externalLinks) > 0 {
		downloadFolder := path.Join(
			m.GetDownloadDirectory(),
			m.Key,
			fp.TruncateMaxLength(m.getSubFolder(item)),
			fp.TruncateMaxLength(postFolderPath),
		)
		if err := os.MkdirAll(downloadFolder, os.ModePerm); err != nil {
			return err
		}
	}

	return nil
}
