// Package version holds the platform version and SemVer comparison.
package version

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is the platform version. Release builds override it with
// -ldflags "-X smarthome/internal/version.Version=…".
var Version = "0.6.0-dev"

type parsed struct {
	core [3]uint64
	pre  []string // empty: a release
}

// Valid reports whether s is a version of the form x.y.z[-pre], where pre is
// dot-separated alphanumeric identifiers.
func Valid(s string) bool {
	_, err := parse(s)
	return err == nil
}

// Compare orders two versions per SemVer, pre-releases included: it returns
// -1, 0 or 1. A "-dev" suffix is ignored, so "0.6.0-dev" equals "0.6.0".
func Compare(a, b string) (int, error) {
	pa, err := parse(a)
	if err != nil {
		return 0, err
	}
	pb, err := parse(b)
	if err != nil {
		return 0, err
	}
	for i := range pa.core {
		if c := cmpUint(pa.core[i], pb.core[i]); c != 0 {
			return c, nil
		}
	}
	switch {
	case len(pa.pre) == 0 && len(pb.pre) == 0:
		return 0, nil
	case len(pa.pre) == 0:
		return 1, nil
	case len(pb.pre) == 0:
		return -1, nil
	}
	for i := 0; i < len(pa.pre) && i < len(pb.pre); i++ {
		if c := cmpIdent(pa.pre[i], pb.pre[i]); c != 0 {
			return c, nil
		}
	}
	return cmpUint(uint64(len(pa.pre)), uint64(len(pb.pre))), nil
}

func parse(s string) (parsed, error) {
	var p parsed
	core, pre, hasPre := strings.Cut(s, "-")
	if hasPre && pre == "dev" {
		hasPre = false // development builds count as the plain release
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return p, fmt.Errorf("version %q: want x.y.z[-pre]", s)
	}
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') || !allDigits(part) {
			return p, fmt.Errorf("version %q: bad number %q", s, part)
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return p, fmt.Errorf("version %q: %w", s, err)
		}
		p.core[i] = n
	}
	if hasPre {
		p.pre = strings.Split(pre, ".")
		for _, id := range p.pre {
			if id == "" || !alnum(id) {
				return parsed{}, fmt.Errorf("version %q: bad pre-release %q", s, pre)
			}
		}
	}
	return p, nil
}

func cmpIdent(a, b string) int {
	an, bn := allDigits(a), allDigits(b)
	switch {
	case an && bn:
		// Compare numerically without overflow: shorter is smaller.
		if len(a) != len(b) {
			return cmpUint(uint64(len(a)), uint64(len(b)))
		}
		return strings.Compare(a, b)
	case an:
		return -1 // numeric identifiers rank below alphanumeric ones
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}

func cmpUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

func alnum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}
