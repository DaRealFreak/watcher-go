package pawchive

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	watcherHttp "github.com/DaRealFreak/watcher-go/internal/http"
	"github.com/DaRealFreak/watcher-go/internal/models"
	"github.com/DaRealFreak/watcher-go/internal/modules/pawchive/api"
	fhttp "github.com/bogdanfinn/fhttp"
	"github.com/spf13/viper"
)

// fakeDownload is one DownloadFile call: the saved file's name and its source.
type fakeDownload struct {
	fileName string
	uri      string
}

// fakeSession serves scripted API responses and records downloads, so downloadPost
// runs end to end without the network. Unscripted URLs answer 404, which is what
// the comments endpoint returns for a post without comments. Any other session
// method panics (embedded nil interface) to surface unexpected usage.
type fakeSession struct {
	watcherHttp.TlsClientSessionInterface
	responses map[string]string
	requests  []string
	downloads []fakeDownload
}

func (f *fakeSession) Do(req *fhttp.Request, _ ...watcherHttp.TlsClientErrorHandler) (*fhttp.Response, error) {
	uri := req.URL.String()
	f.requests = append(f.requests, uri)

	body, scripted := f.responses[uri]
	if !scripted {
		return &fhttp.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
	}

	return &fhttp.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (f *fakeSession) DownloadFile(filepath string, uri string, _ ...watcherHttp.TlsClientErrorHandler) error {
	f.downloads = append(f.downloads, fakeDownload{fileName: path.Base(filepath), uri: uri})

	return nil
}

func newDownloadTestModule(responses map[string]string) (*pawchive, *fakeSession) {
	fake := &fakeSession{responses: responses}

	m := NewBareModule().ModuleInterface.(*pawchive)
	m.Session = fake
	m.baseUrl, _ = url.Parse(baseURL)
	m.api = api.NewClient(baseURL, fake)

	return m, fake
}

func mustPost(t *testing.T, raw string) api.Post {
	t.Helper()

	var post api.Post
	if err := json.Unmarshal([]byte(raw), &post); err != nil {
		t.Fatalf("unmarshal post fixture: %v", err)
	}

	return post
}

// mixedStoragePostJSON mirrors a real /posts entry (ids, names and hashes
// replaced). has_full is true, yet only pack.zip is stored permanently: the cover
// is served through a signed temp link (listed again in attachments without one),
// page1.png and clip.mp4 exist as previews only.
func mixedStoragePostJSON(tempExpiry int64, signature string) string {
	return fmt.Sprintf(`{
		"id":"5678","user":"1234","service":"patreon","title":"Title","content":"<p>text</p>","embed":{},
		"shared_file":false,"added":"2026-07-30T16:00:00","published":"2026-07-30T15:03:46","edited":"2026-07-30T15:03:46",
		"file":{"name":"cover.jpg","path":"/b3/cd/b3cd.jpg","preview_only":true,
			"temp_url":"https://t3.pawchive.pw/f/5981dbed80513b3e/cover.jpg?e=%d&s=%s",
			"temp_expires":"2026-11-25T00:00:00+00:00"},
		"attachments":[
			{"name":"cover.jpg","path":"/b3/cd/b3cd.jpg","preview_only":true},
			{"name":"pack.zip","path":"/181/c3/81c3.zip","server":"https://n2.pawchive.pw"},
			{"name":"page1.png","path":"/e1/0e/e10e.png","preview_only":true},
			{"name":"clip.mp4","path":"/d8/2c/d82c.mp4","preview_only":true}
		],
		"poll":null,"captions":null,"tags":["tag"],"origin":"import","preview_state":"scraped",
		"has_full":true,"detail_fetched":true,"next":"5677","prev":"5679"}`, tempExpiry, signature)
}

const (
	testPostCommentsURL = "https://pawchive.pw/api/v1/patreon/user/1234/post/5678/comments"
	testPostDetailURL   = "https://pawchive.pw/api/v1/patreon/user/1234/post/5678"
)

// TestDownloadPost_perFileStorage is the regression test for the reported 404: a
// has_full post whose cover is preview_only made the module request the permanent
// file host, which 404s and failed the whole parse. Where a file lives is decided
// per file - temp link, permanent storage, or thumbnail only - not by has_full.
func TestDownloadPost_perFileStorage(t *testing.T) {
	m, fake := newDownloadTestModule(nil)
	expiry := time.Now().Add(6 * time.Hour).Unix()
	post := mustPost(t, mixedStoragePostJSON(expiry, "valid"))
	item := &models.TrackedItem{URI: "https://pawchive.pw/patreon/user/1234"}

	if err := m.downloadPost(item, post); err != nil {
		t.Fatalf("downloadPost: %v", err)
	}

	tempURL := fmt.Sprintf("https://t3.pawchive.pw/f/5981dbed80513b3e/cover.jpg?e=%d&s=valid", expiry)
	want := []fakeDownload{
		{"5678_1_cover.jpg", tempURL},
		// the duplicate entry has no link of its own but is the same stored file
		{"5678_2_cover.jpg", tempURL},
		{"5678_3_pack.zip", "https://file.pawchive.pw/data/181/c3/81c3.zip?f=pack.zip"},
		{"5678_4_thumbnail_page1.png", "https://img.pawchive.pw/thumbnail/data/e1/0e/e10e.png"},
		// clip.mp4 is preview_only without a thumbnail fallback: skipped
	}
	if !reflect.DeepEqual(fake.downloads, want) {
		t.Errorf("downloads = %+v\nwant        %+v", fake.downloads, want)
	}

	// a temp link that is still valid must not cost an extra API request
	if wantRequests := []string{testPostCommentsURL}; !reflect.DeepEqual(fake.requests, wantRequests) {
		t.Errorf("api requests = %v, want %v", fake.requests, wantRequests)
	}
}

// TestDownloadPost_refreshesExpiredTempLink covers a long download queue: every
// post of a user is listed before the first download, so a temp link can pass its
// signature expiry before its post is reached. The post is then fetched again
// and the fresh link is used.
func TestDownloadPost_refreshesExpiredTempLink(t *testing.T) {
	freshExpiry := time.Now().Add(6 * time.Hour).Unix()
	m, fake := newDownloadTestModule(map[string]string{
		testPostDetailURL: mixedStoragePostJSON(freshExpiry, "fresh"),
	})
	post := mustPost(t, mixedStoragePostJSON(time.Now().Add(-time.Minute).Unix(), "stale"))
	item := &models.TrackedItem{URI: "https://pawchive.pw/patreon/user/1234"}

	if err := m.downloadPost(item, post); err != nil {
		t.Fatalf("downloadPost: %v", err)
	}

	if len(fake.downloads) < 2 {
		t.Fatalf("expected the cover and its duplicate to be downloaded, got %+v", fake.downloads)
	}
	freshURL := fmt.Sprintf("https://t3.pawchive.pw/f/5981dbed80513b3e/cover.jpg?e=%d&s=fresh", freshExpiry)
	for _, download := range fake.downloads[:2] {
		if download.uri != freshURL {
			t.Errorf("%s downloaded from %q, want the refreshed link %q", download.fileName, download.uri, freshURL)
		}
	}

	// one refresh serves every file of the post
	if wantRequests := []string{testPostCommentsURL, testPostDetailURL}; !reflect.DeepEqual(fake.requests, wantRequests) {
		t.Errorf("api requests = %v, want %v", fake.requests, wantRequests)
	}
}

// TestFileDownloadTarget_hostedFileInUnarchivedPost: has_full=false posts still
// list permanently stored files (they carry a server). Those must be downloaded
// in full; the thumbnail is only for files whose full version is not available.
func TestFileDownloadTarget_hostedFileInUnarchivedPost(t *testing.T) {
	m := &pawchive{}
	m.baseUrl, _ = url.Parse("https://pawchive.pw")

	post := mustPost(t, `{"id":"1","has_full":false,"preview_state":"scraped","file":{},"attachments":[
		{"name":"full.png","path":"/1aa/bb/full.png","server":"https://n4.pawchive.pw"},
		{"name":"lost.png","path":"/cc/dd/lost.png","preview_only":true}]}`)
	links := m.getDownloadLinks(&post)
	if len(links) != 2 {
		t.Fatalf("expected 2 links, got %d", len(links))
	}

	gotURL, gotThumb, gotSkip := m.fileDownloadTarget(&post, links[0], "full.png")
	if gotURL != "https://file.pawchive.pw/data/1aa/bb/full.png?f=full.png" || gotThumb || gotSkip {
		t.Errorf("hosted file: url = %q, isThumbnail = %v, skip = %v; want the full file", gotURL, gotThumb, gotSkip)
	}

	gotURL, gotThumb, gotSkip = m.fileDownloadTarget(&post, links[1], "lost.png")
	if gotURL != "https://img.pawchive.pw/thumbnail/data/cc/dd/lost.png" || !gotThumb || gotSkip {
		t.Errorf("preview-only file: url = %q, isThumbnail = %v, skip = %v; want the thumbnail", gotURL, gotThumb, gotSkip)
	}
}

func TestGetDownloadLinks(t *testing.T) {
	m := &pawchive{}
	m.baseUrl, _ = url.Parse("https://pawchive.pw")

	post := &api.Post{
		File: api.File{Name: "main.png", Path: "/8a/af/main.png"},
		Attachments: []api.Attachment{
			{Name: "alt1.png", Path: "/91/c9/alt1.png"},
			{Name: "alt2.png", Path: "/1c/c9/alt2.png"},
		},
	}

	links := m.getDownloadLinks(post)
	if len(links) != 3 {
		t.Fatalf("expected 3 links (file + 2 attachments), got %d: %+v", len(links), links)
	}

	want := []struct {
		uri  string
		name string
	}{
		{"https://file.pawchive.pw/data/8a/af/main.png?f=main.png", "main.png"},
		{"https://file.pawchive.pw/data/91/c9/alt1.png?f=alt1.png", "alt1.png"},
		{"https://file.pawchive.pw/data/1c/c9/alt2.png?f=alt2.png", "alt2.png"},
	}
	for i, w := range want {
		if links[i].FileURI != w.uri {
			t.Errorf("links[%d].FileURI = %q, want %q", i, links[i].FileURI, w.uri)
		}
		if links[i].FileName != w.name {
			t.Errorf("links[%d].FileName = %q, want %q", i, links[i].FileName, w.name)
		}
	}
}

func TestGetDownloadLinks_skipsEmptyPaths(t *testing.T) {
	m := &pawchive{}
	m.baseUrl, _ = url.Parse("https://pawchive.pw")

	// pawchive posts often have an empty "file": {} — it must not produce a link.
	post := &api.Post{
		File:        api.File{},
		Attachments: []api.Attachment{{Name: "only.png", Path: "/aa/bb/only.png"}},
	}

	links := m.getDownloadLinks(post)
	if len(links) != 1 {
		t.Fatalf("expected 1 link (empty file skipped), got %d", len(links))
	}
	if links[0].FileURI != "https://file.pawchive.pw/data/aa/bb/only.png?f=only.png" {
		t.Errorf("FileURI = %q", links[0].FileURI)
	}
}

func TestGetDownloadLinks_skipsMegaIcon(t *testing.T) {
	m := &pawchive{}
	m.baseUrl, _ = url.Parse("https://pawchive.pw")
	post := &api.Post{
		Attachments: []api.Attachment{
			{Name: "https://mega.nz/rich-file.png", Path: "/xx/yy/icon.png"},
			{Name: "real.png", Path: "/aa/bb/real.png"},
		},
	}
	links := m.getDownloadLinks(post)
	if len(links) != 1 {
		t.Fatalf("expected mega icon skipped, got %d links: %+v", len(links), links)
	}
	if links[0].FileURI != "https://file.pawchive.pw/data/aa/bb/real.png?f=real.png" {
		t.Errorf("FileURI = %q", links[0].FileURI)
	}
}

func TestGetDownloadLinks_inlineImages(t *testing.T) {
	m := &pawchive{}
	m.baseUrl, _ = url.Parse("https://pawchive.pw")

	// A relative src is resolved against baseUrl; http:// and https:// absolute
	// srcs must be left untouched (http:// must NOT be prefixed with baseUrl).
	post := &api.Post{
		Content: `<p>` +
			`<img src="/x/y.png">` +
			`<img src="https://cdn.example.com/abs.png">` +
			`<img src="http://cdn.example.com/abs2.png">` +
			`</p>`,
	}

	links := m.getDownloadLinks(post)
	if len(links) != 3 {
		t.Fatalf("expected 3 inline image links, got %d: %+v", len(links), links)
	}

	want := []string{
		"https://pawchive.pw/x/y.png",
		"https://cdn.example.com/abs.png",
		"http://cdn.example.com/abs2.png",
	}
	for i, w := range want {
		if links[i].FileURI != w {
			t.Errorf("links[%d].FileURI = %q, want %q", i, links[i].FileURI, w)
		}
	}
}

func TestGetExternalLinks(t *testing.T) {
	m := &pawchive{}
	m.settings.ExternalURLs.PrintExternalItems = true

	post := &api.Post{
		User:    "4829343",
		Content: "grab it here https://mega.nz/folder/abc",
		Embed:   api.Embed{Url: "https://drive.google.com/file/d/xyz"},
	}
	comments := []api.Comment{
		{Commenter: "4829343", Content: "mirror https://mega.nz/file/def"},
		{Commenter: "99999", Content: "spam https://mega.nz/file/notmine"},
	}

	links := m.getExternalLinks(post, comments)

	has := func(want string) bool {
		for _, l := range links {
			if l == want {
				return true
			}
		}
		return false
	}

	if !has("https://drive.google.com/file/d/xyz") {
		t.Errorf("expected embed url, got %v", links)
	}
	if !has("https://mega.nz/folder/abc") {
		t.Errorf("expected content link, got %v", links)
	}
	if !has("https://mega.nz/file/def") {
		t.Errorf("expected creator comment link, got %v", links)
	}
	if has("https://mega.nz/file/notmine") {
		t.Errorf("non-creator comment link must be excluded, got %v", links)
	}
}

func TestGetExternalLinks_disabledBySettings(t *testing.T) {
	m := &pawchive{} // both settings false
	post := &api.Post{Content: "https://mega.nz/folder/abc", Embed: api.Embed{Url: "https://drive.google.com/x"}}

	if links := m.getExternalLinks(post, nil); len(links) != 0 {
		t.Errorf("expected no links when external_urls disabled, got %v", links)
	}
}

func TestExtractDataPath(t *testing.T) {
	cases := []struct {
		uri  string
		want string
	}{
		{"https://file.pawchive.pw/data/b3/9d/abc.jpg", "b3/9d/abc.jpg"},
		// pawchive download URLs append a ?f={name}; the query must be stripped.
		{"https://file.pawchive.pw/data/b3/9d/abc.jpg?f=Isaka+0.jpg", "b3/9d/abc.jpg"},
		{"https://img.pawchive.pw/thumbnail/data/cc/dd/x.jpg", "cc/dd/x.jpg"},
		{"https://cdn.example.com/abs.png", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := extractDataPath(tc.uri); got != tc.want {
			t.Errorf("extractDataPath(%q) = %q, want %q", tc.uri, got, tc.want)
		}
	}
}

func TestIsImageFile(t *testing.T) {
	cases := map[string]bool{
		"foo.jpg":  true,
		"foo.JPG":  true,
		"foo.jpeg": true,
		"foo.png":  true,
		"foo.gif":  true,
		"foo.webp": true,
		"foo.bmp":  true,
		"foo.mp4":  false,
		"foo.zip":  false,
		"foo":      false,
		"":         false,
	}
	for name, want := range cases {
		if got := isImageFile(name); got != want {
			t.Errorf("isImageFile(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestBuildThumbnailURL(t *testing.T) {
	m := &pawchive{}

	t.Run("image file maps to img host thumbnail (query stripped)", func(t *testing.T) {
		item := &models.DownloadQueueItem{
			FileURI: "https://file.pawchive.pw/data/b3/9d/abc.jpg?f=Isaka+0.jpg",
		}
		got := m.buildThumbnailURL(item, "Isaka 0.jpg")
		want := "https://img.pawchive.pw/thumbnail/data/b3/9d/abc.jpg"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("falls back to hashed-path extension when name has none", func(t *testing.T) {
		item := &models.DownloadQueueItem{FileURI: "https://file.pawchive.pw/data/aa/bb/img.png"}
		got := m.buildThumbnailURL(item, "")
		want := "https://img.pawchive.pw/thumbnail/data/aa/bb/img.png"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("non-image returns empty", func(t *testing.T) {
		item := &models.DownloadQueueItem{FileURI: "https://file.pawchive.pw/data/aa/bb/clip.mp4"}
		if got := m.buildThumbnailURL(item, "clip.mp4"); got != "" {
			t.Errorf("non-image should return empty, got %q", got)
		}
	})

	t.Run("non-data url returns empty", func(t *testing.T) {
		item := &models.DownloadQueueItem{FileURI: "https://cdn.example.com/abs.png"}
		if got := m.buildThumbnailURL(item, "abs.png"); got != "" {
			t.Errorf("url without /data/ should return empty, got %q", got)
		}
	})
}

// TestFileDownloadTarget is the regression test for the reported bug: an
// un-archived post (has_full=false) must never trigger a full-res request - the
// file host returns 504 (not 404) for those, which previously fataled the parse.
// Instead, images resolve straight to the thumbnail and non-image files are
// skipped, while archived posts and external (non-/data/) URLs download directly.
func TestFileDownloadTarget(t *testing.T) {
	m := &pawchive{}
	m.baseUrl, _ = url.Parse("https://pawchive.pw")

	const (
		imageURI    = "https://file.pawchive.pw/data/ed/54/abc.png?f=page.png"
		imageThumb  = "https://img.pawchive.pw/thumbnail/data/ed/54/abc.png"
		nonImageURI = "https://file.pawchive.pw/data/2b/05/bundle.bin?f=ch14.rar"
		externalURI = "https://cdn.example.com/inline.png"
	)

	cases := []struct {
		name          string
		hasFull       bool
		item          *models.DownloadQueueItem
		fileName      string
		wantURL       string
		wantThumbnail bool
		wantSkip      bool
	}{
		{
			name: "archived image downloads full-res directly",
			hasFull: true, item: &models.DownloadQueueItem{FileURI: imageURI}, fileName: "page.png",
			wantURL: imageURI,
		},
		{
			name: "un-archived image falls back to thumbnail (no full-res request)",
			hasFull: false, item: &models.DownloadQueueItem{FileURI: imageURI}, fileName: "page.png",
			wantURL: imageThumb, wantThumbnail: true,
		},
		{
			name: "un-archived non-image (.rar) is skipped",
			hasFull: false, item: &models.DownloadQueueItem{FileURI: nonImageURI}, fileName: "ch14.rar",
			wantSkip: true,
		},
		{
			name: "archived non-image downloads full-res directly",
			hasFull: true, item: &models.DownloadQueueItem{FileURI: nonImageURI}, fileName: "ch14.rar",
			wantURL: nonImageURI,
		},
		{
			name: "external inline image downloads directly even when un-archived",
			hasFull: false, item: &models.DownloadQueueItem{FileURI: externalURI}, fileName: "inline.png",
			wantURL: externalURI,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			post := &api.Post{HasFull: tc.hasFull}
			gotURL, gotThumb, gotSkip := m.fileDownloadTarget(post, tc.item, tc.fileName)
			if gotSkip != tc.wantSkip {
				t.Fatalf("skip = %v, want %v", gotSkip, tc.wantSkip)
			}
			if tc.wantSkip {
				return
			}
			if gotURL != tc.wantURL {
				t.Errorf("url = %q, want %q", gotURL, tc.wantURL)
			}
			if gotThumb != tc.wantThumbnail {
				t.Errorf("isThumbnail = %v, want %v", gotThumb, tc.wantThumbnail)
			}
		})
	}
}

func TestGetSubFolder(t *testing.T) {
	m := &pawchive{}

	// both the canonical and the defunct legacy domain must resolve the sub folder
	for _, uri := range []string{
		"https://pawchive.pw/patreon/user/4829343",
		"https://pawchive.st/patreon/user/4829343",
	} {
		item := &models.TrackedItem{URI: uri}
		if got := m.getSubFolder(item); got != "patreon/4829343" {
			t.Errorf("getSubFolder(%q) = %q, want %q", uri, got, "patreon/4829343")
		}
	}
}

func TestGetExternalLinks_enabledByCrawljob(t *testing.T) {
	viper.Set("crawljob.enabled", true)
	defer viper.Set("crawljob.enabled", false)

	m := &pawchive{} // print/download both false; only crawljob enables collection
	post := &api.Post{
		User:    "u1",
		Content: "https://mega.nz/folder/abc",
	}

	links := m.getExternalLinks(post, nil)
	if len(links) != 1 || links[0] != "https://mega.nz/folder/abc" {
		t.Errorf("expected crawljob-enabled collection to return the link, got %v", links)
	}
}
