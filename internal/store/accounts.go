package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/s1n7ax/remote-agent/internal/domain"
)

const accountCols = `id, kind, label, priority, exhausted_till, warning, utilization, needs_signin, created_at`

func scanAccount(r interface{ Scan(...any) error }) (domain.Account, error) {
	var a domain.Account
	var till sql.NullTime
	err := r.Scan(&a.ID, &a.Kind, &a.Label, &a.Priority, &till, &a.Warning, &a.Utilization, &a.NeedsSignIn, &a.CreatedAt)
	a.ExhaustedTill = timePtr(till)
	return a, err
}

// CreateAccount stores an account with its token: a Claude account's
// subscription token, or a ChatGPT account's credential. An account with no
// kind is a Claude account.
func (s *Store) CreateAccount(ctx context.Context, a domain.Account, token string) (domain.Account, error) {
	a.CreatedAt = now()
	if a.Kind == "" {
		a.Kind = domain.AccountClaude
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO accounts(kind, label, token, priority, created_at) VALUES(?,?,?,?,?)`,
		a.Kind, a.Label, token, a.Priority, a.CreatedAt)
	if err != nil {
		return a, fmt.Errorf("create account: %w", err)
	}
	a.ID, _ = res.LastInsertId()
	return a, nil
}

// Accounts lists accounts of every kind by priority (lowest number first).
func (s *Store) Accounts(ctx context.Context) ([]domain.Account, error) {
	return s.accounts(ctx, `SELECT `+accountCols+` FROM accounts ORDER BY priority, id`)
}

// AccountsOf lists the accounts of one kind by priority.
func (s *Store) AccountsOf(ctx context.Context, kind domain.AccountKind) ([]domain.Account, error) {
	return s.accounts(ctx, `SELECT `+accountCols+` FROM accounts WHERE kind = ? ORDER BY priority, id`, kind)
}

func (s *Store) accounts(ctx context.Context, query string, args ...any) ([]domain.Account, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	defer rows.Close()
	out := []domain.Account{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, fmt.Errorf("scan account: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Account returns one account.
func (s *Store) Account(ctx context.Context, id int64) (domain.Account, error) {
	a, err := scanAccount(s.db.QueryRowContext(ctx, `SELECT `+accountCols+` FROM accounts WHERE id = ?`, id))
	if err != nil {
		return a, notFound(err, "account")
	}
	return a, nil
}

// AccountToken returns an account's token.
func (s *Store) AccountToken(ctx context.Context, id int64) (string, error) {
	var tok string
	if err := s.db.QueryRowContext(ctx, `SELECT token FROM accounts WHERE id = ?`, id).Scan(&tok); err != nil {
		return "", notFound(err, "account")
	}
	return tok, nil
}

// SetAccountToken replaces an account's token and clears its need for a new
// sign-in: a ChatGPT account's refreshed or newly signed-in credential.
func (s *Store) SetAccountToken(ctx context.Context, id int64, token string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE accounts SET token = ?, needs_signin = 0 WHERE id = ?`, token, id)
	if err != nil {
		return fmt.Errorf("update account token: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("account: %w", ErrNotFound)
	}
	return nil
}

// MarkAccountNeedsSignIn records that the provider rejected an account's
// sign-in; SetAccountToken clears it.
func (s *Store) MarkAccountNeedsSignIn(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE accounts SET needs_signin = 1 WHERE id = ?`, id); err != nil {
		return fmt.Errorf("mark account: %w", err)
	}
	return nil
}

// UpdateAccount writes an account's label, priority and usage state; its
// token and its need for a new sign-in change only through SetAccountToken
// and MarkAccountNeedsSignIn.
func (s *Store) UpdateAccount(ctx context.Context, a domain.Account) error {
	_, err := s.db.ExecContext(ctx, `UPDATE accounts SET label=?, priority=?, exhausted_till=?, warning=?, utilization=? WHERE id=?`,
		a.Label, a.Priority, nullTime(a.ExhaustedTill), a.Warning, a.Utilization, a.ID)
	if err != nil {
		return fmt.Errorf("update account: %w", err)
	}
	return nil
}

// DeleteAccount removes an account.
func (s *Store) DeleteAccount(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete account: %w", err)
	}
	return nil
}
