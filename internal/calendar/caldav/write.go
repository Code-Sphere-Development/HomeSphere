package caldav

import (
	"context"
	"io"
	"net/http"
	"strings"
)

// Put writes a calendar object (spec §6). href is resolved against calURL
// (a bare name such as "<uid>.ics" lands inside the collection). create sends
// If-None-Match: *, otherwise ifMatch (when set) goes into If-Match. It
// returns the new ETag, which may be empty when the server sends none.
// calURL and the resolved href must be on allowed hosts (ErrUntrustedHost).
// 412 yields ErrPreconditionFailed; 403 maps to class auth.
func (c *Client) Put(ctx context.Context, calURL, href, ics, ifMatch string, create bool) (string, error) {
	const op = "PUT"
	if strings.TrimSpace(href) == "" {
		return "", &Error{Class: ClassBadResponse, Op: op}
	}
	cu, err := c.trustedURL(op, calURL)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(cu.Path, "/") {
		cu.Path += "/"
		cu.RawPath = ""
	}
	ref, err := cu.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", &Error{Class: ClassBadResponse, Op: op}
	}
	u, err := c.trustedURL(op, ref.String())
	if err != nil {
		return "", err
	}
	h := http.Header{}
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	if create {
		h.Set("If-None-Match", "*")
	} else if ifMatch != "" {
		h.Set("If-Match", ifMatch)
	}
	resp, _, err := c.doer.do(ctx, op, http.MethodPut, u, []byte(ics), h, c.creds)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxBody))
	if resp.StatusCode == http.StatusPreconditionFailed {
		return "", ErrPreconditionFailed
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", statusError(op, resp.StatusCode)
	}
	return resp.Header.Get("ETag"), nil
}

// Delete removes a calendar object by its absolute href (from FetchEvents),
// with If-Match when ifMatch is set; its host must be allowed. 412 yields ErrPreconditionFailed.
func (c *Client) Delete(ctx context.Context, href, ifMatch string) error {
	const op = "DELETE"
	u, err := c.trustedURL(op, href)
	if err != nil {
		return err
	}
	h := http.Header{}
	if ifMatch != "" {
		h.Set("If-Match", ifMatch)
	}
	resp, _, err := c.doer.do(ctx, op, http.MethodDelete, u, nil, h, c.creds)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxBody))
	if resp.StatusCode == http.StatusPreconditionFailed {
		return ErrPreconditionFailed
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return statusError(op, resp.StatusCode)
	}
	return nil
}
