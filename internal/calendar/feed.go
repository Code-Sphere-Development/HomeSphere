package calendar

import (
	"maps"
	"slices"
	"strings"

	"smarthome/internal/calendar/caldav"
	"smarthome/internal/calendar/ical"
)

// Limits of splitFeed on its own input (the feed itself is at most
// caldav.MaxBody).
const (
	maxFeedZones      = 100     // VTIMEZONE blocks kept
	maxFeedZoneBytes  = 1 << 20 // their total size
	maxFeedOutputSize = 2 * caldav.MaxBody
)

func splitFeedTag(tag string) (etag, lastModified string) {
	// Last-Modified (an HTTP date) never contains "|".
	i := strings.LastIndex(tag, "|")
	if i < 0 {
		return "", ""
	}
	return tag[:i], tag[i+1:]
}

func joinFeedTag(etag, lastModified string) string {
	if etag == "" && lastModified == "" {
		return ""
	}
	return etag + "|" + lastModified
}

// objectUID is the UID of the first VEVENT of a calendar object ("" when
// it has none or does not parse).
func objectUID(ics string) string {
	c, err := ical.Parse(strings.NewReader(ics))
	if err != nil {
		return ""
	}
	var find func(*ical.Component) string
	find = func(c *ical.Component) string {
		if c.Name == "VEVENT" {
			if p, ok := c.Prop("UID"); ok {
				return strings.TrimSpace(p.Value)
			}
			return ""
		}
		for _, ch := range c.Children {
			if uid := find(ch); uid != "" {
				return uid
			}
		}
		return ""
	}
	return find(c)
}

// contentLine splits an unfolded content line into its name (upper case),
// the values of its TZID parameters and its value. Quoted parameter values
// may contain ':' and ';'.
func contentLine(flat string) (name string, tzids []string, value string) {
	inQuote := false
	end := len(flat)
	var segs []string
	start := 0
	for i := 0; i < len(flat); i++ {
		switch c := flat[i]; {
		case c == '"':
			inQuote = !inQuote
		case inQuote:
		case c == ';':
			segs = append(segs, flat[start:i])
			start = i + 1
		case c == ':':
			end = i
		}
		if end < len(flat) {
			break
		}
	}
	segs = append(segs, flat[start:end])
	if end < len(flat) {
		value = flat[end+1:]
	}
	name = strings.ToUpper(strings.TrimSpace(segs[0]))
	for _, p := range segs[1:] {
		k, v, ok := strings.Cut(p, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "TZID") {
			tzids = append(tzids, strings.Trim(strings.TrimSpace(v), `"`))
		}
	}
	return name, tzids, strings.TrimSpace(value)
}

// splitFeed cuts an ICS feed into one object per UID (href = UID): a
// VCALENDAR with the feed's VERSION, PRODID and CALSCALE, the VTIMEZONEs
// whose TZID a property of that UID's events names in a TZID parameter,
// and every VEVENT of that UID, line for line as in the feed. VEVENTs
// without UID are dropped. Objects keep the order of their UIDs' first
// appearance.
//
// The work is bounded: at most MaxObjects UIDs, maxFeedZones VTIMEZONEs of
// together maxFeedZoneBytes, and maxFeedOutputSize bytes of objects. When
// UIDs or objects were dropped, truncated is set and the last object
// carries problem "truncated" (ReplaceObjects keeps it).
func splitFeed(body string) (objs []Object, truncated bool) {
	body = strings.TrimPrefix(body, "\ufeff")
	type block struct {
		kind, key string // key: UID of a VEVENT, TZID of a VTIMEZONE
		tzids     []string
		raw       strings.Builder
	}
	type group struct {
		raw   strings.Builder
		tzids map[string]bool
	}
	var header strings.Builder
	seenHeader := map[string]bool{}
	zones := map[string]string{} // TZID -> raw block
	zoneBytes := 0
	groups := map[string]*group{}
	var order []string
	var stack []string
	var cur *block

	finish := func(b *block) {
		if b.key == "" {
			return
		}
		raw := b.raw.String()
		if b.kind == "VTIMEZONE" {
			if _, dup := zones[b.key]; !dup && len(zones) < maxFeedZones && zoneBytes+len(raw) <= maxFeedZoneBytes {
				zones[b.key] = raw
				zoneBytes += len(raw)
			}
			return
		}
		g := groups[b.key]
		if g == nil {
			if len(order) >= MaxObjects {
				truncated = true
				return
			}
			g = &group{tzids: map[string]bool{}}
			groups[b.key] = g
			order = append(order, b.key)
		}
		g.raw.WriteString(raw)
		for _, z := range b.tzids {
			g.tzids[z] = true
		}
	}

	handle := func(raw, flat string) {
		name, tzids, value := contentLine(flat)
		inCal := len(stack) >= 1 && stack[0] == "VCALENDAR"
		switch name {
		case "BEGIN":
			comp := strings.ToUpper(value)
			if cur == nil && inCal && len(stack) == 1 && (comp == "VEVENT" || comp == "VTIMEZONE") {
				cur = &block{kind: comp}
			}
			stack = append(stack, comp)
		case "END":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default:
			if cur != nil && len(stack) == 2 && cur.key == "" &&
				((cur.kind == "VEVENT" && name == "UID") || (cur.kind == "VTIMEZONE" && name == "TZID")) {
				cur.key = value
			}
			if cur != nil && cur.kind == "VEVENT" {
				cur.tzids = append(cur.tzids, tzids...)
			}
			if cur == nil && inCal && len(stack) == 1 && !seenHeader[name] &&
				(name == "VERSION" || name == "PRODID" || name == "CALSCALE") {
				seenHeader[name] = true
				header.WriteString(raw)
			}
		}
		if cur != nil {
			cur.raw.WriteString(raw)
			if len(stack) == 1 { // the block's END
				finish(cur)
				cur = nil
			}
		}
	}

	var raw, flat strings.Builder
	flush := func() {
		if raw.Len() > 0 {
			handle(raw.String(), flat.String())
		}
		raw.Reset()
		flat.Reset()
	}
	for len(body) > 0 {
		line := body
		if i := strings.IndexByte(body, '\n'); i >= 0 {
			line, body = body[:i+1], body[i+1:]
		} else {
			body = ""
		}
		content := strings.TrimRight(line, "\r\n")
		if !strings.HasSuffix(line, "\n") {
			line += "\r\n"
		}
		if content != "" && (content[0] == ' ' || content[0] == '\t') && raw.Len() > 0 {
			raw.WriteString(line)
			flat.WriteString(content[1:])
			continue
		}
		flush()
		if content == "" {
			continue
		}
		raw.WriteString(line)
		flat.WriteString(content)
	}
	flush()

	hdr := header.String()
	if !seenHeader["VERSION"] {
		hdr = "VERSION:2.0\r\n" + hdr
	}
	total := 0
	objs = make([]Object, 0, len(order))
	for _, uid := range order {
		g := groups[uid]
		var b strings.Builder
		b.WriteString("BEGIN:VCALENDAR\r\n")
		b.WriteString(hdr)
		for _, z := range slices.Sorted(maps.Keys(g.tzids)) {
			b.WriteString(zones[z]) // "" for a zone without block
		}
		b.WriteString(g.raw.String())
		b.WriteString("END:VCALENDAR\r\n")
		if total+b.Len() > maxFeedOutputSize {
			truncated = true
			break
		}
		total += b.Len()
		objs = append(objs, Object{Href: uid, UID: uid, ICS: b.String()})
	}
	if truncated && len(objs) > 0 {
		objs[len(objs)-1].Problem = ProblemTruncated
	}
	return objs, truncated
}
