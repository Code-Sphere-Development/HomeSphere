package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// streamLifetime is how long the bridge reports an HA stream address as
// valid: HA's HLS tokens are short-lived (they last a few minutes and are
// extended only while the playlist is fetched), so the core asks again.
const streamLifetime = 5 * time.Minute

// stream asks HA for the HLS address of a camera (WebSocket command
// camera/stream) and returns it as an absolute URL below the configured HA
// address. The URL carries HA's stream token and stays inside the core.
func (b *bridge) stream(ctx context.Context, extCapID string) (pluginsdk.StreamSource, error) {
	b.mu.Lock()
	cfg, conn := b.cfg, b.conn
	cp, known := b.caps[extCapID]
	b.mu.Unlock()
	if !known {
		return pluginsdk.StreamSource{}, pluginsdk.Errorf("unknown_capability", "unknown entity %s", extCapID)
	}
	if cp.Type != pluginsdk.TypeCamera {
		return pluginsdk.StreamSource{}, pluginsdk.Errorf("unsupported", "%s is not a camera", extCapID)
	}
	if conn == nil {
		return pluginsdk.StreamSource{}, pluginsdk.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	res, err := conn.call(ctx, map[string]any{"type": "camera/stream", "entity_id": extCapID, "format": "hls"})
	var he *haError
	switch {
	case errors.As(err, &he):
		return pluginsdk.StreamSource{}, pluginsdk.Errorf("stream_failed", "%s: %s", extCapID, he.Message)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return pluginsdk.StreamSource{}, err
	case err != nil:
		return pluginsdk.StreamSource{}, pluginsdk.ErrUnavailable
	}
	abs, err := hlsURL(cfg.URL, res)
	if err != nil {
		return pluginsdk.StreamSource{}, pluginsdk.Errorf("stream_failed", "%s: %v", extCapID, err)
	}
	return pluginsdk.StreamSource{URL: abs, Kind: pluginsdk.StreamHLS, ExpiresAt: b.now().Add(streamLifetime)}, nil
}

// hlsURL turns the result of camera/stream ({"url": "/api/hls/<token>/
// master_playlist.m3u8"}) into an absolute URL: a path is appended to base
// (which may have a path prefix of its own); an absolute http(s) address is
// kept.
func hlsURL(base string, result json.RawMessage) (string, error) {
	var r struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(result, &r); err != nil || r.URL == "" {
		return "", errors.New("Home Assistant returned no stream address")
	}
	ref, err := url.Parse(r.URL)
	if err != nil {
		return "", errors.New("Home Assistant returned an invalid stream address")
	}
	if ref.IsAbs() {
		return ref.String(), nil
	}
	u, err := url.Parse(base)
	if err != nil || !strings.HasPrefix(ref.Path, "/") {
		return "", errors.New("Home Assistant returned an invalid stream address")
	}
	u.Path = strings.TrimRight(u.Path, "/") + ref.Path
	u.RawPath = ""
	u.RawQuery = ref.RawQuery
	return u.String(), nil
}
