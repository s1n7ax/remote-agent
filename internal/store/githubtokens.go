package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

// ErrDuplicate is returned when a GitHub token is already stored.
var ErrDuplicate = errors.New("already stored")

const githubTokenCols = `id, label, owner, repos, expires_at, broken, error, checked_at, expiry_warned, created_at`

// TokenHash is the hash a GitHub token is found by.
func TokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func scanGitHubToken(r interface{ Scan(...any) error }) (domain.GitHubToken, error) {
	var t domain.GitHubToken
	var repos string
	var expires, checked, warned sql.NullTime
	err := r.Scan(&t.ID, &t.Label, &t.Owner, &repos, &expires, &t.Broken, &t.Error, &checked, &warned, &t.CreatedAt)
	if err != nil {
		return t, err
	}
	t.ExpiresAt, t.CheckedAt, t.ExpiryWarned = timePtr(expires), timePtr(checked), timePtr(warned)
	t.Repos = []string{}
	if err := json.Unmarshal([]byte(repos), &t.Repos); err != nil {
		return t, fmt.Errorf("github token %d repos: %w", t.ID, err)
	}
	return t, nil
}

// CreateGitHubToken stores a GitHub token; ErrDuplicate when the same token
// is already stored.
func (s *Store) CreateGitHubToken(ctx context.Context, t domain.GitHubToken, token string) (domain.GitHubToken, error) {
	t.CreatedAt = now()
	if t.Repos == nil {
		t.Repos = []string{}
	}
	repos, _ := json.Marshal(t.Repos)
	hash := TokenHash(token)
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM github_tokens WHERE token_hash = ?`, hash).Scan(&n); err != nil {
		return t, fmt.Errorf("create github token: %w", err)
	}
	if n > 0 {
		return t, fmt.Errorf("github token: %w", ErrDuplicate)
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO github_tokens(label, token, token_hash, owner, repos, expires_at, broken, error, checked_at, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		t.Label, token, hash, t.Owner, string(repos), nullTime(t.ExpiresAt), t.Broken, t.Error, nullTime(t.CheckedAt), t.CreatedAt)
	if err != nil {
		return t, fmt.Errorf("create github token: %w", err)
	}
	t.ID, _ = res.LastInsertId()
	return t, nil
}

// GitHubTokens lists the GitHub tokens in the order they were added.
func (s *Store) GitHubTokens(ctx context.Context) ([]domain.GitHubToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+githubTokenCols+` FROM github_tokens ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list github tokens: %w", err)
	}
	defer rows.Close()
	out := []domain.GitHubToken{}
	for rows.Next() {
		t, err := scanGitHubToken(rows)
		if err != nil {
			return nil, fmt.Errorf("scan github token: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GitHubToken returns one GitHub token, without its secret.
func (s *Store) GitHubToken(ctx context.Context, id int64) (domain.GitHubToken, error) {
	t, err := scanGitHubToken(s.db.QueryRowContext(ctx, `SELECT `+githubTokenCols+` FROM github_tokens WHERE id = ?`, id))
	if err != nil {
		return t, notFound(err, "github token")
	}
	return t, nil
}

// GitHubTokenSecret returns a GitHub token's secret.
func (s *Store) GitHubTokenSecret(ctx context.Context, id int64) (string, error) {
	var tok string
	if err := s.db.QueryRowContext(ctx, `SELECT token FROM github_tokens WHERE id = ?`, id).Scan(&tok); err != nil {
		return "", notFound(err, "github token")
	}
	return tok, nil
}

// UpdateGitHubToken writes what GitHub said about a token and its warning
// state; the label and the secret never change.
func (s *Store) UpdateGitHubToken(ctx context.Context, t domain.GitHubToken) error {
	if t.Repos == nil {
		t.Repos = []string{}
	}
	repos, _ := json.Marshal(t.Repos)
	_, err := s.db.ExecContext(ctx, `UPDATE github_tokens SET owner=?, repos=?, expires_at=?, broken=?, error=?, checked_at=?, expiry_warned=? WHERE id=?`,
		t.Owner, string(repos), nullTime(t.ExpiresAt), t.Broken, t.Error, nullTime(t.CheckedAt), nullTime(t.ExpiryWarned), t.ID)
	if err != nil {
		return fmt.Errorf("update github token: %w", err)
	}
	return nil
}

// DeleteGitHubToken removes a GitHub token.
func (s *Store) DeleteGitHubToken(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM github_tokens WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete github token: %w", err)
	}
	return nil
}
