// Package ghrelease is the part of installing packages from GitHub that
// widget and plugin packages share: parsing a repository, fetching the
// latest release, downloading its assets over https only with a size limit,
// and comparing release tags with the installed version.
//
// Requests carry no token (public repositories only) and go through an
// HTTP client the caller supplies (the marketplace's content client, which
// refuses private addresses).
package ghrelease

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"smarthome/internal/version"
)

// APIBase is GitHub's REST API.
const APIBase = "https://api.github.com"

const (
	maxReleaseJSON = 1 << 20
	fetchTimeout   = 30 * time.Second
	// DefaultDownloadTimeout bounds one asset download (plugins may be large).
	DefaultDownloadTimeout = 10 * time.Minute
)

var (
	// ErrInvalidRepo: the input is no GitHub repository.
	ErrInvalidRepo = errors.New("invalid repository")
	// ErrNoRelease: no usable release (none, or no fitting asset).
	ErrNoRelease = errors.New("no usable release")
	// ErrTooLarge: an answer or asset is larger than its limit.
	ErrTooLarge = errors.New("too large")
)

// MaxStoredError caps a last_error column (GitHub's answers are not ours to
// store whole).
const MaxStoredError = 500

var repoPart = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]{0,99})$`)

// ParseRepo accepts "owner/name" or a github.com URL of the repository
// (with or without .git, trailing path or slash) and returns "owner/name".
func ParseRepo(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
			(strings.ToLower(u.Hostname()) != "github.com" && strings.ToLower(u.Hostname()) != "www.github.com") {
			return "", fmt.Errorf("%w: only github.com repositories", ErrInvalidRepo)
		}
		s = u.Path
	} else if strings.HasPrefix(strings.ToLower(s), "github.com/") {
		s = s[len("github.com/"):]
	}
	parts := strings.Split(strings.Trim(s, "/"), "/")
	if len(parts) < 2 {
		return "", fmt.Errorf("%w: expected owner/name", ErrInvalidRepo)
	}
	owner, name := parts[0], strings.TrimSuffix(parts[1], ".git")
	if !repoPart.MatchString(owner) || !repoPart.MatchString(name) || name == "." || name == ".." {
		return "", fmt.Errorf("%w: expected owner/name", ErrInvalidRepo)
	}
	return owner + "/" + name, nil
}

// Asset is a file attached to a release.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Release is the part of GitHub's release object used here.
type Release struct {
	Tag    string  `json:"tag_name"`
	Assets []Asset `json:"assets"`
}

// TagVersion is the semantic version of a tag ("v1.2.0" -> "1.2.0"), or "".
func TagVersion(tag string) string {
	v := strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V")
	if _, err := version.Compare(v, v); err != nil {
		return ""
	}
	return v
}

// UpdateAvailable says whether the latest release (tag, version) is newer
// than the installed one.
func UpdateAvailable(tag, installedVersion, latestTag, latestVersion string) bool {
	if latestTag == "" || latestTag == tag {
		return false
	}
	if latestVersion != "" {
		if c, err := version.Compare(latestVersion, installedVersion); err == nil {
			return c > 0
		}
	}
	return true // a new tag without a comparable version
}

// Client talks to GitHub through the caller's HTTP client.
type Client struct {
	// HTTP yields the client for API and downloads.
	HTTP func() (*http.Client, error)
	// APIBase is the API root; "" means APIBase.
	APIBase string
	// AllowHTTP lets tests serve API and assets over plain http.
	AllowHTTP bool
	// DownloadTimeout bounds one asset download; 0 means DefaultDownloadTimeout.
	DownloadTimeout time.Duration
	// TooLarge is the error wrapped when a limit is exceeded; nil means ErrTooLarge.
	TooLarge error
}

func (c *Client) tooLarge() error {
	if c.TooLarge != nil {
		return c.TooLarge
	}
	return ErrTooLarge
}

func (c *Client) base() string {
	if c.APIBase != "" {
		return c.APIBase
	}
	return APIBase
}

// SchemeOK allows https only (plain http in tests).
func (c *Client) SchemeOK(scheme string) bool {
	return scheme == "https" || (c.AllowHTTP && scheme == "http")
}

// HostOK says whether a host belongs to GitHub: the API, github.com and
// githubusercontent.com with its subdomains (release assets are served from
// objects.githubusercontent.com and similar).
func HostOK(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "github.com" || host == "api.github.com" || host == "githubusercontent.com" ||
		strings.HasSuffix(host, ".githubusercontent.com")
}

// allowedURL: https only and, unless AllowHTTP (tests serve from httptest),
// only GitHub's hosts.
func (c *Client) allowedURL(u *url.URL) error {
	if !c.SchemeOK(u.Scheme) {
		return errors.New("not an https address")
	}
	if !c.AllowHTTP && !HostOK(u.Hostname()) {
		return fmt.Errorf("host %q does not belong to GitHub", u.Hostname())
	}
	return nil
}

// HTTPSOnly makes the client refuse redirects to anything but https and
// GitHub's hosts, so a redirect cannot downgrade the download of code or
// lead it elsewhere.
func (c *Client) HTTPSOnly(h *http.Client) {
	next := h.CheckRedirect
	h.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := c.allowedURL(req.URL); err != nil {
			return fmt.Errorf("redirect refused: %w", err)
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
}

// get streams the answer of rawURL (at most limit bytes) to w and returns
// the byte count and the hex SHA-256.
func (c *Client) get(ctx context.Context, rawURL string, limit int64, accept string, timeout time.Duration, w io.Writer) (int64, string, error) {
	h, err := c.HTTP()
	if err != nil {
		return 0, "", err
	}
	defer h.CloseIdleConnections()
	c.HTTPSOnly(h)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "HomeSphere")
	resp, err := h.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return 0, "", fmt.Errorf("%w: no release found", ErrNoRelease)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return 0, "", fmt.Errorf("%w: larger than %d bytes", c.tooLarge(), limit)
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, sum), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return 0, "", err
	}
	if n > limit {
		return 0, "", fmt.Errorf("%w: larger than %d bytes", c.tooLarge(), limit)
	}
	return n, hex.EncodeToString(sum.Sum(nil)), nil
}

// Latest fetches the latest (non-prerelease, non-draft) release of repo.
func (c *Client) Latest(ctx context.Context, repo string) (Release, error) {
	var buf bytes.Buffer
	if _, _, err := c.get(ctx, c.base()+"/repos/"+repo+"/releases/latest", maxReleaseJSON, "application/vnd.github+json", fetchTimeout, &buf); err != nil {
		return Release{}, err
	}
	var r Release
	if err := json.Unmarshal(buf.Bytes(), &r); err != nil || r.Tag == "" {
		return Release{}, fmt.Errorf("%w: unreadable release", ErrNoRelease)
	}
	return r, nil
}

// Download streams an asset to w: https only, at most limit bytes, and, if
// exactly size bytes (what the release states; size <= 0 is refused). It returns the
// byte count and the hex SHA-256 of what was written; on an error w may
// hold a partial file the caller must discard.
func (c *Client) Download(ctx context.Context, assetURL string, size, limit int64, w io.Writer) (int64, string, error) {
	if size <= 0 {
		return 0, "", fmt.Errorf("%w: the release states no size for the asset", ErrNoRelease)
	}
	if u, err := url.Parse(assetURL); err != nil {
		return 0, "", fmt.Errorf("%w: asset URL is unusable", ErrNoRelease)
	} else if err := c.allowedURL(u); err != nil {
		return 0, "", fmt.Errorf("%w: asset URL: %v", ErrNoRelease, err)
	}
	timeout := c.DownloadTimeout
	if timeout <= 0 {
		timeout = DefaultDownloadTimeout
	}
	n, sum, err := c.get(ctx, assetURL, limit, "application/octet-stream", timeout, w)
	if err != nil {
		return 0, "", err
	}
	if n != size {
		return 0, "", fmt.Errorf("%w: download has %d bytes, release says %d", ErrNoRelease, n, size)
	}
	return n, sum, nil
}

// Truncate cuts s to at most n bytes on a rune boundary.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
