package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// The browser UI is compiled into the binary. If an asset ever stopped being
// served, `omniharness serve` would answer its own page with a 404 and the only
// sign would be a blank window.
func TestWebUIServesEveryEmbeddedAsset(t *testing.T) {
	handler := webUIHandler()
	for path, want := range webUIRoutes {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != want.contentType {
			t.Errorf("GET %s content-type = %q, want %q", path, got, want.contentType)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("GET %s served an empty body", path)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("GET %s is missing nosniff", path)
		}
	}
}

// A typo'd API path must not come back 200 with a page in it: a client parses
// that as JSON and reports a confusing error far from the cause.
func TestWebUIUnknownPathIs404WithNoPage(t *testing.T) {
	handler := webUIHandler()
	for _, path := range []string{"/nope", "/v1/tasks/typo", "/app.js.bak", "/../go.mod"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
		if body := rec.Body.String(); strings.Contains(strings.ToLower(body), "<!doctype") {
			t.Errorf("GET %s answered with the page:\n%s", path, body)
		}
	}
}

// The promise the whole embed exists for: the UI works with no network of its
// own. One CDN tag would quietly break that for everybody who runs this on a
// machine that is not online.
func TestWebUIAssetsReferenceNoExternalURL(t *testing.T) {
	// Anything that would make the browser fetch from somewhere else: http(s),
	// protocol-relative URLs, and imports or scripts with an absolute origin.
	external := regexp.MustCompile(`(?i)https?://|//[a-z0-9-]+\.[a-z]{2,}/|@import\s+url\("?https?:|<(?:script|link|img|iframe)[^>]*(?:src|href)\s*=\s*["'](?:https?:)?//`)
	for _, name := range []string{"webui/index.html", "webui/app.js"} {
		body, err := webUI.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if match := external.Find(body); match != nil {
			t.Errorf("%s references an external URL: %q", name, match)
		}
	}
}

// The page has to carry the shared vocabulary, or it has drifted from the
// terminal UI without anyone noticing. docs/ux-states.md is the source.
func TestWebUIShowsTheSharedStateWords(t *testing.T) {
	body, err := webUI.ReadFile("webui/app.js")
	if err != nil {
		t.Fatalf("read app.js: %v", err)
	}
	for _, word := range []string{
		"ready", "thinking", "tool running", "waiting for approval",
		"verifying", "repairing", "done", "failed", "cancelled",
	} {
		if !strings.Contains(string(body), word) {
			t.Errorf("the web UI never mentions the %q state", word)
		}
	}
}

// GET / and HEAD must not disagree about what exists.
func TestWebUIHeadServesTheHeadersWithoutABody(t *testing.T) {
	handler := webUIHandler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD / = %d, want 200", rec.Code)
	}
	if body, _ := io.ReadAll(rec.Body); len(body) != 0 {
		t.Errorf("HEAD / returned %d bytes of body", len(body))
	}
}
