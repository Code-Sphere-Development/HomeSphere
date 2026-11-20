package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// API tokens are "sh_" followed by 32 random bytes in base62. Only their
// SHA-256 is stored: they carry full entropy, so no slow hash is needed,
// and lookup by hash keeps authentication a single indexed query.
const (
	TokenPrefix     = "sh_"
	tokenBytes      = 32
	tokenBase62Len  = 43 // ceil(256 / log2(62))
	base62Alphabet  = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	tokenTouchEvery = time.Minute // last_used_at is written at most this often
)

// ErrTokenInvalid is returned for unknown, malformed, expired and deleted
// tokens and tokens of disabled users.
var ErrTokenInvalid = errors.New("identity: token invalid")

// Token is an API token. Scope is the token's restriction as JSON (its
// meaning is policy.TokenScope's; identity only stores it).
type Token struct {
	ID, UserID, Name string
	Scope            json.RawMessage
	ExpiresAt        *time.Time
	CreatedAt        time.Time
	LastUsedAt       *time.Time
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newTokenString() (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	n := new(big.Int).SetBytes(raw)
	base, mod := big.NewInt(62), new(big.Int)
	out := make([]byte, tokenBase62Len)
	for i := tokenBase62Len - 1; i >= 0; i-- {
		n.DivMod(n, base, mod)
		out[i] = base62Alphabet[mod.Int64()]
	}
	return TokenPrefix + string(out), nil
}

// CreateToken creates an API token for the user and returns it with its
// record; the token itself cannot be retrieved later. expiresAt, if set,
// must lie in the future (ErrInvalidInput); an unknown user is ErrNotFound.
func (s *Service) CreateToken(ctx context.Context, userID, name string, scope json.RawMessage, expiresAt *time.Time) (string, Token, error) {
	name = strings.TrimSpace(name)
	now := s.now()
	if name == "" || !json.Valid(scope) || (expiresAt != nil && !expiresAt.After(now)) {
		return "", Token{}, ErrInvalidInput
	}
	if _, err := s.GetUser(ctx, userID); err != nil {
		return "", Token{}, err
	}
	plain, err := newTokenString()
	if err != nil {
		return "", Token{}, err
	}
	t := Token{ID: ids.New(), UserID: userID, Name: name, Scope: scope, CreatedAt: now}
	var exp any
	if expiresAt != nil {
		e := expiresAt.UTC()
		t.ExpiresAt, exp = &e, store.FormatTime(e)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO api_tokens(id, user_id, name, token_hash, scope_json, expires_at, created_at)
		VALUES (?,?,?,?,?,?,?)`, t.ID, userID, name, hashToken(plain), string(scope), exp, store.FormatTime(now))
	if err != nil {
		return "", Token{}, err
	}
	return plain, t, nil
}

const tokenCols = `id, user_id, name, scope_json, expires_at, created_at, last_used_at`

func scanToken(r rowScanner) (Token, error) {
	var t Token
	var scope, created string
	var expires, used sql.NullString
	if err := r.Scan(&t.ID, &t.UserID, &t.Name, &scope, &expires, &created, &used); err != nil {
		return Token{}, err
	}
	t.Scope = json.RawMessage(scope)
	var err error
	if t.CreatedAt, err = store.ParseTime(created); err != nil {
		return Token{}, err
	}
	if t.ExpiresAt, err = parseNullTime(expires); err != nil {
		return Token{}, err
	}
	if t.LastUsedAt, err = parseNullTime(used); err != nil {
		return Token{}, err
	}
	return t, nil
}

func parseNullTime(v sql.NullString) (*time.Time, error) {
	if !v.Valid {
		return nil, nil
	}
	t, err := store.ParseTime(v.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListTokens returns all tokens, newest first.
func (s *Service) ListTokens(ctx context.Context) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+tokenCols+` FROM api_tokens ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteToken revokes a token and returns what it was.
func (s *Service) DeleteToken(ctx context.Context, id string) (Token, error) {
	var t Token
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		t, err = scanToken(tx.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM api_tokens WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ?`, id)
		return err
	})
	return t, err
}

// AuthenticateToken resolves a token to its record and user. Invalid,
// expired and deleted tokens and tokens of disabled users yield
// ErrTokenInvalid; any other error is a failure to check. last_used_at is
// written at most once a minute.
func (s *Service) AuthenticateToken(ctx context.Context, token string) (Token, User, error) {
	if !strings.HasPrefix(token, TokenPrefix) || len(token) != len(TokenPrefix)+tokenBase62Len {
		return Token{}, User{}, ErrTokenInvalid
	}
	t, err := scanToken(s.db.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM api_tokens WHERE token_hash = ?`, hashToken(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, User{}, ErrTokenInvalid
	}
	if err != nil {
		return Token{}, User{}, err
	}
	now := s.now()
	if t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) {
		return Token{}, User{}, ErrTokenInvalid
	}
	u, err := s.GetUser(ctx, t.UserID)
	if errors.Is(err, ErrNotFound) {
		return Token{}, User{}, ErrTokenInvalid
	}
	if err != nil {
		return Token{}, User{}, err
	}
	if u.Disabled {
		return Token{}, User{}, ErrTokenInvalid
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= tokenTouchEvery {
		if _, err := s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, store.FormatTime(now), t.ID); err != nil {
			return Token{}, User{}, err
		}
		t.LastUsedAt = &now
	}
	return t, u, nil
}
