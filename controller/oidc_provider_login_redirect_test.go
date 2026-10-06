package controller

import (
	"net/url"
	"testing"
)

func TestBuildOIDCLoginURL(t *testing.T) {
	continuePath := "/oauth/authorize?client_id=abc&redirect_uri=http%3A%2F%2Flocalhost%2Fcb&response_type=code&scope=openid+profile&state=s1"
	loginURL := buildOIDCLoginURL(continuePath)

	parsed, err := url.Parse(loginURL)
	if err != nil {
		t.Fatalf("parse loginURL failed: %v", err)
	}
	if parsed.Path != "/sign-in" {
		t.Fatalf("expected /sign-in, got %s", parsed.Path)
	}
	if got := parsed.Query().Get("redirect"); got != continuePath {
		t.Fatalf("unexpected redirect query: got %q want %q", got, continuePath)
	}
}
