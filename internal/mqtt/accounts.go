package mqtt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"smarthome/internal/identity"
	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Errors of the account management.
var (
	// ErrNotFound: no account with that id.
	ErrNotFound = errors.New("mqtt: account not found")
	// ErrDuplicate: the username is taken.
	ErrDuplicate = errors.New("mqtt: username taken")
	// ErrInvalid wraps the reason an account or rule was refused.
	ErrInvalid = errors.New("mqtt: invalid account")
)

const (
	// SessionUserPrefix starts the usernames of session accounts; external
	// accounts cannot use it.
	SessionUserPrefix = "plugin-"

	minPasswordLen = 12
	maxPasswordLen = 256
	maxUsernameLen = 64
)

var usernameRE = regexp.MustCompile(`^[A-Za-z0-9._@-]+$`)

// Account is an external MQTT account (never carries the password).
type Account struct {
	ID        string
	Username  string
	ACL       []ACLRule
	CreatedAt time.Time
}

// extAccount is the in-memory form of an external account.
type extAccount struct {
	hash  string
	rules []ACLRule
}

// sessionAccount is a plugin's short-lived account (IssueSessionAccount).
type sessionAccount struct {
	digest [sha256.Size]byte // SHA-256 of the password
	rules  []ACLRule
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func checkUsername(u string) error {
	switch {
	case u == "" || len(u) > maxUsernameLen || !usernameRE.MatchString(u):
		return invalid("username must be 1 to %d characters of letters, digits and . _ @ -", maxUsernameLen)
	case strings.HasPrefix(u, SessionUserPrefix):
		return invalid("username must not start with %q", SessionUserPrefix)
	}
	return nil
}

func checkPassword(p string) error {
	if len(p) < minPasswordLen || len(p) > maxPasswordLen {
		return invalid("password must be %d to %d characters", minPasswordLen, maxPasswordLen)
	}
	return nil
}

func checkRules(rules []ACLRule) error {
	if err := validateRules(rules); err != nil {
		return invalid("%v", err)
	}
	return nil
}

// Accounts lists the external accounts sorted by username.
func (b *Broker) Accounts(ctx context.Context) ([]Account, error) {
	rows, err := b.db.QueryContext(ctx,
		`SELECT id, username, acl_json, created_at FROM mqtt_accounts ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		var aclJSON, created string
		if err := rows.Scan(&a.ID, &a.Username, &aclJSON, &created); err != nil {
			return nil, err
		}
		if a.ACL, err = decodeRules(aclJSON); err != nil {
			return nil, fmt.Errorf("mqtt: account %s: %w", a.ID, err)
		}
		if a.CreatedAt, err = store.ParseTime(created); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func decodeRules(s string) ([]ACLRule, error) {
	rules := []ACLRule{}
	if err := json.Unmarshal([]byte(s), &rules); err != nil {
		return nil, err
	}
	return rules, nil
}

func encodeRules(rules []ACLRule) (string, error) {
	if rules == nil {
		rules = []ACLRule{}
	}
	b, err := json.Marshal(rules)
	return string(b), err
}

// CreateAccount adds an external account; the password is stored hashed
// like user passwords.
func (b *Broker) CreateAccount(ctx context.Context, username, password string, acl []ACLRule) (Account, error) {
	if err := checkUsername(username); err != nil {
		return Account{}, err
	}
	if err := checkPassword(password); err != nil {
		return Account{}, err
	}
	if err := checkRules(acl); err != nil {
		return Account{}, err
	}
	hash, err := identity.HashPassword(password)
	if err != nil {
		return Account{}, err
	}
	aclJSON, err := encodeRules(acl)
	if err != nil {
		return Account{}, err
	}
	a := Account{ID: ids.New(), Username: username, ACL: append([]ACLRule{}, acl...), CreatedAt: time.Now().UTC()}
	_, err = b.db.ExecContext(ctx,
		`INSERT INTO mqtt_accounts(id, username, password_hash, acl_json, created_at) VALUES (?, ?, ?, ?, ?)`,
		a.ID, a.Username, hash, aclJSON, store.FormatTime(a.CreatedAt))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Account{}, ErrDuplicate
		}
		return Account{}, err
	}
	if err := b.reload(ctx); err != nil {
		return Account{}, err
	}
	return a, nil
}

// UpdateAccount changes the password (if not nil) and/or replaces the ACL
// (if not nil). Open connections of the account are closed, so that the
// change applies to them at once.
func (b *Broker) UpdateAccount(ctx context.Context, id string, password *string, acl []ACLRule) error {
	if password != nil {
		if err := checkPassword(*password); err != nil {
			return err
		}
	}
	if acl != nil {
		if err := checkRules(acl); err != nil {
			return err
		}
	}
	var username string
	if err := b.db.QueryRowContext(ctx, `SELECT username FROM mqtt_accounts WHERE id = ?`, id).Scan(&username); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if password != nil {
		hash, err := identity.HashPassword(*password)
		if err != nil {
			return err
		}
		if _, err := b.db.ExecContext(ctx, `UPDATE mqtt_accounts SET password_hash = ? WHERE id = ?`, hash, id); err != nil {
			return err
		}
	}
	if acl != nil {
		aclJSON, err := encodeRules(acl)
		if err != nil {
			return err
		}
		if _, err := b.db.ExecContext(ctx, `UPDATE mqtt_accounts SET acl_json = ? WHERE id = ?`, aclJSON, id); err != nil {
			return err
		}
	}
	if err := b.reload(ctx); err != nil {
		return err
	}
	b.disconnectUser(username)
	return nil
}

// DeleteAccount removes an external account and closes its connections.
func (b *Broker) DeleteAccount(ctx context.Context, id string) error {
	var username string
	if err := b.db.QueryRowContext(ctx, `SELECT username FROM mqtt_accounts WHERE id = ?`, id).Scan(&username); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if _, err := b.db.ExecContext(ctx, `DELETE FROM mqtt_accounts WHERE id = ?`, id); err != nil {
		return err
	}
	if err := b.reload(ctx); err != nil {
		return err
	}
	b.disconnectUser(username)
	return nil
}

// reload replaces the in-memory copy of the external accounts (the broker
// authenticates and checks the ACL against it) with the database's.
func (b *Broker) reload(ctx context.Context) error {
	rows, err := b.db.QueryContext(ctx, `SELECT username, password_hash, acl_json FROM mqtt_accounts`)
	if err != nil {
		return err
	}
	defer rows.Close()
	m := map[string]*extAccount{}
	for rows.Next() {
		var user, hash, aclJSON string
		if err := rows.Scan(&user, &hash, &aclJSON); err != nil {
			return err
		}
		rules, err := decodeRules(aclJSON)
		if err != nil {
			// A corrupt ACL must not widen access: the account gets none.
			b.log.Error("mqtt: unreadable ACL, account has no access", "username", user, "err", err)
			rules = nil
		}
		m[user] = &extAccount{hash: hash, rules: rules}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	b.external = m
	b.mu.Unlock()
	return nil
}

// IssueSessionAccount creates a short-lived account for a plugin process:
// it may read and write below each of topicPrefixes (the prefix itself and
// "<prefix>/#") and read $SYS/#. Prefixes that are empty, contain wildcards
// or start with "$" are ignored. revoke removes the account and closes its
// connections; it is idempotent.
func (b *Broker) IssueSessionAccount(pluginID string, topicPrefixes []string) (username, password string, revoke func()) {
	var rules []ACLRule
	for _, p := range topicPrefixes {
		if p == "" || strings.HasPrefix(p, "$") || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") ||
			strings.ContainsAny(p, "#+") || validFilter(p) != nil {
			b.log.Warn("mqtt: ignoring invalid topic prefix", "plugin", pluginID, "prefix", p)
			continue
		}
		rules = append(rules,
			ACLRule{Pattern: p, Read: true, Write: true},
			ACLRule{Pattern: p + "/#", Read: true, Write: true})
	}
	rules = append(rules, ACLRule{Pattern: "$SYS/#", Read: true})
	username = SessionUserPrefix + sanitizeID(pluginID) + "-" + randomString(6)
	password = randomString(32)
	b.mu.Lock()
	b.sessions[username] = &sessionAccount{digest: sha256.Sum256([]byte(password)), rules: rules}
	b.mu.Unlock()
	revoke = func() {
		b.mu.Lock()
		_, existed := b.sessions[username]
		delete(b.sessions, username)
		b.mu.Unlock()
		if existed {
			b.disconnectUser(username)
		}
	}
	return username, password, revoke
}

// sanitizeID keeps the characters usernames may contain.
func sanitizeID(id string) string {
	return strings.Map(func(r rune) rune {
		if r < 128 && usernameRE.MatchString(string(r)) {
			return r
		}
		return '_'
	}, id)
}

// randomString returns n random bytes, base64url-encoded without padding
// (6 bytes give the 8 characters of the username suffix).
func randomString(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic("mqtt: random: " + err.Error()) // no entropy: nothing safe to do
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// authenticate checks a username and password of a client at remote.
// Session passwords are compared in constant time, unthrottled. External passwords are
// verified with the identity package's Argon2id, also for unknown users
// (against a dummy hash, so that timing does not tell which usernames
// exist); that is bounded and throttled, see throttle.go.
func (b *Broker) authenticate(username string, password []byte, remote string) bool {
	if username == "" {
		return false
	}
	// Plugin session accounts first: their 32-byte random passwords cannot be
	// guessed, so neither the throttling nor the verification slots apply
	// (stale clients retrying revoked credentials must not lock out the
	// plugins, which all connect from the loopback address). Failures here
	// do not count toward the IP or username budget.
	b.mu.RLock()
	sess := b.sessions[username]
	ext := b.external[username]
	b.mu.RUnlock()
	if sess != nil {
		d := sha256.Sum256(password)
		return subtle.ConstantTimeCompare(d[:], sess.digest[:]) == 1
	}
	if strings.HasPrefix(username, SessionUserPrefix) {
		return false // unknown or revoked session account; external ones cannot have this prefix
	}
	now := b.now()
	ip := remoteIP(remote)
	if b.ipFailures.blocked(ip, now) || b.userFailures.blocked(username, now) {
		return false
	}
	select {
	case b.verifySem <- struct{}{}:
		defer func() { <-b.verifySem }()
	default:
		b.log.Warn("mqtt: too many password verifications, connection refused", "remote", remote)
		return false // busy: not counted as a failure of the client
	}
	n := b.verifying.Add(1)
	defer b.verifying.Add(-1)
	for {
		m := b.maxVerifying.Load()
		if n <= m || b.maxVerifying.CompareAndSwap(m, n) {
			break
		}
	}
	hash := dummyHash()
	if ext != nil {
		hash = ext.hash
	}
	ok, err := identity.VerifyPassword(hash, string(password))
	if ext != nil && err == nil && ok {
		return true
	}
	b.ipFailures.fail(ip, now)
	b.userFailures.fail(username, now)
	return false
}

// rulesFor returns the ACL of an authenticated username (none if the
// account is gone).
func (b *Broker) rulesFor(username string) []ACLRule {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if s := b.sessions[username]; s != nil {
		return s.rules
	}
	if e := b.external[username]; e != nil {
		return e.rules
	}
	return nil
}
