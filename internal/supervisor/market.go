package supervisor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"smarthome/internal/marketindex"
)

// MarketKeysEnv names the environment variable with the public keys of the
// private market sources the supervisor trusts (comma-separated).
const MarketKeysEnv = "SMARTHOME_SUPERVISOR_MARKET_KEYS"

// Labels of a container created from a market index version.
const (
	LabelMarketSource  = "smarthome.market.source"
	LabelMarketVersion = "smarthome.market.version"
)

var (
	// ErrUnknownKey: the key ID is not in the supervisor's trust root.
	ErrUnknownKey = errors.New("market key is not trusted by the supervisor")
	// ErrBadSignature: the index signature does not verify.
	ErrBadSignature = errors.New("market index signature is invalid")
	// ErrInvalidIndex: the index or one of its app entries is invalid.
	ErrInvalidIndex = errors.New("market index is invalid")
	// ErrSerialRollback: the index is older than the stored one, or has the
	// same serial with other content.
	ErrSerialRollback = errors.New("market index is older than the imported one")
	// ErrIDTaken: a market app ID belongs to the embedded catalog.
	ErrIDTaken = errors.New("the app id belongs to the embedded catalog")
	// ErrNameTaken: a container or volume name of the app is (or could be)
	// another app's.
	ErrNameTaken = errors.New("a container or volume name of the app belongs to another app")
	// ErrInvalidRequest: the request combines fields that do not fit.
	ErrInvalidRequest = errors.New("invalid request")
)

// TrustRoot maps a key ID to the public key of a market source whose app
// entries the supervisor accepts.
type TrustRoot map[string]marketindex.PublicKey

// LoadTrustRoot builds the trust root from the built-in official key (may be
// empty) and env, the comma-separated public key texts of
// SMARTHOME_SUPERVISOR_MARKET_KEYS. Keys never come over the socket.
func LoadTrustRoot(official string, env string) (TrustRoot, error) {
	tr := TrustRoot{}
	add := func(text, origin string) error {
		pk, err := marketindex.ParsePublicKey(strings.TrimSpace(text))
		if err != nil {
			return fmt.Errorf("%s: %w", origin, err)
		}
		tr[pk.ID()] = pk
		return nil
	}
	if strings.TrimSpace(official) != "" {
		if err := add(official, "official market key"); err != nil {
			return nil, err
		}
	}
	for _, k := range strings.Split(env, ",") {
		if strings.TrimSpace(k) == "" {
			continue
		}
		if err := add(k, MarketKeysEnv); err != nil {
			return nil, err
		}
	}
	return tr, nil
}

// marketApp is one validated app version of an imported index.
type marketApp struct {
	version string
	entry   CatalogEntry
}

// imported is the verified index of one key.
type imported struct {
	serial int64
	data   []byte
	apps   map[string][]marketApp // app id -> versions, newest first
}

// MarketImport is one imported index as listed by GET /v1/market.
type MarketImport struct {
	KeyID  string `json:"key_id"`
	Serial int64  `json:"serial"`
}

// Market holds the market indexes the supervisor verified itself. Each one
// is stored as <dir>/<keyid>.json + .sig (0640) and verified again at start.
type Market struct {
	dir     string
	trust   TrustRoot
	catalog map[string]bool // embedded catalog ids

	mu  sync.RWMutex
	idx map[string]imported // key id -> index
}

// OpenMarket creates dir (0750) and loads the stored indexes of trusted
// keys. A stored index that no longer verifies is logged and skipped; the
// core pushes it again.
func OpenMarket(dir string, trust TrustRoot, catalog []CatalogEntry) (*Market, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		return nil, err
	}
	mk := &Market{dir: dir, trust: trust, catalog: map[string]bool{}, idx: map[string]imported{}}
	for _, e := range catalog {
		mk.catalog[e.ID] = true
	}
	ids := make([]string, 0, len(trust))
	for id := range trust {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		data, err := os.ReadFile(filepath.Join(dir, id+".json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			slog.Warn("stored market index unreadable", "key_id", id, "err", err)
			continue
		}
		sig, err := os.ReadFile(filepath.Join(dir, id+".sig"))
		if err != nil {
			slog.Warn("stored market index has no signature", "key_id", id, "err", err)
			continue
		}
		im, err := mk.verify(id, data, string(sig))
		if err != nil {
			slog.Warn("stored market index rejected", "key_id", id, "err", err)
			continue
		}
		mk.idx[id] = im
	}
	return mk, nil
}

