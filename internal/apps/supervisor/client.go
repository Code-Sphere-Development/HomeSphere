// Package supervisor is the core's client of the app supervisor's API on
// its Unix socket (internal/supervisor, cmd/smarthome-supervisor). It only
// shares the supervisor's JSON types, never its logic.
package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	sv "smarthome/internal/supervisor"
)

// Errors of the client; Error carries everything else the supervisor
// answers with an error status.
var (
	// ErrUnavailable: the socket is missing or does not accept connections.
	ErrUnavailable = errors.New("supervisor: unavailable")
	// ErrNotFound: the supervisor knows no such catalog entry, app or job.
	ErrNotFound = errors.New("supervisor: not found")
	// ErrBusy: another job of the app is running.
	ErrBusy = errors.New("supervisor: busy")
	// ErrAlreadyInstalled and ErrNotInstalled: the app is in the wrong state.
	ErrAlreadyInstalled = errors.New("supervisor: already installed")
	ErrNotInstalled     = errors.New("supervisor: not installed")
)

// Error is an error answer the client has no typed error for.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("supervisor: %d %s: %s", e.Status, e.Code, e.Message)
}

const (
	callTimeout = 10 * time.Second
	// importTimeout: PUT /v1/market carries an index of up to 8 MiB.
	importTimeout = 60 * time.Second
	maxBody       = 1 << 20
	maxLogsBody   = 5 << 20
	maxErrorBody  = 64 << 10
)

// Client talks to the supervisor.
type Client struct {
	socket string
	http   *http.Client
	slow   *http.Client // like http, with importTimeout
}

// NewClient returns a client for the supervisor socket at socketPath.
func NewClient(socketPath string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:    2,
		IdleConnTimeout: 30 * time.Second,
	}
	newHTTP := func(timeout time.Duration) *http.Client {
		return &http.Client{
			Transport: tr,
			Timeout:   timeout,
			// A redirect could turn one API route into another.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &Client{socket: socketPath, http: newHTTP(callTimeout), slow: newHTTP(importTimeout)}
}

// Available reports whether the socket exists and /v1/status answers.
func (c *Client) Available(ctx context.Context) bool {
	if _, err := os.Stat(c.socket); err != nil {
		return false
	}
	_, err := c.Status(ctx)
	return err == nil
}

// do sends one request and decodes a 2xx answer into out (if not nil).
func (c *Client) do(ctx context.Context, method, path string, body any, out any, limit int64) error {
	return c.doWith(ctx, c.http, method, path, body, out, limit)
}

func (c *Client) doWith(ctx context.Context, hc *http.Client, method, path string, body any, out any, limit int64) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://supervisor"+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" || errors.Is(err, os.ErrNotExist) {
			return ErrUnavailable
		}
		return fmt.Errorf("supervisor: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeError(resp)
	}
	if out == nil {
		return nil
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, limit))
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("supervisor: bad answer: %w", err)
	}
	return nil
}

func decodeError(resp *http.Response) error {
	var e sv.ErrorResponse
	_ = json.NewDecoder(io.LimitReader(resp.Body, maxErrorBody)).Decode(&e)
	switch {
	case resp.StatusCode == http.StatusNotFound && (e.Error == "not_found" || e.Error == ""):
		return ErrNotFound
	case e.Error == "busy":
		return ErrBusy
	case e.Error == "already_installed":
		return ErrAlreadyInstalled
	case e.Error == "not_installed":
		return ErrNotInstalled
	}
	return &Error{Status: resp.StatusCode, Code: e.Error, Message: e.Message}
}

// Status returns the Docker state the supervisor sees.
func (c *Client) Status(ctx context.Context) (sv.StatusResponse, error) {
	var out sv.StatusResponse
	err := c.do(ctx, http.MethodGet, "/v1/status", nil, &out, maxBody)
	return out, err
}

// Catalog returns the catalog entries.
func (c *Client) Catalog(ctx context.Context) ([]sv.CatalogEntry, error) {
	var out sv.CatalogResponse
	err := c.do(ctx, http.MethodGet, "/v1/catalog", nil, &out, maxBody)
	return out.Entries, err
}

