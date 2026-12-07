package applog

import (
	"regexp"
	"sort"
	"unicode/utf8"
)

const (
	redacted     = "[redacted]"
	maxMessage   = 2000
	maxValue     = 2000
	maxAttrCount = 40
)

var (
	sensitiveKey = regexp.MustCompile(`(?i)token|password|passwd|secret|authorization|cookie|api_key|apikey|credential|jwt|session|private_key|privatekey|signing|otp|pin$|^pw$|refresh`)
	queryParam   = regexp.MustCompile(`(?i)\b(token|access_token|refresh_token|id_token|key|apikey|api_key|password|passwd|secret|client_secret|sig|signature|code|pin|otp|session|jwt)=([^&\s"']+)`)
	// "password": "x", password: x, Authorization: x (JSON, headers, key:value text).
	keyValue = regexp.MustCompile(`(?i)("?\b(?:password|passwd|secret|client_secret|token|access_token|refresh_token|id_token|api[_-]?key|x-api-key|authorization|proxy-authorization|cookie|set-cookie|pin|otp|jwt)"?\s*:\s*)((?:Bearer|Basic|Digest)\s+)?("[^"]*"|[^\s,;}]+)`)
	bearer   = regexp.MustCompile(`(?i)\b(Bearer|Basic|Digest)\s+[A-Za-z0-9._~+/=-]+`)
	userinfo = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s@?#]+@`)
)

// RedactString removes secrets from free text: values of well-known
// query/form parameters, key: value pairs of secret-looking keys (JSON,
// headers), Bearer/Basic/Digest credentials and userinfo in URLs.
func RedactString(s string) string {
	s = userinfo.ReplaceAllString(s, "${1}"+redacted+"@")
	s = keyValue.ReplaceAllString(s, "${1}${2}"+redacted)
	s = bearer.ReplaceAllString(s, "${1} "+redacted)
	s = queryParam.ReplaceAllString(s, "${1}="+redacted)
	return s
}

// truncate cuts s to at most n runes (adding an ellipsis).
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// RedactAttrs returns a copy of attrs without secrets and within the size
// limits: values of sensitive-looking keys become "[redacted]", strings are
// redacted and capped, at most 40 attributes are kept (smallest keys
// first). error values are stored as their Error() string.
func RedactAttrs(attrs map[string]any) map[string]any {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > maxAttrCount {
		keys = keys[:maxAttrCount]
	}
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		if sensitiveKey.MatchString(k) {
			out[k] = redacted
			continue
		}
		switch v := attrs[k].(type) {
		case string:
			out[k] = truncate(RedactString(v), maxValue)
		case error:
			out[k] = truncate(RedactString(v.Error()), maxValue)
		case nil, bool, int, int64, uint64, float64:
			out[k] = v
		default:
			out[k] = truncate(RedactString(sprint(v)), maxValue)
		}
	}
	return out
}

// RedactMessage redacts and caps a message.
func RedactMessage(s string) string { return truncate(RedactString(s), maxMessage) }
