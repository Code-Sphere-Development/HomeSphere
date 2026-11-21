package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Reconnect backoff and the silence after which a stream counts as dead
// (the bridge sends keep-alive comments; TCP keep-alive covers the rest).
const (
	backoffMin        = time.Second
	backoffMax        = 60 * time.Second
	streamIdleTimeout = 3 * time.Minute
	maxEventLine      = 8 << 20
)

// loadAll reads every resource type the plugin uses.
func (c *hueClient) loadAll(ctx context.Context) (resources, error) {
	res := resources{}
	for _, typ := range resourceTypes {
		list, err := c.getResource(ctx, "/resource/"+typ)
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", typ, err)
		}
		m := make(map[string]map[string]any, len(list))
		for _, obj := range list {
			if id, _ := obj["id"].(string); id != "" {
				m[id] = obj
			}
		}
		res[typ] = m
	}
	return res, nil
}

// openStream opens GET /eventstream/clip/v2 (server-sent events).
func (c *hueClient) openStream(ctx context.Context) (*http.Response, error) {
	resp, err := c.do(ctx, http.MethodGet, "/eventstream/clip/v2", nil, true)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("eventstream: HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// errTooLarge ends a stream whose message exceeds the limit.
var errTooLarge = errors.New("eventstream message too large")

// readLine reads one line without ever holding more than max bytes: it
// gives up as soon as the limit is passed, not after the line was buffered.
func readLine(br *bufio.Reader, max int) (string, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(buf)+len(chunk) > max {
			return "", errTooLarge
		}
		buf = append(buf, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return string(buf), err
	}
}

// readEvents parses a server-sent event stream: "data:" lines make up a
// message, a blank line ends it, comments and other fields are ignored. Each
// message is a JSON list of events and at most limit bytes long. It returns
// when the stream ends (io.EOF is reported as nil), fails or exceeds the
// limit.
func readEvents(r io.Reader, limit int, handle func([]hueEvent)) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var data []string
	flush := func() {
		if len(data) == 0 {
			return
		}
		var evs []hueEvent
		if err := json.Unmarshal([]byte(strings.Join(data, "\n")), &evs); err == nil {
			handle(evs)
		}
		data = data[:0]
	}
	size := 0
	for {
		line, err := readLine(br, limit-size)
		if errors.Is(err, errTooLarge) {
			return err
		}
		size += len(line)
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			flush()
			size = 0
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// idleReader resets a timer with every read: the stream is cut when the
// bridge stays silent for too long.
type idleReader struct {
	r io.Reader
	t *time.Timer
	d time.Duration
}

func (i *idleReader) Read(p []byte) (int, error) {
	n, err := i.r.Read(p)
	i.t.Reset(i.d)
	return n, err
}

// runner keeps the bridge connected: it opens the eventstream, loads all
// resources, applies events, and reconnects with backoff when the stream
// ends. Until then the devices are unavailable (bridge_offline).
type runner struct {
	b *bridge
	// dial returns the client for the next attempt (the host may change).
	dial func() (*hueClient, error)
	// failed is told why an attempt failed (to look for a moved bridge).
	failed         func(error)
	min, max, idle time.Duration
}

func (r *runner) durations() (lo, hi, idle time.Duration) {
	lo, hi, idle = r.min, r.max, r.idle
	if lo <= 0 {
		lo = backoffMin
	}
	if hi <= 0 {
		hi = backoffMax
	}
	if idle <= 0 {
		idle = streamIdleTimeout
	}
	return
}

func (r *runner) run(ctx context.Context) {
	lo, hi, _ := r.durations()
	wait := lo
	for ctx.Err() == nil {
		up, err := r.session(ctx)
		r.b.setConnected(false)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			r.b.logf("error", "Hue bridge connection: %v", err)
			if r.failed != nil {
				r.failed(err)
			}
		} else {
			r.b.logf("warn", "Hue eventstream ended; reconnecting")
		}
		if up {
			wait = lo // it worked for a while: start over with the short wait
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, hi)
	}
}

// session runs one connection. up says whether it got as far as being
// connected.
func (r *runner) session(ctx context.Context) (up bool, err error) {
	cl, err := r.dial()
	if err != nil {
		return false, err
	}
	_, _, idle := r.durations()
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Open the stream first, then load: nothing that happens in between is lost.
	resp, err := cl.openStream(sctx)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	res, err := cl.loadAll(sctx)
	if err != nil {
		return false, err
	}
	r.b.sync(res)
	timer := time.AfterFunc(idle, cancel)
	defer timer.Stop()
	err = readEvents(&idleReader{r: resp.Body, t: timer, d: idle}, maxEventLine, func(evs []hueEvent) {
		r.b.applyEvents(evs)
	})
	if ctx.Err() != nil {
		return true, nil
	}
	if err != nil && errors.Is(sctx.Err(), context.Canceled) {
		err = errors.New("eventstream silent for too long")
	}
	return true, err
}
