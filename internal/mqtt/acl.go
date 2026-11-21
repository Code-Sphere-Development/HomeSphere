package mqtt

import (
	"errors"
	"strings"
)

// ACLRule allows reading (subscribing to) and/or writing (publishing to)
// the topics matching Pattern, an MQTT topic filter such as "zigbee2mqtt/#".
type ACLRule struct {
	Pattern string `json:"pattern"`
	Read    bool   `json:"read"`
	Write   bool   `json:"write"`
}

const (
	maxRules      = 100
	maxPatternLen = 512
)

// validFilter reports whether f is a valid MQTT topic filter that is not a
// shared subscription ("$share/…").
func validFilter(f string) error {
	if f == "" || len(f) > maxPatternLen {
		return errors.New("pattern must be 1 to 512 characters")
	}
	if strings.ContainsRune(f, 0) {
		return errors.New("pattern contains a NUL character")
	}
	if strings.HasPrefix(f, "$") {
		return errors.New("patterns must not start with $ (broker-internal topics)")
	}
	levels := strings.Split(f, "/")
	for i, l := range levels {
		switch {
		case l == "#":
			if i != len(levels)-1 {
				return errors.New("# is only allowed as the last level")
			}
		case l == "+":
		case strings.ContainsAny(l, "#+"):
			return errors.New("wildcards must take a whole level")
		}
	}
	return nil
}

// validateRules checks the rules of an account.
func validateRules(rules []ACLRule) error {
	if len(rules) > maxRules {
		return errors.New("too many ACL rules")
	}
	for _, r := range rules {
		if err := validFilter(r.Pattern); err != nil {
			return err
		}
	}
	return nil
}

// topicMatches reports whether the concrete topic matches the filter
// pattern (MQTT rules: "a/#" also matches "a"; a wildcard in the first level
// does not match topics starting with "$").
func topicMatches(pattern, topic string) bool {
	if strings.HasPrefix(topic, "$") && wildcardFirst(pattern) {
		return false
	}
	pl, tl := strings.Split(pattern, "/"), strings.Split(topic, "/")
	for i, p := range pl {
		if p == "#" {
			return true
		}
		if i >= len(tl) {
			return false
		}
		if p != "+" && p != tl[i] {
			return false
		}
	}
	return len(pl) == len(tl)
}

// filterWithin reports whether every topic the subscription filter can
// match is also matched by pattern: the filter is no wider than the pattern.
// Subscriptions are checked with it, so "#" or "+/x" cannot reach beyond an
// account's prefixes. A "$share/<group>/" prefix is ignored.
func filterWithin(filter, pattern string) bool {
	if rest, ok := strings.CutPrefix(filter, "$share/"); ok {
		_, f, found := strings.Cut(rest, "/")
		if !found {
			return false
		}
		filter = f
	}
	if filter == "" {
		return false
	}
	if strings.HasPrefix(filter, "$") && wildcardFirst(pattern) {
		return false
	}
	fl, pl := strings.Split(filter, "/"), strings.Split(pattern, "/")
	for i, p := range pl {
		if p == "#" {
			return true
		}
		if i >= len(fl) {
			return false
		}
		switch f := fl[i]; {
		case f == "#":
			return false // wider than anything but "#", handled above
		case p == "+":
		case f == "+" || f != p:
			return false
		}
	}
	return len(fl) == len(pl)
}

func wildcardFirst(pattern string) bool {
	first, _, _ := strings.Cut(pattern, "/")
	return first == "+" || first == "#"
}

// allowed reports whether rules permit writing to the topic or reading
// from the topic or subscription filter.
func allowed(rules []ACLRule, topic string, write bool) bool {
	for _, r := range rules {
		if write {
			if r.Write && topicMatches(r.Pattern, topic) {
				return true
			}
		} else if r.Read && filterWithin(topic, r.Pattern) {
			return true
		}
	}
	return false
}
