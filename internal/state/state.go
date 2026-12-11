// Package state は、通知済みの項目を JSON ファイルに保存する。
//
// ファイルはリポジトリにコミットして、実行をまたいで引き継ぐ (ワークフローが commit / push する)。
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	currentVersion = 1
	// maxSeen は覚えておく ID の上限。取得する件数より十分大きくする
	// (小さいと、古い項目を忘れて通知し直してしまう)。
	maxSeen = 500
)

// State は実行をまたいで引き継ぐ状態。
type State struct {
	Version   int       `json:"version"`
	Seen      []string  `json:"seen"` // 通知済みの ID (古い順)
	UpdatedAt time.Time `json:"updated_at"`

	fresh bool // ファイルが無かった (初回の実行)
	dirty bool // 保存が必要
}

// Load は状態を読む。ファイルが無いときは空の状態を返す (初回の実行)。
//
// 壊れたファイルはエラーにする。空の状態として続けると、全件を新着として通知し直した
// うえに、壊れる前の記録を上書きしてしまう。
func Load(path string) (*State, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: 起動時の引数で指定された状態ファイルを読む
	if errors.Is(err, fs.ErrNotExist) {
		return &State{Version: currentVersion, fresh: true}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse state %s: %w", path, err)
	}
	if s.Version != currentVersion {
		return nil, fmt.Errorf("unsupported state version %d in %s (want %d)", s.Version, path, currentVersion)
	}
	return &s, nil
}

// Fresh は、状態ファイルがまだ無い初回の実行かどうかを返す。
func (s *State) Fresh() bool { return s.fresh }

// Dirty は、Load のあとに変更があったかどうかを返す。
func (s *State) Dirty() bool { return s.dirty }

// Has は通知済みかどうかを返す。
func (s *State) Has(id string) bool { return slices.Contains(s.Seen, id) }

// Add は通知済みとして記録する。上限を超えたら古いものから忘れる。
func (s *State) Add(id string) {
	if s.Has(id) {
		return
	}
	s.Seen = append(s.Seen, id)
	if len(s.Seen) > maxSeen {
		s.Seen = slices.Clone(s.Seen[len(s.Seen)-maxSeen:])
	}
	s.dirty = true
}

// Save は状態を書き出す。一時ファイルに書いてから置き換えるので、途中で止まっても
// 壊れたファイルは残らない。
func (s *State) Save(path string, now time.Time) error {
	s.UpdatedAt = now.UTC().Truncate(time.Second)
	if s.Seen == nil {
		s.Seen = []string{}
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary state file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) //nolint:errcheck // 置き換えに成功したあとは存在しない

	if _, err := tmp.Write(data); err != nil {
		tmp.Close() //nolint:errcheck,gosec // 書き込みの失敗を優先して返す
		return fmt.Errorf("write state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write state: %w", err)
	}
	// git で管理するファイルなので、誰でも読める通常の権限にする
	if err := os.Chmod(tmpName, 0o644); err != nil { //nolint:gosec // G302: コミットする公開ファイル
		return fmt.Errorf("write state: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace state: %w", err)
	}
	s.fresh, s.dirty = false, false
	return nil
}
