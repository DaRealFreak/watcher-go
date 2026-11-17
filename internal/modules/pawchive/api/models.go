package api

import (
	"fmt"
	"time"
)

// CustomTime parses pawchive timestamps, which appear with fractional seconds
// (comments, e.g. "...:24.117000") and without (posts, e.g. "...:25:00").
type CustomTime struct {
	time.Time
}

func (ct *CustomTime) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}

	s := string(b[1 : len(b)-1]) // strip surrounding quotes
	layouts := []string{
		"2006-01-02T15:04:05.000000",
		"2006-01-02T15:04:05",
	}
	var err error
	for _, layout := range layouts {
		ct.Time, err = time.Parse(layout, s)
		if err == nil {
			return nil
		}
	}
	return fmt.Errorf("could not parse time: %s, error: %w", s, err)
}

// Profile is the /profile response. pawchive omits kemono's post_count and adds
// fields we don't consume (ever_imported, kemono_favorited, import_size_cap_gb).
type Profile struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Service string     `json:"service"`
	Indexed CustomTime `json:"indexed"`
	Updated CustomTime `json:"updated"`
}

// Post is the flat shape returned by BOTH the /posts list and the /post/{id}
// detail endpoint (pawchive does not wrap detail in {post, attachments, ...}).
type Post struct {
	ID          string       `json:"id"`
	User        string       `json:"user"`
	Service     string       `json:"service"`
	Title       string       `json:"title"`
	Content     string       `json:"content"`
	Embed       Embed        `json:"embed"`
	File        File         `json:"file"`
	Attachments []Attachment `json:"attachments"`
	Published   CustomTime   `json:"published"`
	Added       CustomTime   `json:"added"`
	Edited      CustomTime   `json:"edited"`
	// HasFull is false while pawchive (a kemono successor) renders its "haven't
	// archived this post yet" CTA. It is a post-level hint only and does not say
	// where a single file lives: has_full posts list preview-only files and
	// un-archived posts list permanently stored ones. The per-file fields on File
	// and Attachment decide that; HasFull only covers entries carrying neither.
	// PreviewState is "pending" until the post is imported, then "scraped".
	HasFull      bool   `json:"has_full"`
	PreviewState string `json:"preview_state"`
}

type Embed struct {
	Url         string  `json:"url"`
	Subject     *string `json:"subject"`
	Description *string `json:"description"`
}

// File is the post's main file. Besides name+path it says where the full file
// can be fetched:
//   - Server set: stored permanently on that node; file.pawchive.pw/data/<path>
//     redirects there.
//   - PreviewOnly with TempURL: the full file is only served through a signed
//     link (t<n>.pawchive.pw/f/...?e=<unix expiry>&s=<signature>) for a few hours
//     after the API response was generated.
//   - PreviewOnly alone: only the img.pawchive.pw thumbnail exists; the file
//     host 404s.
type File struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	PreviewOnly bool   `json:"preview_only"`
	TempURL     string `json:"temp_url"`
	Server      string `json:"server"`
}

// Attachment has the same shape and storage fields as File.
type Attachment struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	PreviewOnly bool   `json:"preview_only"`
	TempURL     string `json:"temp_url"`
	Server      string `json:"server"`
}

type Comment struct {
	ID            string     `json:"id"`
	ParentID      *string    `json:"parent_id"`
	Commenter     string     `json:"commenter"`
	CommenterName string     `json:"commenter_name"`
	Content       string     `json:"content"`
	Published     CustomTime `json:"published"`
	Revisions     []Revision `json:"revisions"`
}

type Revision struct {
	ID      int        `json:"id"`
	Content string     `json:"content"`
	Added   CustomTime `json:"added"`
}
