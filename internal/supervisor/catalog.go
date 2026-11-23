package supervisor

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
)

//go:embed catalog.json
var catalogJSON []byte

// allowedCaps is the only set of capabilities a catalog entry may add back
// after the unconditional CapDrop ALL.
var allowedCaps = map[string]bool{
	"CHOWN": true, "SETUID": true, "SETGID": true,
	"DAC_OVERRIDE": true, "FOWNER": true, "NET_BIND_SERVICE": true,
}

var (
	idRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	volNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,30}$`)
	envKeyRe   = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	repoPartRe = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)
	repoHostRe = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?::[0-9]{1,5})?$`)
	imageTagRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	// digestImageRe: a market app image, pinned by digest (spec §8).
	digestImageRe = regexp.MustCompile(`^[a-z0-9./_:-]+@sha256:[a-f0-9]{64}$`)
)

// CatalogText is a localized string.
type CatalogText struct {
	De string `json:"de"`
	En string `json:"en"`
}

// CatalogVolume is a named Docker volume and its mount path in the container.
type CatalogVolume struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// CatalogEntry is one installable app. The schema deliberately has no fields
// for privileged mode, network mode, devices, binds or security options.
type CatalogEntry struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description CatalogText       `json:"description"`
	Icon        string            `json:"icon"`
	Image       string            `json:"image"`
	WebPort     int               `json:"web_port"`
	Volumes     []CatalogVolume   `json:"volumes"`
	Env         map[string]string `json:"env"`
	CapAdd      []string          `json:"cap_add"`
	MemoryMB    int               `json:"memory_mb"`
}

// LoadCatalog returns the embedded catalog, validated and sorted by name.
func LoadCatalog() ([]CatalogEntry, error) {
	return parseCatalog(catalogJSON)
}

func parseCatalog(data []byte) ([]CatalogEntry, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var entries []CatalogEntry
	if err := dec.Decode(&entries); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("catalog: trailing data")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if err := ValidateEntry(e); err != nil {
			return nil, fmt.Errorf("catalog entry %q: %w", e.ID, err)
		}
		if seen[e.ID] {
			return nil, fmt.Errorf("catalog entry %q: duplicate id", e.ID)
		}
		seen[e.ID] = true
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name)
		if a != b {
			return a < b
		}
		return entries[i].ID < entries[j].ID
	})
	return entries, nil
}

// ValidateEntry checks a single entry against the catalog schema rules.
func ValidateEntry(e CatalogEntry) error {
	if err := validateImage(e.Image); err != nil {
		return err
	}
	return validateFields(e)
}

// ValidateMarketEntry checks the app entry of a market index version: the
// catalog schema rules, except that the image must be pinned by digest
// (spec §8).
func ValidateMarketEntry(e CatalogEntry) error {
	if err := validateDigestImage(e.Image); err != nil {
		return err
	}
	return validateFields(e)
}

// validateFields checks everything of an entry but the image.
func validateFields(e CatalogEntry) error {
	if !idRe.MatchString(e.ID) {
		return errors.New("invalid id")
	}
	if strings.TrimSpace(e.Name) == "" {
		return errors.New("name is empty")
	}
	if strings.TrimSpace(e.Description.De) == "" || strings.TrimSpace(e.Description.En) == "" {
		return errors.New("description (de and en) is empty")
	}
	if e.WebPort < 1 || e.WebPort > 65535 {
		return errors.New("web_port out of range")
	}
	names, paths := map[string]bool{}, map[string]bool{}
	for _, v := range e.Volumes {
		if !volNameRe.MatchString(v.Name) {
			return fmt.Errorf("invalid volume name %q", v.Name)
		}
		if !path.IsAbs(v.Path) || path.Clean(v.Path) != v.Path || v.Path == "/" {
			return fmt.Errorf("invalid volume path %q", v.Path)
		}
		if names[v.Name] || paths[v.Path] {
			return fmt.Errorf("duplicate volume %q", v.Name)
		}
		names[v.Name], paths[v.Path] = true, true
	}
	for k := range e.Env {
		if !envKeyRe.MatchString(k) {
			return fmt.Errorf("invalid env key %q", k)
		}
	}
	for _, c := range e.CapAdd {
		if !allowedCaps[c] {
			return fmt.Errorf("capability %q is not allowed", c)
		}
	}
	if e.MemoryMB < 64 || e.MemoryMB > 4096 {
		return errors.New("memory_mb out of range")
	}
	return nil
}

// splitImage splits repo[:tag]; the tag is empty when absent. A colon before
// the last slash belongs to a registry port, not to a tag.
func splitImage(image string) (repo, tag string) {
	i := strings.LastIndex(image, ":")
	if i < 0 || strings.Contains(image[i+1:], "/") {
		return image, ""
	}
	return image[:i], image[i+1:]
}

func validateImage(image string) error {
	if strings.Contains(image, "@") {
		return errors.New("image must not contain a digest")
	}
	repo, tag := splitImage(image)
	if tag == "" {
		return errors.New("image needs an explicit tag")
	}
	if tag == "latest" || !imageTagRe.MatchString(tag) {
		return errors.New("invalid image tag")
	}
	return validateRepo(repo)
}

// validateDigestImage checks name[:tag]@sha256:<64 hex>.
func validateDigestImage(image string) error {
	if !digestImageRe.MatchString(image) {
		return errors.New("image must be pinned by digest (name@sha256:<64 hex>)")
	}
	name, _, _ := strings.Cut(image, "@")
	repo, tag := splitImage(name)
	if tag != "" && !imageTagRe.MatchString(tag) {
		return errors.New("invalid image tag")
	}
	return validateRepo(repo)
}

// validateAnyImage accepts a catalog image (repo:tag) or a market image
// pinned by digest.
func validateAnyImage(image string) error {
	if strings.Contains(image, "@") {
		return validateDigestImage(image)
	}
	return validateImage(image)
}

// pullRef returns what to pull and inspect: repo:tag, or repo@sha256:… for
// a digest-pinned image (a tag before the digest is only informative).
func pullRef(image string) string {
	name, digest, ok := strings.Cut(image, "@")
	if !ok {
		return image
	}
	repo, _ := splitImage(name)
	return repo + "@" + digest
}

func validateRepo(repo string) error {
	parts := strings.Split(repo, "/")
	for i, p := range parts {
		re := repoPartRe
		if i == 0 && len(parts) > 1 {
			re = repoHostRe
		}
		if !re.MatchString(p) {
			return errors.New("invalid image repository")
		}
	}
	return nil
}