// verify checks data against the trusted key and validates every app entry.
func (mk *Market) verify(keyID string, data []byte, sig string) (imported, error) {
	pk, ok := mk.trust[keyID]
	if !ok {
		return imported{}, ErrUnknownKey
	}
	if err := marketindex.Verify(pk, data, sig); err != nil {
		return imported{}, ErrBadSignature
	}
	idx, err := marketindex.ParseIndex(data)
	if err != nil {
		return imported{}, fmt.Errorf("%w: %v", ErrInvalidIndex, err)
	}
	im := imported{serial: idx.Serial, data: data, apps: map[string][]marketApp{}}
	for _, p := range idx.Packages {
		if p.Type != marketindex.TypeApp {
			continue
		}
		for _, v := range p.Versions {
			e, err := parseMarketEntry(v.App)
			if err != nil {
				return imported{}, fmt.Errorf("%w: app %s %s: %v", ErrInvalidIndex, p.ID, v.Version, err)
			}
			if e.ID != p.ID {
				return imported{}, fmt.Errorf("%w: app %s %s: entry id %q", ErrInvalidIndex, p.ID, v.Version, e.ID)
			}
			im.apps[p.ID] = append(im.apps[p.ID], marketApp{version: v.Version, entry: e})
		}
	}
	return im, nil
}

// parseMarketEntry decodes an app entry in the embedded catalog's format,
// with the same strictness, plus the digest rule.
func parseMarketEntry(raw json.RawMessage) (CatalogEntry, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var e CatalogEntry
	if err := dec.Decode(&e); err != nil {
		return CatalogEntry{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return CatalogEntry{}, errors.New("trailing data")
	}
	return e, ValidateMarketEntry(e)
}

// Import verifies the index of keyID and stores it. An index with the
// stored serial and the same bytes is accepted without change.
func (mk *Market) Import(keyID string, data []byte, sig string) error {
	im, err := mk.verify(keyID, data, sig)
	if err != nil {
		return err
	}
	mk.mu.Lock()
	defer mk.mu.Unlock()
	if old, ok := mk.idx[keyID]; ok {
		switch {
		case im.serial < old.serial:
			return fmt.Errorf("%w (serial %d, imported %d)", ErrSerialRollback, im.serial, old.serial)
		case im.serial == old.serial && !bytes.Equal(im.data, old.data):
			return fmt.Errorf("%w (serial %d with other content)", ErrSerialRollback, im.serial)
		case im.serial == old.serial:
			return nil
		}
	}
	// The signature first: a crash in between leaves an index whose
	// signature does not match, which the next start rejects.
	sigText := strings.TrimSpace(sig) + "\n"
	if err := writeFileAtomic(filepath.Join(mk.dir, keyID+".sig"), []byte(sigText)); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(mk.dir, keyID+".json"), data); err != nil {
		return err
	}
	mk.idx[keyID] = im
	return nil
}

// writeFileAtomic writes data to a temporary file (0640) in the same
// directory, syncs it and renames it over path.
func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after the rename
	if err := f.Chmod(0o640); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Imports lists the imported indexes sorted by key ID.
func (mk *Market) Imports() []MarketImport {
	mk.mu.RLock()
	defer mk.mu.RUnlock()
	out := make([]MarketImport, 0, len(mk.idx))
	for id, im := range mk.idx {
		out = append(out, MarketImport{KeyID: id, Serial: im.serial})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].KeyID < out[j].KeyID })
	return out
}

// Trusted lists the key IDs of the trust root, sorted.
func (mk *Market) Trusted() []string {
	out := make([]string, 0, len(mk.trust))
	for id := range mk.trust {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Entry returns the app entry of version ("" = the newest release, no
// pre-release) of app id in the index of keyID. IDs of the embedded catalog
// are refused.
func (mk *Market) Entry(keyID, id, version string) (CatalogEntry, string, error) {
	if mk.catalog[id] {
		return CatalogEntry{}, "", ErrIDTaken
	}
	mk.mu.RLock()
	defer mk.mu.RUnlock()
	im, ok := mk.idx[keyID]
	if !ok {
		return CatalogEntry{}, "", fmt.Errorf("%w: no market index imported for key %s", ErrUnknownCatalog, keyID)
	}
	for _, a := range im.apps[id] {
		if version == a.version || version == "" && !marketindex.IsPrerelease(a.version) {
			return a.entry, a.version, nil
		}
	}
	return CatalogEntry{}, "", fmt.Errorf("%w: market app %s %s", ErrUnknownCatalog, id, version)
}

// volumeOwners calls add with the id and volume name of every volume of
// every imported app version.
func (mk *Market) volumeOwners(add func(id, vol string)) {
	mk.mu.RLock()
	defer mk.mu.RUnlock()
	for _, im := range mk.idx {
		for id, versions := range im.apps {
			for _, a := range versions {
				for _, v := range a.entry.Volumes {
					add(id, v.Name)
				}
			}
		}
	}
}

// Has reports whether any imported index offers app id (outside the
// embedded catalog).
func (mk *Market) Has(id string) bool {
	if mk.catalog[id] {
		return false
	}
	mk.mu.RLock()
	defer mk.mu.RUnlock()
	for _, im := range mk.idx {
		if len(im.apps[id]) > 0 {
			return true
		}
	}
	return false
}
