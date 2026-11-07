package browserlogin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DaRealFreak/watcher-go/internal/chrome"
)

// The live login page embeds challenge text even when the login form is usable.
// Exercise the actual JavaScript in a browser so hidden markup cannot be mistaken
// for a rendered block page.
func TestPageStateDetectsOnlyVisibleBlockText(t *testing.T) {
	if testing.Short() {
		t.Skip("launches a browser")
	}
	if _, err := chrome.Find(""); err != nil {
		t.Skipf("no browser available: %v", err)
	}

	const message = "Access to this page has been denied"
	const passwordForm = `<form action="/_sisu/do/signin"><input name="password" type="password"></form>`
	cases := []struct {
		name        string
		html        string
		blocked     bool
		hasPassword bool
	}{
		{"script", passwordForm + `<script>window.challengeText = "` + message + `";</script>`, false, true},
		{"template", passwordForm + `<template><h1>` + message + `</h1></template>`, false, true},
		{"hidden", passwordForm + `<div style="display:none">` + message + `</div>`, false, true},
		{"visible", `<h1>` + message + `</h1>`, true, false},
		{"visible_overlay", passwordForm + `<div>` + message + `</div>`, true, true},
		{"visible_after_summary", `<p>` + strings.Repeat("intro ", 100) + `</p><h1>` + message + `</h1>`, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte("<!doctype html><html><body>" + tc.html + "</body></html>"))
			}))
			defer srv.Close()

			session, err := chrome.NewSession(chrome.SessionOptions{
				Headless: true, InitialURL: srv.URL, Timeout: 15 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = session.Close() }()

			var state pageState
			if err = session.Eval(pageStateExpr, &state); err != nil {
				t.Fatal(err)
			}
			if state.Blocked != tc.blocked {
				t.Errorf("Blocked = %v, want %v (visible text: %q)", state.Blocked, tc.blocked, state.Text)
			}
			if state.HasPassword != tc.hasPassword {
				t.Errorf("HasPassword = %v, want %v", state.HasPassword, tc.hasPassword)
			}
			if err = checkState(state, "username"); (err != nil) != tc.blocked {
				t.Errorf("checkState error = %v, want blocked = %v", err, tc.blocked)
			}
		})
	}
}

func TestFillExprsEscapeCredentials(t *testing.T) {
	// credentials with quotes/backslashes/newlines must not break the JS expression
	cases := map[string]string{
		"username": fillUsernameExpr(`a"b\c`),
		"password": fillPasswordExpr(`a"b\c`),
	}

	for field, expr := range cases {
		// the raw (unescaped) credential must not appear verbatim
		if strings.Contains(expr, `a"b\c`) {
			t.Errorf("%s should be JSON-escaped, not embedded raw:\n%s", field, expr)
		}
		if !strings.Contains(expr, `"a\"b\\c"`) {
			t.Errorf("expected JSON-escaped %s literal in expression:\n%s", field, expr)
		}
	}
}

func TestFillExprsTargetTheRightForm(t *testing.T) {
	username := fillUsernameExpr("someone")
	if !strings.Contains(username, "form[action='/_sisu/do/step2']") {
		t.Errorf("username step should submit the step2 form:\n%s", username)
	}
	if !strings.Contains(username, "input[name='username']") {
		t.Errorf("username step should fill the username field:\n%s", username)
	}

	password := fillPasswordExpr("secret")
	if !strings.Contains(password, "form[action='/_sisu/do/signin']") {
		t.Errorf("password step should submit the signin form:\n%s", password)
	}
	if !strings.Contains(password, "input[name='password']") {
		t.Errorf("password step should fill the password field:\n%s", password)
	}

	// no unresolved format verbs left in either expression
	for _, expr := range []string{username, password} {
		if strings.Contains(expr, "%!") || strings.Contains(expr, "%[") {
			t.Errorf("expression has unresolved format verbs:\n%s", expr)
		}
	}
}

// TestSubmitsViaFormNavigation guards the reason the login works at all:
// PerimeterX blocks the signin endpoint when the credentials are posted with
// fetch() instead of a real top-level form navigation.
func TestSubmitsViaFormNavigation(t *testing.T) {
	for _, expr := range []string{fillUsernameExpr("someone"), fillPasswordExpr("secret")} {
		if !strings.Contains(expr, "form.submit()") {
			t.Errorf("login step must submit the form as a navigation:\n%s", expr)
		}
		if strings.Contains(expr, "fetch(") {
			t.Errorf("login step must not post credentials with fetch():\n%s", expr)
		}
	}
}
