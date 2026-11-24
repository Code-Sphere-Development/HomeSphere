package caldav

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"time"
)

const propfindCTag = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:" xmlns:cs="http://calendarserver.org/ns/">
  <d:prop><cs:getctag/><d:sync-token/></d:prop>
</d:propfind>`

const reportQuery = `<?xml version="1.0" encoding="utf-8"?>
<c:calendar-query xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:prop><d:getetag/><c:calendar-data/></d:prop>
  <c:filter>
    <c:comp-filter name="VCALENDAR">
      <c:comp-filter name="VEVENT">
        <c:time-range start="%START%" end="%END%"/>
      </c:comp-filter>
    </c:comp-filter>
  </c:filter>
</c:calendar-query>`

// CTag returns the change tag of a calendar: getctag, else sync-token, else
// "" (the caller then always fetches).
func (c *Client) CTag(ctx context.Context, calURL string) (string, error) {
	u, err := c.trustedURL("PROPFIND", calURL)
	if err != nil {
		return "", err
	}
	ms, final, err := c.davRequest(ctx, "PROPFIND", u, "0", propfindCTag)
	if err != nil {
		return "", err
	}
	r, ok := ms.find(final, final)
	if !ok {
		return "", &Error{Class: ClassBadResponse, Op: "PROPFIND"}
	}
	p, _ := r.okProp()
	if p.CTag != "" {
		return strings.TrimSpace(p.CTag), nil
	}
	return strings.TrimSpace(p.SyncToken), nil
}

// FetchEvents runs a calendar-query REPORT for VEVENTs overlapping
// [from, to) and returns the objects with absolute hrefs. Responses without
// calendar data, with a non-2xx status or with an href on a host outside the
// allow-list (never trusted from a response) are skipped.
func (c *Client) FetchEvents(ctx context.Context, calURL string, from, to time.Time) ([]Object, error) {
	u, err := c.trustedURL("REPORT", calURL)
	if err != nil {
		return nil, err
	}
	const f = "20060102T150405Z"
	body := strings.NewReplacer("%START%", from.UTC().Format(f), "%END%", to.UTC().Format(f)).Replace(reportQuery)
	ms, final, err := c.davRequest(ctx, "REPORT", u, "1", body)
	if err != nil {
		return nil, err
	}
	out := []Object{}
	for _, r := range ms.Responses {
		if r.Status != "" && !statusOK(r.Status) {
			continue
		}
		p, ok := r.okProp()
		if !ok || strings.TrimSpace(p.CalendarData) == "" {
			continue
		}
		href, err := final.Parse(strings.TrimSpace(r.Href))
		if err != nil || r.Href == "" {
			return nil, &Error{Class: ClassBadResponse, Op: "REPORT"}
		}
		if href.User != nil || !c.creds.isAllowed(href) {
			continue
		}
		href.Fragment = ""
		out = append(out, Object{Href: href.String(), ETag: strings.TrimSpace(p.ETag), ICS: p.CalendarData})
	}
	return out, nil
}

// FetchICS fetches an ICS subscription (webcal:// is read as https://) with
// If-None-Match/If-Modified-Since. On 304 it returns changed=false and the
// given etag/lastModified. The credentials go only to the URL's host. Only
// the HTTP settings of the client are used, not its base URL or credentials.
func (c *Client) FetchICS(ctx context.Context, rawURL, username, password, etag, lastModified string) (body string, newETag, newLM string, changed bool, err error) {
	const op = "GET"
	u, err := normalizeURL(rawURL)
	if err != nil {
		return "", "", "", false, &Error{Class: ClassBadResponse, Op: op, Err: err}
	}
	cr := newCreds(username, password, u)
	h := http.Header{}
	h.Set("Accept", "text/calendar, */*;q=0.5")
	if etag != "" {
		h.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		h.Set("If-Modified-Since", lastModified)
	}
	resp, _, err := c.doer.do(ctx, op, http.MethodGet, u, nil, h, cr)
	if err != nil {
		return "", "", "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return "", etag, lastModified, false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", "", "", false, statusError(op, resp.StatusCode)
	}
	b, err := readBody(op, resp.Body)
	if err != nil {
		return "", "", "", false, err
	}
	if !looksLikeICS(b) {
		return "", "", "", false, &Error{Class: ClassBadResponse, Op: op}
	}
	return string(b), resp.Header.Get("ETag"), resp.Header.Get("Last-Modified"), true, nil
}

// looksLikeICS is a cheap check that catches HTML error pages and the like;
// the real parse happens in the store.
func looksLikeICS(b []byte) bool {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	b = bytes.TrimLeft(b, " \t\r\n")
	return len(b) >= 15 && strings.EqualFold(string(b[:15]), "BEGIN:VCALENDAR")
}
