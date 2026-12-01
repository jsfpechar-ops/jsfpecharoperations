package ai

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestAccessBackPathPrefixBoundary(t *testing.T) {
	mk := func(apt int64, returnTo string) string {
		r := httptestPost(returnTo)
		return accessBackPath(r, apt, "/fallback")
	}
	if got := mk(1, "/apartments/10"); got != "/fallback" {
		t.Fatalf("want fallback for cross-apt prefix, got %q", got)
	}
	if got := mk(1, "/apartments/1/extra"); got != "/apartments/1/extra" {
		t.Fatalf("subdir ok: %q", got)
	}
	if got := mk(1, "/apartments/1?view=settings"); got != "/apartments/1?view=settings" {
		t.Fatalf("query ok: %q", got)
	}
	if got := mk(1, "/apartments/1\n"); got != "/fallback" {
		t.Fatalf("reject newline: %q", got)
	}
}

func TestAccessInlineErrRedirectPreservesEntryAdd(t *testing.T) {
	r := httptestPost("/apartments/5?view=settings&section=lock#sec-lock")
	form := &accessForm{Position: 0}
	got := accessInlineErrRedirect(r, 5, form, "/apartments/5/access?add=1#entry-codes")
	if !containsAll(got, "entry_add=1", "section=lock", "#sec-lock") {
		t.Fatalf("got %q", got)
	}
	form.Position = 2
	got = accessInlineErrRedirect(r, 5, form, "/apartments/5/access?edit=2")
	if !containsAll(got, "entry_edit=2", "section=lock") {
		t.Fatalf("got %q", got)
	}
}

func httptestPost(returnTo string) *http.Request {
	r := &http.Request{Method: http.MethodPost}
	r.PostForm = url.Values{"return_to": {returnTo}}
	return r
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