// Installed returns the installed apps.
func (c *Client) Installed(ctx context.Context) ([]sv.Installed, error) {
	var out sv.AppsResponse
	err := c.do(ctx, http.MethodGet, "/v1/apps", nil, &out, maxBody)
	return out.Apps, err
}

// Install starts the install job of a catalog entry and returns its ID.
func (c *Client) Install(ctx context.Context, catalogID string) (string, error) {
	return c.job(ctx, http.MethodPost, "/v1/apps", sv.InstallRequest{CatalogID: catalogID})
}

// InstallMarket starts the install job of version ("" = newest release) of
// market app id from the index the supervisor imported for key source.
func (c *Client) InstallMarket(ctx context.Context, id, source, version string) (string, error) {
	return c.job(ctx, http.MethodPost, "/v1/apps", sv.InstallRequest{CatalogID: id, Source: source, Version: version})
}

// UpdateTo starts the update job of an installed app to version (market
// apps only; "" = the newest release of the app's source).
func (c *Client) UpdateTo(ctx context.Context, id, version string) (string, error) {
	return c.job(ctx, http.MethodPost, "/v1/apps/"+url.PathEscape(id)+"/update", sv.UpdateRequest{Version: version})
}

// Market returns the supervisor's trusted key IDs and imported indexes.
func (c *Client) Market(ctx context.Context) (sv.MarketResponse, error) {
	var out sv.MarketResponse
	err := c.do(ctx, http.MethodGet, "/v1/market", nil, &out, maxBody)
	return out, err
}

// ImportMarket hands the signed index of the source with key keyID to the
// supervisor, which verifies it against its own trust root.
func (c *Client) ImportMarket(ctx context.Context, keyID string, index []byte, sig string) error {
	return c.doWith(ctx, c.slow, http.MethodPut, "/v1/market/"+url.PathEscape(keyID), sv.MarketImportRequest{Index: index, Sig: sig}, nil, maxBody)
}

// Start, Stop, Restart and Update start the job of that name.
func (c *Client) Start(ctx context.Context, id string) (string, error) { return c.op(ctx, id, "start") }
func (c *Client) Stop(ctx context.Context, id string) (string, error)  { return c.op(ctx, id, "stop") }
func (c *Client) Restart(ctx context.Context, id string) (string, error) {
	return c.op(ctx, id, "restart")
}
func (c *Client) Update(ctx context.Context, id string) (string, error) {
	return c.op(ctx, id, "update")
}

func (c *Client) op(ctx context.Context, id, name string) (string, error) {
	return c.job(ctx, http.MethodPost, "/v1/apps/"+url.PathEscape(id)+"/"+name, nil)
}

// Remove starts the remove job; deleteData also deletes the app's volumes.
func (c *Client) Remove(ctx context.Context, id string, deleteData bool) (string, error) {
	return c.job(ctx, http.MethodDelete, "/v1/apps/"+url.PathEscape(id)+"?delete_data="+strconv.FormatBool(deleteData), nil)
}

func (c *Client) job(ctx context.Context, method, path string, body any) (string, error) {
	var ref sv.JobRef
	if err := c.do(ctx, method, path, body, &ref, maxBody); err != nil {
		return "", err
	}
	if ref.JobID == "" {
		return "", errors.New("supervisor: answer without job id")
	}
	return ref.JobID, nil
}

// Logs returns the last tail log lines of an app.
func (c *Client) Logs(ctx context.Context, id string, tail int) ([]string, error) {
	var out sv.LogsResponse
	err := c.do(ctx, http.MethodGet, "/v1/apps/"+url.PathEscape(id)+"/logs?tail="+strconv.Itoa(tail), nil, &out, maxLogsBody)
	return out.Lines, err
}

// Job returns the state of a job.
func (c *Client) Job(ctx context.Context, id string) (sv.JobResponse, error) {
	var out sv.JobResponse
	err := c.do(ctx, http.MethodGet, "/v1/jobs/"+url.PathEscape(id), nil, &out, maxBody)
	return out, err
}
