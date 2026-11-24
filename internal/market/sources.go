package market

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/marketindex"
	"smarthome/internal/store"
)

// OfficialID is the ID of the built-in official source.
const OfficialID = "official"

// OfficialURL and OfficialKey are the address and public key of the official
// source (spec §4.4). While either is empty the source is not seeded. The key
// comes from marketindex.OfficialKey, which the app supervisor trusts too.
var (
	OfficialURL string
	OfficialKey = marketindex.OfficialKey
)

// Errors returned by Sources.
var (
	ErrNotFound = errors.New("market: nicht gefunden")
	ErrInvalid  = errors.New("market: ungültig")
	// ErrTypeNotSupported: the package type is not offered (templates).
	ErrTypeNotSupported = errors.New("market: Pakettyp wird nicht unterstützt")
	// ErrConflict: a source with this URL exists already.
	ErrConflict = errors.New("market: Quelle existiert schon")
	// ErrInUse: installed packages reference the source.
	ErrInUse = errors.New("market: Quelle hat installierte Pakete")
	// ErrFetch: Add could not load or verify the source's index.
	ErrFetch = errors.New("market: Index der Quelle nicht nutzbar")
	// ErrOfficialKey: the official source's key is built in.
	ErrOfficialKey = errors.New("market: der Schlüssel der offiziellen Quelle lässt sich nicht ändern")
	// ErrOfficial: the official source can be disabled but not removed.
	ErrOfficial = errors.New("market: die offizielle Quelle lässt sich nicht löschen")
	// ErrStoredIndex: the stored index of a source no longer parses (rules
	// tightened since it was fetched); the next refresh replaces it.
	ErrStoredIndex = errors.New("market: gespeicherter Index unlesbar")
)

// Source is a package source with the state of its last fetches.
type Source struct {
	ID, Name, URL, PublicKey string
	Enabled, Prerelease      bool
	Serial                   int64
	FetchedAt, CheckedAt     *time.Time // last success, last attempt
	LastError                string
	Official                 bool
}

// Patch changes a source; nil fields stay. A new PublicKey is accepted
// only if the source's index verifies with it (key rotation).
type Patch struct {
	Name                *string
	Enabled, Prerelease *bool
	PublicKey           *string
}

// Installed is a package installed from a source.
type Installed struct {
	Type, PackageID, SourceID, Version, PreviousVersion, SHA256, State, Error string
	// PreviousSHA256 is the artifact hash of PreviousVersion (Rollback
	// records it as SHA256, which Restore pins).
	PreviousSHA256         string
	InstalledAt, UpdatedAt time.Time
}

// Sources stores the sources, fetches their indexes and caches their media.
type Sources struct {
	db       *store.DB
	httpc    *http.Client
	mediaDir string
	now      func() time.Time

	// OnIndex, if set, runs in the background after a source's index was
	// fetched, verified and stored (Task 9 hands it to the supervisor);
	// ctx ends with Close.
	OnIndex func(ctx context.Context, src Source, data []byte, sig string)

	// FirstDelay and Interval drive Run (spec §4.3); tests shorten them.
	FirstDelay, Interval time.Duration

	mu sync.Mutex // serializes refreshes: the serial rule is read-then-write

	// Media prefetch runs in the background, one run per source at a time.
	root        context.Context
	stop        context.CancelFunc
	wg          sync.WaitGroup
	pmu         sync.Mutex
	prefetching map[string]bool

	// mediaMu: a prefetch run holds the read lock, cleanup the write lock.
	mediaMu sync.RWMutex

	// blocked tells whether a non-local source may not dial "ip:port"; tests replace it.
	blocked func(address string) bool

	// resolve looks up a source host; tests replace it.
	resolve func(ctx context.Context, host string) ([]net.IP, error)
}

// NewSources creates the store. httpc is kept for callers' signature only:
// every fetch uses ContentClient (address-checked, 30 s per request, at most
// 5 redirects).
func NewSources(db *store.DB, httpc *http.Client, mediaDir string, clock func() time.Time) *Sources {
	if clock == nil {
		clock = time.Now
	}
	root, stop := context.WithCancel(context.Background())
	return &Sources{db: db, httpc: httpc, mediaDir: mediaDir, now: clock,
		FirstDelay: time.Minute, Interval: 6 * time.Hour,
		root: root, stop: stop, prefetching: map[string]bool{}, resolve: defaultResolve, blocked: blockedAddr}
}

