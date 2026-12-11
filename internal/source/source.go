// Package source は、監視対象から項目の一覧を取得する。
//
// サンプルとして GitHub リポジトリのリリース一覧を取得する。別のものを監視するときは、
// このパッケージを置き換えて []Item を返すようにする (bot パッケージは Item だけに依存する)。
package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Item は通知の単位。ID は取得のたびに変わらない値にする (既読の判定に使う)。
type Item struct {
	ID    string
	Title string
	URL   string
}

// Doer は HTTP リクエストを送る (httpx.Client が満たす)。
type Doer interface {
	Do(ctx context.Context, method, rawURL string, header http.Header, body []byte) ([]byte, error)
}

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// GitHubReleases は GitHub リポジトリのリリースを新しい順に取得する。
type GitHubReleases struct {
	Client  Doer
	Repo    string // "owner/name"
	Token   string // 任意。指定すると API の回数制限が緩くなる
	BaseURL string // テスト用。空なら https://api.github.com
}

// ValidateRepo は "owner/name" の形式かを確かめる。
func ValidateRepo(repo string) error {
	if !repoPattern.MatchString(repo) {
		return fmt.Errorf("repo must be in owner/name form: %q", repo)
	}
	return nil
}

type release struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
	Draft   bool   `json:"draft"`
}

// Fetch はリリースを新しい順に返す。
func (s *GitHubReleases) Fetch(ctx context.Context) ([]Item, error) {
	if err := ValidateRepo(s.Repo); err != nil {
		return nil, err
	}
	baseURL := s.BaseURL
	if baseURL == "" {
		baseURL = "https://api.github.com"
	}
	header := http.Header{
		"Accept":               {"application/vnd.github+json"},
		"X-GitHub-Api-Version": {"2022-11-28"},
	}
	if s.Token != "" {
		header.Set("Authorization", "Bearer "+s.Token)
	}

	body, err := s.Client.Do(ctx, http.MethodGet, baseURL+"/repos/"+s.Repo+"/releases?per_page=20", header, nil)
	if err != nil {
		return nil, fmt.Errorf("fetch releases of %s: %w", s.Repo, err)
	}
	var releases []release
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, fmt.Errorf("parse releases of %s: %w", s.Repo, err)
	}

	items := make([]Item, 0, len(releases))
	for _, r := range releases {
		if r.Draft {
			continue
		}
		// 外から来た値はそのまま信用しない。通知に載せる URL は https だけを通す
		if r.ID == 0 || !strings.HasPrefix(r.HTMLURL, "https://") {
			return nil, errors.New("unexpected release format (the API response may have changed)")
		}
		title := r.Name
		if title == "" {
			title = r.TagName
		}
		items = append(items, Item{ID: strconv.FormatInt(r.ID, 10), Title: title, URL: r.HTMLURL})
	}
	return items, nil
}
