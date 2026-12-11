package source

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type fakeDoer struct {
	body   string
	err    error
	url    string
	header http.Header
}

func (f *fakeDoer) Do(_ context.Context, _, rawURL string, header http.Header, _ []byte) ([]byte, error) {
	f.url, f.header = rawURL, header
	return []byte(f.body), f.err
}

func TestFetch(t *testing.T) {
	doer := &fakeDoer{body: `[
		{"id": 3, "name": "", "tag_name": "v1.2.0", "html_url": "https://github.com/o/r/releases/tag/v1.2.0"},
		{"id": 2, "name": "draft", "tag_name": "v1.1.1", "html_url": "https://github.com/o/r/releases/tag/v1.1.1", "draft": true},
		{"id": 1, "name": "First", "tag_name": "v1.0.0", "html_url": "https://github.com/o/r/releases/tag/v1.0.0"}
	]`}
	src := &GitHubReleases{Client: doer, Repo: "o/r", Token: "tok", BaseURL: "https://example.test"}

	items, err := src.Fetch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []Item{
		{ID: "3", Title: "v1.2.0", URL: "https://github.com/o/r/releases/tag/v1.2.0"},
		{ID: "1", Title: "First", URL: "https://github.com/o/r/releases/tag/v1.0.0"},
	}
	if len(items) != len(want) {
		t.Fatalf("items = %+v", items)
	}
	for i := range want {
		if items[i] != want[i] {
			t.Errorf("items[%d] = %+v, want %+v", i, items[i], want[i])
		}
	}
	if doer.url != "https://example.test/repos/o/r/releases?per_page=20" {
		t.Errorf("url = %q", doer.url)
	}
	if got := doer.header.Get("Authorization"); got != "Bearer tok" {
		t.Errorf("Authorization = %q", got)
	}
}

func TestFetchWithoutTokenSendsNoAuthorization(t *testing.T) {
	doer := &fakeDoer{body: `[]`}
	if _, err := (&GitHubReleases{Client: doer, Repo: "o/r"}).Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := doer.header["Authorization"]; ok {
		t.Error("Authorization header must not be sent without a token")
	}
	if !strings.HasPrefix(doer.url, "https://api.github.com/") {
		t.Errorf("url = %q", doer.url)
	}
}

func TestFetchErrors(t *testing.T) {
	tests := map[string]*GitHubReleases{
		"invalid repo":   {Client: &fakeDoer{body: `[]`}, Repo: "../../etc"},
		"request failed": {Client: &fakeDoer{err: errors.New("boom")}, Repo: "o/r"},
		"not json":       {Client: &fakeDoer{body: `<html>blocked</html>`}, Repo: "o/r"},
		"non-https url":  {Client: &fakeDoer{body: `[{"id":1,"name":"x","html_url":"javascript:alert(1)"}]`}, Repo: "o/r"},
		"missing id":     {Client: &fakeDoer{body: `[{"name":"x","html_url":"https://example.test/"}]`}, Repo: "o/r"},
	}
	for name, src := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := src.Fetch(t.Context()); err == nil {
				t.Fatal("want error")
			}
		})
	}
}