// Close stops the background media prefetch and OnIndex hooks and waits
// for them.
func (s *Sources) Close() {
	s.stop()
	s.wg.Wait()
}

// Wait blocks until running media prefetches and OnIndex hooks are done
// (for tests).
func (s *Sources) Wait() { s.wg.Wait() }

const sourceCols = `id, name, url, public_key, enabled, prerelease, serial, fetched_at, checked_at, last_error`

type rowScanner interface{ Scan(dest ...any) error }

func scanSource(r rowScanner) (Source, error) {
	var s Source
	var enabled, pre int
	var fetched, checked sql.NullString
	if err := r.Scan(&s.ID, &s.Name, &s.URL, &s.PublicKey, &enabled, &pre, &s.Serial, &fetched, &checked, &s.LastError); err != nil {
		return Source{}, err
	}
	s.Enabled, s.Prerelease, s.Official = enabled != 0, pre != 0, s.ID == OfficialID
	s.FetchedAt, s.CheckedAt = parseNullTime(fetched), parseNullTime(checked)
	return s, nil
}

func parseNullTime(n sql.NullString) *time.Time {
	if !n.Valid || n.String == "" {
		return nil
	}
	t, err := store.ParseTime(n.String)
	if err != nil {
		return nil
	}
	return &t
}

// Seed inserts the official source if OfficialURL and OfficialKey are set
// and it is missing.
func (s *Sources) Seed(ctx context.Context) error {
	if OfficialURL == "" || OfficialKey == "" {
		return nil
	}
	// A bad built-in key is a build error; it is not hidden by seeding it.
	if _, err := ParsePublicKey(OfficialKey); err != nil {
		return fmt.Errorf("offizielle Quelle: %w", err)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO market_sources (id, name, url, public_key, created_at)
		VALUES (?, 'Offizielle Quelle', ?, ?, ?) ON CONFLICT DO NOTHING`,
		OfficialID, normalizeURL(OfficialURL), strings.TrimSpace(OfficialKey), store.FormatTime(s.now()))
	return err
}

// normalizeURL drops trailing slashes so that "<url>/index.json" has a
// single slash and the same source is not added twice.
func normalizeURL(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }

// List returns all sources: official first, then by name (case-insensitive).
func (s *Sources) List(ctx context.Context) ([]Source, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sourceCols+` FROM market_sources`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Official != b.Official {
			return a.Official
		}
		if an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name); an != bn {
			return an < bn
		}
		return a.ID < b.ID
	})
	return out, nil
}

// Get returns a source by ID.
func (s *Sources) Get(ctx context.Context, id string) (Source, error) {
	src, err := scanSource(s.db.QueryRowContext(ctx, `SELECT `+sourceCols+` FROM market_sources WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, ErrNotFound
	}
	return src, err
}

