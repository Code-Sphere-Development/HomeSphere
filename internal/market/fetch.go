package market

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	neturl "net/url"
	"time"

	"smarthome/internal/store"
)

const (
	maxRedirects    = 5
	prefetchTimeout = 2 * time.Minute
	maxSigSize      = 4 << 10
)

// getWith downloads rawURL with a 30 s limit and at most limit bytes. Errors
// name the redacted URL.
func (s *Sources) getWith(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *neturl.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s: %w", redactURL(rawURL), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", redactURL(rawURL), resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: Antwort größer als %d Byte", redactURL(rawURL), limit)
	}
	return data, nil
}

// fetchIndex loads signature and index of a source and verifies them.
func (s *Sources) fetchIndex(ctx context.Context, baseURL string, pk PublicKey) (Index, []byte, string, error) {
	// The same address-checked client as for content: a public source cannot
	// redirect its index fetch into the LAN, a LAN source is unaffected.
	client, err := s.ContentClient(Source{URL: baseURL})
	if err != nil {
		return Index{}, nil, "", err
	}
	defer client.CloseIdleConnections()
	sigBytes, err := s.getWith(ctx, client, baseURL+"/"+sigFile, maxSigSize)
	if err != nil {
		return Index{}, nil, "", err
	}
	data, err := s.getWith(ctx, client, baseURL+"/"+indexFile, MaxIndexSize)
	if err != nil {
		return Index{}, nil, "", err
	}
	sig := string(bytes.TrimSpace(sigBytes))
	idx, err := VerifyIndex(pk, data, sig)
	if err != nil {
		return Index{}, nil, "", err
	}
	return idx, data, sig, nil
}

// Refresh fetches one source. On failure the attempt and the reason are
// stored with the source and the old index stays; the error is returned too.
func (s *Sources) Refresh(ctx context.Context, id string) error {
	src, idx, data, sig, err := s.refreshLocked(ctx, id)
	if err != nil {
		return err
	}
	s.afterIndex(src, idx, data, sig)
	return nil
}

// refreshLocked fetches and stores under the refresh lock; media and hooks
// run after the caller released it.
func (s *Sources) refreshLocked(ctx context.Context, id string) (Source, Index, []byte, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src, err := s.Get(ctx, id)
	if err != nil {
		return Source{}, Index{}, nil, "", err
	}
	idx, data, sig, err := s.refresh(ctx, src)
	if err != nil {
		_, uerr := s.db.ExecContext(ctx, `UPDATE market_sources SET checked_at = ?, last_error = ? WHERE id = ?`,
			store.FormatTime(s.now()), truncateUTF8(err.Error(), maxStoredError), id)
		return Source{}, Index{}, nil, "", errors.Join(err, uerr)
	}
	now := store.FormatTime(s.now())
	if _, err := s.db.ExecContext(ctx, `UPDATE market_sources SET serial = ?, index_json = ?, index_sig = ?,
		fetched_at = ?, checked_at = ?, last_error = '' WHERE id = ?`, idx.Serial, data, sig, now, now, id); err != nil {
		return Source{}, Index{}, nil, "", err
	}
	if src, err = s.Get(ctx, id); err != nil {
		return Source{}, Index{}, nil, "", err
	}
	return src, idx, data, sig, nil
}

// refresh fetches, verifies and applies the serial rule (spec §4.3).
func (s *Sources) refresh(ctx context.Context, src Source) (Index, []byte, string, error) {
	pk, err := ParsePublicKey(src.PublicKey)
	if err != nil {
		return Index{}, nil, "", err
	}
	idx, data, sig, err := s.fetchIndex(ctx, src.URL, pk)
	if err != nil {
		return Index{}, nil, "", err
	}
	if idx.Serial < src.Serial {
		return Index{}, nil, "", fmt.Errorf("Quelle liefert einen älteren Stand (serial %d, bekannt %d)", idx.Serial, src.Serial)
	}
	if idx.Serial == src.Serial {
		var old []byte
		if err := s.db.QueryRowContext(ctx, `SELECT index_json FROM market_sources WHERE id = ?`, src.ID).Scan(&old); err != nil {
			return Index{}, nil, "", err
		}
		if len(old) > 0 && !bytes.Equal(old, data) {
			return Index{}, nil, "", fmt.Errorf("Quelle liefert für serial %d einen anderen Inhalt", idx.Serial)
		}
	}
	return idx, data, sig, nil
}

// afterIndex runs the hook and starts the media prefetch in the background:
// a slow image host or a hung supervisor must not block Add, refreshes,
// the Run loop or shutdown. The hook gets the store's lifetime context
// (Close cancels it and waits for the hook).
func (s *Sources) afterIndex(src Source, idx Index, data []byte, sig string) {
	if hook := s.OnIndex; hook != nil && s.root.Err() == nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			hook(s.root, src, data, sig)
		}()
	}
	s.startPrefetch(src, idx)
}

// startPrefetch downloads the images of idx in the background, within
// prefetchTimeout. A prefetch already running for the source is not doubled.
func (s *Sources) startPrefetch(src Source, idx Index) {
	sourceID := src.ID
	if s.mediaDir == "" || s.root.Err() != nil {
		return
	}
	s.pmu.Lock()
	if s.prefetching[sourceID] {
		s.pmu.Unlock()
		return
	}
	s.prefetching[sourceID] = true
	s.wg.Add(1)
	s.pmu.Unlock()
	go func() {
		defer s.wg.Done()
		defer func() {
			s.pmu.Lock()
			delete(s.prefetching, sourceID)
			s.pmu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(s.root, prefetchTimeout)
		defer cancel()
		s.mediaMu.RLock()
		s.prefetchMedia(ctx, src, idx)
		s.mediaMu.RUnlock()
		if s.root.Err() == nil {
			s.cleanupMedia(s.root)
		}
	}()
}

// RefreshAll fetches every enabled source; errors are kept with the sources.
func (s *Sources) RefreshAll(ctx context.Context) {
	list, err := s.List(ctx)
	if err != nil {
		slog.Warn("market: sources not listable", "err", err)
		return
	}
	for _, src := range list {
		if !src.Enabled {
			continue
		}
		if err := s.Refresh(ctx, src.ID); err != nil {
			slog.Warn("market: refresh failed", "source", src.ID, "err", err)
		}
	}
}

// Run fetches all sources FirstDelay after the start and then every
// Interval until ctx ends.
func (s *Sources) Run(ctx context.Context) {
	timer := time.NewTimer(s.FirstDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.RefreshAll(ctx)
		timer.Reset(s.Interval)
	}
}

// Index returns the stored verified index of a source with its exact bytes
// and signature. ErrNotFound if the source has none yet.
func (s *Sources) Index(ctx context.Context, sourceID string) (Index, []byte, string, error) {
	var data []byte
	var sig *string
	err := s.db.QueryRowContext(ctx, `SELECT index_json, index_sig FROM market_sources WHERE id = ?`, sourceID).Scan(&data, &sig)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && len(data) == 0) {
		return Index{}, nil, "", ErrNotFound
	}
	if err != nil {
		return Index{}, nil, "", err
	}
	idx, err := ParseIndex(data)
	if err != nil {
		return Index{}, nil, "", fmt.Errorf("%w: %w", ErrStoredIndex, err)
	}
	if sig == nil {
		return Index{}, nil, "", ErrNotFound
	}
	return idx, data, *sig, nil
}
