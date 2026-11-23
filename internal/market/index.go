// Package market implements the marketplace: sources, catalog and installer.
// The signed index format itself lives in internal/marketindex (shared with
// the app supervisor); this file re-exports it under the market names.
package market

import "smarthome/internal/marketindex"

// Index format types, see internal/marketindex.
type (
	PublicKey = marketindex.PublicKey
	SecretKey = marketindex.SecretKey
	Index     = marketindex.Index
	Package   = marketindex.Package
	Media     = marketindex.Media
	Rating    = marketindex.Rating
	Ref       = marketindex.Ref
	Version   = marketindex.Version
	Artifact  = marketindex.Artifact
)

// Limits of the index format (spec §4.2).
const (
	IndexFormat       = marketindex.IndexFormat
	MaxIndexSize      = marketindex.MaxIndexSize
	MaxVersions       = marketindex.MaxVersions
	MaxPackages       = marketindex.MaxPackages
	MaxScreenshots    = marketindex.MaxScreenshots
	MaxMediaSize      = marketindex.MaxMediaSize
	maxPluginArtifact = marketindex.MaxPluginArtifact
	maxWidgetArtifact = marketindex.MaxWidgetArtifact
	maxTemplateSize   = marketindex.MaxTemplateSize
)

// Package types.
const (
	TypePlugin   = marketindex.TypePlugin
	TypeWidget   = marketindex.TypeWidget
	TypeTemplate = marketindex.TypeTemplate
	TypeApp      = marketindex.TypeApp
)

// ErrBadSignature is returned by Verify for every kind of invalid signature.
var ErrBadSignature = marketindex.ErrBadSignature

var sha256Pattern = marketindex.SHA256Pattern

// ParsePublicKey parses "smarthome-market-v1:<base64 of 32 bytes>".
func ParsePublicKey(s string) (PublicKey, error) { return marketindex.ParsePublicKey(s) }

// ParseSecretKey parses "smarthome-market-secret-v1:<base64 of 64 bytes>".
func ParseSecretKey(s string) (SecretKey, error) { return marketindex.ParseSecretKey(s) }

// GenerateKey creates a new key pair.
func GenerateKey() (SecretKey, PublicKey, error) { return marketindex.GenerateKey() }

// Sign signs the exact bytes of data (one-line base64 for index.json.sig).
func Sign(sk SecretKey, data []byte) string { return marketindex.Sign(sk, data) }

// Verify checks sig over the exact bytes of data.
func Verify(pk PublicKey, data []byte, sig string) error { return marketindex.Verify(pk, data, sig) }

// ParseIndex decodes and validates an index.json.
func ParseIndex(data []byte) (Index, error) { return marketindex.ParseIndex(data) }

// VerifyIndex checks the signature first and parses only then.
func VerifyIndex(pk PublicKey, data []byte, sig string) (Index, error) {
	return marketindex.VerifyIndex(pk, data, sig)
}

func validID(typ, id string) bool { return marketindex.ValidID(typ, id) }

func isPrerelease(v string) bool { return marketindex.IsPrerelease(v) }