// Add fetches and verifies the source's index first and stores the source
// only on success. An empty name falls back to the index's name.
func (s *Sources) Add(ctx context.Context, name, rawURL, key string) (Source, error) {
	u := normalizeURL(rawURL)
	if pu, err := url.Parse(u); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" || pu.User != nil {
		return Source{}, fmt.Errorf("%w: Adresse muss eine absolute http(s)-Adresse ohne Zugangsdaten sein", ErrInvalid)
	}
	pk, err := ParsePublicKey(key)
	if err != nil {
		return Source{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM market_sources WHERE url = ?`, u).Scan(&n); err != nil {
		return Source{}, err
	}
	if n > 0 {
		return Source{}, ErrConflict
	}
	idx, data, sig, err := s.fetchIndex(ctx, u, pk)
	if err != nil {
		return Source{}, fmt.Errorf("%w: %w", ErrFetch, err)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = idx.Name
	}
	if name == "" {
		name = u
	}
	now := store.FormatTime(s.now())
	id := ids.New()
	_, err = s.db.ExecContext(ctx, `INSERT INTO market_sources
		(id, name, url, public_key, serial, index_json, index_sig, fetched_at, checked_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, name, u, pk.String(), idx.Serial, data, sig, now, now, now)
	if store.IsUniqueViolation(err) {
		return Source{}, ErrConflict
	}
	if err != nil {
		return Source{}, err
	}
	src, err := s.Get(ctx, id)
	if err != nil {
		return Source{}, err
	}
	s.afterIndex(src, idx, data, sig)
	return src, nil
}

// Update changes name, enabled, prerelease and the public key of a source.
// A new key is applied only if the index and signature fetched now verify
// with it and pass the serial rule; key and index are then stored
// together, under the refresh lock. Otherwise nothing changes (ErrInvalid
// for a malformed key, ErrFetch for a failed fetch or check, ErrOfficialKey
// for the official source).
func (s *Sources) Update(ctx context.Context, id string, p Patch) error {
	if p.PublicKey != nil {
		return s.updateWithKey(ctx, id, p)
	}
	cur, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := cur.apply(p); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE market_sources SET name = ?, enabled = ?, prerelease = ? WHERE id = ?`,
		cur.Name, b2i(cur.Enabled), b2i(cur.Prerelease), id)
	return err
}

// updateWithKey is Update with a new public key.
func (s *Sources) updateWithKey(ctx context.Context, id string, p Patch) error {
	if id == OfficialID {
		return ErrOfficialKey
	}
	pk, err := ParsePublicKey(strings.TrimSpace(*p.PublicKey))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	src, idx, data, sig, err := func() (Source, Index, []byte, string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		cur, err := s.Get(ctx, id)
		if err != nil {
			return Source{}, Index{}, nil, "", err
		}
		if err := cur.apply(p); err != nil {
			return Source{}, Index{}, nil, "", err
		}
		cur.PublicKey = pk.String()
		idx, data, sig, err := s.refresh(ctx, cur)
		if err != nil {
			return Source{}, Index{}, nil, "", fmt.Errorf("%w: %w", ErrFetch, err)
		}
		now := store.FormatTime(s.now())
		if _, err := s.db.ExecContext(ctx, `UPDATE market_sources SET name = ?, enabled = ?, prerelease = ?,
			public_key = ?, serial = ?, index_json = ?, index_sig = ?, fetched_at = ?, checked_at = ?, last_error = ''
			WHERE id = ?`, cur.Name, b2i(cur.Enabled), b2i(cur.Prerelease), cur.PublicKey, idx.Serial, data, sig,
			now, now, id); err != nil {
			return Source{}, Index{}, nil, "", err
		}
		src, err := s.Get(ctx, id)
		return src, idx, data, sig, err
	}()
	if err != nil {
		return err
	}
	s.afterIndex(src, idx, data, sig)
	return nil
}

// apply sets the name, enabled and prerelease fields of p.
func (cur *Source) apply(p Patch) error {
	if p.Name != nil {
		cur.Name = strings.TrimSpace(*p.Name)
		if cur.Name == "" {
			return fmt.Errorf("%w: Name fehlt", ErrInvalid)
		}
	}
	if p.Enabled != nil {
		cur.Enabled = *p.Enabled
	}
	if p.Prerelease != nil {
		cur.Prerelease = *p.Prerelease
	}
	return nil
}

// Remove deletes a source. It refuses the official source (ErrOfficial) and
// sources with installed packages (ErrInUse).
func (s *Sources) Remove(ctx context.Context, id string) error {
	if id == OfficialID {
		return ErrOfficial
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM market_installed WHERE source_id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrInUse
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM market_sources WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

const installedCols = `type, package_id, source_id, version, previous_version, sha256, previous_sha256, state, error, installed_at, updated_at`

func scanInstalled(r rowScanner) (Installed, error) {
	var in Installed
	var created, updated string
	if err := r.Scan(&in.Type, &in.PackageID, &in.SourceID, &in.Version, &in.PreviousVersion,
		&in.SHA256, &in.PreviousSHA256, &in.State, &in.Error, &created, &updated); err != nil {
		return Installed{}, err
	}
	in.InstalledAt, _ = store.ParseTime(created)
	in.UpdatedAt, _ = store.ParseTime(updated)
	return in, nil
}

// ListInstalled returns all installed packages by type, then ID.
func (s *Sources) ListInstalled(ctx context.Context) ([]Installed, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+installedCols+` FROM market_installed ORDER BY type, package_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Installed{}
	for rows.Next() {
		in, err := scanInstalled(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// GetInstalled returns one installed package, ErrNotFound if there is none.
func (s *Sources) GetInstalled(ctx context.Context, typ, id string) (Installed, error) {
	in, err := scanInstalled(s.db.QueryRowContext(ctx,
		`SELECT `+installedCols+` FROM market_installed WHERE type = ? AND package_id = ?`, typ, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Installed{}, ErrNotFound
	}
	return in, err
}
