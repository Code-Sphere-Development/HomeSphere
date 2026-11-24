package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net"
	"net/http"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const (
	mjpegPath     = "/camera.mjpeg"
	mjpegBoundary = "simframe"
	mjpegFPS      = 5
	// streamLifetime is the expires_at the simulator reports: the local
	// server does not expire, but real sources do, so the core must cope.
	streamLifetime = time.Hour
)

// stream returns the live video source of a camera: an MJPEG stream served
// on 127.0.0.1 (random port), started with the first request.
func (s *simulator) stream(_ context.Context, extCapID string) (pluginsdk.StreamSource, error) {
	s.mu.Lock()
	c := s.caps[extCapID]
	switch {
	case c == nil || c.def.Type != pluginsdk.TypeCamera:
		s.mu.Unlock()
		return pluginsdk.StreamSource{}, pluginsdk.Errorf("unknown_capability", "no camera %q", extCapID)
	case s.effectiveLocked(c) == pluginsdk.Unavailable:
		s.mu.Unlock()
		return pluginsdk.StreamSource{}, pluginsdk.ErrUnavailable
	}
	defer s.mu.Unlock()
	if s.streamSrv == nil {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return pluginsdk.StreamSource{}, fmt.Errorf("listen for the stream: %w", err)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("GET "+mjpegPath, serveMJPEG)
		s.streamSrv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		s.streamURL = "http://" + ln.Addr().String() + mjpegPath
		go func() { _ = s.streamSrv.Serve(ln) }()
	}
	return pluginsdk.StreamSource{URL: s.streamURL, Kind: pluginsdk.StreamMJPEG, ExpiresAt: time.Now().Add(streamLifetime)}, nil
}

// closeStream stops the stream server, if it was started.
func (s *simulator) closeStream() {
	s.mu.Lock()
	srv := s.streamSrv
	s.streamSrv = nil
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// serveMJPEG writes a multipart/x-mixed-replace stream of test frames until
// the client goes away.
func serveMJPEG(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+mjpegBoundary)
	w.Header().Set("Cache-Control", "no-store")
	flusher, _ := w.(http.Flusher)
	tick := time.NewTicker(time.Second / mjpegFPS)
	defer tick.Stop()
	for n := 0; ; n++ {
		frame, err := mjpegFrame(n)
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n%s\r\n", mjpegBoundary, len(frame), frame); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

// mjpegFrame renders frame n: the test picture's gradient with a white
// square that moves from frame to frame, so the live image visibly changes.
func mjpegFrame(n int) ([]byte, error) {
	const w, h, box = 320, 180, 24
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 160, A: 255})
		}
	}
	x0 := (n * 12) % (w - box)
	y0 := (n * 7) % (h - box)
	for y := y0; y < y0+box; y++ {
		for x := x0; x < x0+box; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
