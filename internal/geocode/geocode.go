// Package geocode looks up the coordinates of a home address at
// OpenStreetMap's Nominatim. Only what the administrator typed is sent, with
// a generic User-Agent (no personal data, no e-mail). Requests go through a
// client that never reaches private addresses; the usage policy of
// Nominatim (at most one request per second) is enforced here.
package geocode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// DefaultBaseURL is Nominatim's public instance.
	DefaultBaseURL = "https://nominatim.openstreetmap.org"
	// MinQuery and MaxQuery bound the length of a query in characters.
	MinQuery = 3
	MaxQuery = 200
	// MaxResponse is the largest answer read (bytes).
	MaxResponse = 256 << 10
	// MinInterval is the shortest time between two requests.
	MinInterval = time.Second
	// maxResults is how many places are asked for and returned.
	maxResults = 5
	timeout    = 10 * time.Second
)

var (
	// ErrQuery: the query is shorter than MinQuery or longer than MaxQuery.
	ErrQuery = fmt.Errorf("the address must have %d to %d characters", MinQuery, MaxQuery)
	// ErrRateLimited: the last request was less than MinInterval ago.
	ErrRateLimited = errors.New("too many searches, try again in a second")
	// ErrUpstream: Nominatim could not be reached or answered badly.
	ErrUpstream = errors.New("the address search is not available")
)

// Place is one hit.
type Place struct {
	DisplayName string  `json:"display_name"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
}

// Service searches addresses.
type Service struct {
	// Client returns the HTTP client (public addresses only).
	Client func() (*http.Client, error)
	// BaseURL defaults to DefaultBaseURL (tests use a fake server).
	BaseURL string
	// UserAgent is sent as is, e.g. "HomeSphere/1.0.0".
	UserAgent string
	// Now defaults to time.Now.
	Now func() time.Time

	mu   sync.Mutex
	last time.Time
}

var langRE = regexp.MustCompile(`^[A-Za-z0-9,;=.\- *]{1,64}$`)

// Search returns up to five places for query. acceptLanguage is the
// header of the user's request (anything odd is replaced by "en").
func (s *Service) Search(ctx context.Context, query, acceptLanguage string) ([]Place, error) {
	query = strings.TrimSpace(query)
	if n := utf8.RuneCountInString(query); n < MinQuery || n > MaxQuery {
		return nil, ErrQuery
	}
	if !s.take() {
		return nil, ErrRateLimited
	}
	if !langRE.MatchString(acceptLanguage) {
		acceptLanguage = "en"
	}
	client, err := s.Client()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	base := s.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	q := url.Values{"format": {"jsonv2"}, "addressdetails": {"0"}, "limit": {strconv.Itoa(maxResults)}, "q": {query}}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/search?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", s.UserAgent)
	req.Header.Set("Accept-Language", acceptLanguage)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d", ErrUpstream, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	if len(body) > MaxResponse {
		return nil, fmt.Errorf("%w: the answer is too large", ErrUpstream)
	}
	var raw []struct {
		DisplayName string `json:"display_name"`
		Lat         string `json:"lat"`
		Lon         string `json:"lon"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("%w: unreadable answer", ErrUpstream)
	}
	out := []Place{}
	for _, r := range raw {
		lat, err1 := strconv.ParseFloat(r.Lat, 64)
		lon, err2 := strconv.ParseFloat(r.Lon, 64)
		if err1 != nil || err2 != nil || !(lat >= -90 && lat <= 90) || !(lon >= -180 && lon <= 180) || r.DisplayName == "" {
			continue
		}
		out = append(out, Place{DisplayName: r.DisplayName, Lat: lat, Lon: lon})
		if len(out) == maxResults {
			break
		}
	}
	return out, nil
}

// take claims the one request per MinInterval; false if it is taken.
func (s *Service) take() bool {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := now()
	if !s.last.IsZero() && t.Sub(s.last) < MinInterval {
		return false
	}
	s.last = t
	return true
}
