package graphql_api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The profile notes are built from the profile of the web client (fixture: a response captured 2026-12),
// the shortened links of the description have to be replaced with the links they point to
func TestUser_FormatProfile(t *testing.T) {
	a := assert.New(t)

	info := &UserInformation{}
	loadFixture(t, "user_by_screen_name.json", info)

	user := info.Data.User.Result
	a.Equal("63873759", user.RestID.String())
	a.False(user.IsUnavailable())

	out := user.FormatProfile()

	expected := strings.Join([]string{
		"Python Software Foundation",
		"@ThePSF",
		"",
		"The nonprofit organization behind the Python programming language. " +
			"For help with Python code: http://python.org/about/help/",
		"",
		"On Mastodon: @ThePSF@fosstodon.org",
		"",
		"Location: Everywhere Python is!",
		"Link: python.org/psf",
		"Joined: August 2009",
	}, "\n")

	a.Equal(expected, out)
	a.NotContains(out, "https://t.co/")
}

// The birthdate is only part of the profile for users who made it public
func TestUser_FormatProfile_Birthdate(t *testing.T) {
	user := User{}
	assert.NoError(t, json.Unmarshal([]byte(`{"core": {"name": "Test", "screen_name": "test_user"},
		"legacy_extended_profile": {"birthdate": {"day": 7, "month": 8, "visibility": "Public", "year_visibility": "Self"}}
	}`), &user))

	assert.Equal(t, "Test\n@test_user\n\nBorn: August 7", user.FormatProfile())
}

// Unavailable users (f.e. suspended ones) are returned without an ID and with the reason for it,
// the tracked item is skipped with this reason instead of being handled as not existing
func TestUser_Unavailable(t *testing.T) {
	info := &UserInformation{}
	loadFixture(t, "user_by_screen_name_unavailable.json", info)

	user := info.Data.User.Result
	assert.True(t, user.IsUnavailable())
	assert.Empty(t, user.RestID.String())
	assert.Contains(t, user.UnavailableInfo(), "Age-restricted adult content")
}

func TestUser_FormatProfile_Minimal(t *testing.T) {
	a := assert.New(t)

	u := User{}
	u.Core.Name = "Test"
	u.Core.ScreenName = "test_user"

	out := u.FormatProfile()
	a.Equal("Test\n@test_user", out)
}

func TestUser_FormatProfile_EmptyUser(t *testing.T) {
	a := assert.New(t)
	a.Equal("", User{}.FormatProfile())
}
