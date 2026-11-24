package ical

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"smarthome/internal/ids"
)

// ProdID identifies HomeSphere as the producer of written calendars.
const ProdID = "-//HomeSphere//Calendar//DE"

// NewEvent is the content of an event to create (spec §6). UID is
// optional: empty means a new ULID + "@homesphere". For all-day events only
// the dates of Start and End (exclusive) count.
type NewEvent struct {
	UID                          string
	Title, Location, Description string
	AllDay                       bool
	Start, End                   time.Time
}

// EventPatch lists the properties to change; nil fields stay as they are.
// An empty Location or Description removes the property. Changing AllDay
// requires Start and End.
type EventPatch struct {
	Title, Location, Description *string
	AllDay                       *bool
	Start, End                   *time.Time
}

const (
	stampLayout = "20060102T150405Z"
	localLayout = "20060102T150405"
	dateLayout  = "20060102"
)

// BuildEvent renders a VCALENDAR with one VEVENT (spec §6). Timed events
// use the TZID of loc (with a VTIMEZONE describing its transitions around
// the event) or UTC when loc has no IANA name; all-day events VALUE=DATE.
func BuildEvent(e NewEvent, loc *time.Location, now time.Time) string {
	if loc == nil {
		loc = time.UTC
	}
	uid := e.UID
	if uid == "" {
		uid = ids.New() + "@homesphere"
	}
	tzid := zoneName(loc)
	var b strings.Builder
	w := func(line string) { b.WriteString(fold(line, "\r\n")) }
	w("BEGIN:VCALENDAR")
	w("VERSION:2.0")
	w("PRODID:" + ProdID)
	w("CALSCALE:GREGORIAN")
	start, end := e.Start, e.End
	if e.AllDay {
		s, en := start.In(loc), end.In(loc)
		start = time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, loc)
		end = time.Date(en.Year(), en.Month(), en.Day(), 0, 0, 0, 0, loc)
		if !end.After(start) {
			end = start.AddDate(0, 0, 1)
		}
	} else if end.Before(start) {
		end = start
	}
	if !e.AllDay && tzid != "" {
		for _, l := range vtimezone(loc, tzid, start, end) {
			w(l)
		}
	}
	w("BEGIN:VEVENT")
	w("UID:" + uid)
	w("DTSTAMP:" + now.UTC().Format(stampLayout))
	w("SUMMARY:" + escapeText(e.Title))
	if e.AllDay {
		w("DTSTART;VALUE=DATE:" + start.Format(dateLayout))
		w("DTEND;VALUE=DATE:" + end.Format(dateLayout))
	} else {
		w(timeProp("DTSTART", start, tzid, loc))
		w(timeProp("DTEND", end, tzid, loc))
	}
	if e.Location != "" {
		w("LOCATION:" + escapeText(e.Location))
	}
	if e.Description != "" {
		w("DESCRIPTION:" + escapeText(e.Description))
	}
	w("END:VEVENT")
	w("END:VCALENDAR")
	return b.String()
}

// zoneName returns the IANA name of loc for a TZID, or "" for UTC and
// zones without a loadable name.
func zoneName(loc *time.Location) string {
	name := loc.String()
	if loc == time.UTC || name == "UTC" || name == "" || name == "Local" {
		return ""
	}
	if _, ok := resolveZone(name); !ok {
		return ""
	}
	return name
}

// timeProp renders NAME;TZID=…:local or NAME:utcZ when tzid is empty.
func timeProp(name string, t time.Time, tzid string, loc *time.Location) string {
	if tzid == "" {
		return name + ":" + t.UTC().Format(stampLayout)
	}
	return name + ";TZID=" + paramValue(tzid) + ":" + t.In(loc).Format(localLayout)
}

// vtimezone describes loc by its transitions from the year before start to
// the year after end, one STANDARD/DAYLIGHT block per transition; a zone
// without transitions gets a single STANDARD block.
func vtimezone(loc *time.Location, tzid string, start, end time.Time) []string {
	lines := []string{"BEGIN:VTIMEZONE", "TZID:" + tzid}
	from := time.Date(start.In(loc).Year()-1, 1, 1, 0, 0, 0, 0, loc)
	until := time.Date(end.In(loc).Year()+2, 1, 1, 0, 0, 0, 0, loc)
	n := 0
	for t := from; t.Before(until); {
		_, next := t.ZoneBounds()
		if next.IsZero() || !next.Before(until) {
			break
		}
		_, offFrom := t.Zone()
		name, offTo := next.Zone()
		kind := "STANDARD"
		if next.IsDST() {
			kind = "DAYLIGHT"
		}
		onset := next.UTC().Add(time.Duration(offFrom) * time.Second).Format(localLayout)
		lines = append(lines, "BEGIN:"+kind, "DTSTART:"+onset, "TZOFFSETFROM:"+offset(offFrom),
			"TZOFFSETTO:"+offset(offTo), "TZNAME:"+escapeText(name), "END:"+kind)
		t = next
		n++
	}
	if n == 0 {
		name, off := from.Zone()
		lines = append(lines, "BEGIN:STANDARD", "DTSTART:19700101T000000", "TZOFFSETFROM:"+offset(off),
			"TZOFFSETTO:"+offset(off), "TZNAME:"+escapeText(name), "END:STANDARD")
	}
	return append(lines, "END:VTIMEZONE")
}

func offset(sec int) string {
	sign := "+"
	if sec < 0 {
		sign, sec = "-", -sec
	}
	s := fmt.Sprintf("%s%02d%02d", sign, sec/3600, sec%3600/60)
	if sec%60 != 0 {
		s += fmt.Sprintf("%02d", sec%60)
	}
	return s
}

// escapeText encodes a TEXT value.
func escapeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`).Replace(s)
}

// paramValue quotes a parameter value when it contains : ; or ,.
func paramValue(v string) string {
	if strings.ContainsAny(v, ":;,") {
		return `"` + strings.ReplaceAll(v, `"`, "") + `"`
	}
	return v
}

// fold splits a content line into physical lines of at most 75 octets
// (continuations start with a space), never inside a UTF-8 sequence, each
// terminated by eol.
func fold(line, eol string) string {
	var b strings.Builder
	limit := 75
	for len(line) > limit {
		cut := limit
		for cut > 0 && line[cut]&0xC0 == 0x80 {
			cut--
		}
		if cut == 0 { // invalid UTF-8: cut anyway rather than loop
			cut = limit
		}
		b.WriteString(line[:cut])
		b.WriteString(eol)
		b.WriteByte(' ')
		line = line[cut:]
		limit = 74
	}
	b.WriteString(line)
	b.WriteString(eol)
	return b.String()
}

// rawLine is one logical line of a raw calendar: its original text
// (physical lines with their line endings) and its unfolded content.
type rawLine struct {
	text, content string
}

func splitRaw(raw string) (lines []rawLine, eol string) {
	eol = "\n"
	if strings.Contains(raw, "\r\n") {
		eol = "\r\n"
	}
	phys := strings.SplitAfter(raw, "\n")
	for _, p := range phys {
		if p == "" {
			continue
		}
		c := strings.TrimRight(p, "\r\n")
		if len(c) > 0 && (c[0] == ' ' || c[0] == '\t') && len(lines) > 0 {
			last := &lines[len(lines)-1]
			last.text += p
			last.content += c[1:]
			continue
		}
		lines = append(lines, rawLine{text: p, content: c})
	}
	if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1].text, "\n") {
		lines[n-1].text += eol
	}
	return lines, eol
}

// Patch changes the single VEVENT of raw (spec §6): only the properties
// set in p (SUMMARY, DTSTART, DTEND, LOCATION, DESCRIPTION), DURATION
// is dropped when DTEND is set, SEQUENCE is incremented, DTSTAMP and
// LAST-MODIFIED are set to now. Every other line stays byte-for-byte.
// Missing properties are inserted before the first subcomponent of the
// VEVENT (e.g. VALARM) or its END. New times keep the form of the
// existing property (its TZID, UTC or floating); a form that cannot carry
// the new value becomes UTC.
func Patch(raw string, p EventPatch, now time.Time) (string, error) {
	if p.AllDay != nil && (p.Start == nil || p.End == nil) {
		return "", errors.New("ical: changing all-day needs start and end")
	}
	lines, eol := splitRaw(raw)

	// Locate the VEVENT and its direct properties.
	type direct struct {
		name, prefix, value string
		params              map[string][]string
	}
	props := map[int]direct{}
	insertAt, events := -1, 0
	var stack []string
	for i, l := range lines {
		name, params, value, ok := splitLine(l.content)
		if !ok {
			continue
		}
		switch name {
		case "BEGIN":
			comp := strings.ToUpper(strings.TrimSpace(value))
			if insertAt < 0 && len(stack) > 0 && stack[len(stack)-1] == "VEVENT" {
				insertAt = i // first subcomponent of the VEVENT
			}
			stack = append(stack, comp)
			if comp == "VEVENT" {
				events++
			}
		case "END":
			comp := strings.ToUpper(strings.TrimSpace(value))
			if len(stack) == 0 || stack[len(stack)-1] != comp {
				return "", fmt.Errorf("ical: unexpected END:%s", comp)
			}
			stack = stack[:len(stack)-1]
			if comp == "VEVENT" && insertAt < 0 {
				insertAt = i
			}
		default:
			if len(stack) > 0 && stack[len(stack)-1] == "VEVENT" {
				props[i] = direct{name: name, prefix: l.content[:len(l.content)-len(value)], value: value, params: params}
			}
		}
	}
	if events != 1 {
		return "", fmt.Errorf("ical: expected exactly one VEVENT, found %d", events)
	}
	if len(stack) != 0 {
		return "", errors.New("ical: unbalanced components")
	}

	var dtstart, dtend *Prop
	for i := range lines {
		d, ok := props[i]
		if !ok {
			continue
		}
		pp := Prop{Name: d.name, Value: d.value, Params: d.params}
		if d.name == "DTSTART" && dtstart == nil {
			dtstart = &pp
		}
		if d.name == "DTEND" && dtend == nil {
			dtend = &pp
		}
	}
	allDay := dtstart != nil && isDateValue(*dtstart, dtstart.Value)
	if p.AllDay != nil {
		allDay = *p.AllDay
	}
	stamp := now.UTC().Format(stampLayout)
	done := map[string]bool{}
	var out strings.Builder
	emit := func(line string) { out.WriteString(fold(line, eol)) }
	insertMissing := func() {
		add := func(name, line string) {
			if !done[name] {
				emit(line)
				done[name] = true
			}
		}
		add("DTSTAMP", "DTSTAMP:"+stamp)
		if p.Title != nil {
			add("SUMMARY", "SUMMARY:"+escapeText(*p.Title))
		}
		if p.Start != nil {
			add("DTSTART", renderTime("DTSTART", *p.Start, allDay, dtstart))
		}
		if p.End != nil {
			spec := dtend
			if spec == nil {
				spec = dtstart
			}
			add("DTEND", renderTime("DTEND", *p.End, allDay, spec))
		}
		if p.Location != nil && *p.Location != "" {
			add("LOCATION", "LOCATION:"+escapeText(*p.Location))
		}
		if p.Description != nil && *p.Description != "" {
			add("DESCRIPTION", "DESCRIPTION:"+escapeText(*p.Description))
		}
		add("SEQUENCE", "SEQUENCE:1")
		add("LAST-MODIFIED", "LAST-MODIFIED:"+stamp)
	}
	for i, l := range lines {
		if i == insertAt {
			insertMissing()
		}
		d, ok := props[i]
		if !ok {
			out.WriteString(l.text)
			continue
		}
		switch {
		case d.name == "SUMMARY" && p.Title != nil:
			emit(d.prefix + escapeText(*p.Title))
		case d.name == "LOCATION" && p.Location != nil:
			if *p.Location != "" {
				emit(d.prefix + escapeText(*p.Location))
			}
		case d.name == "DESCRIPTION" && p.Description != nil:
			if *p.Description != "" {
				emit(d.prefix + escapeText(*p.Description))
			}
		case d.name == "DTSTART" && p.Start != nil:
			emit(renderTime("DTSTART", *p.Start, allDay, dtstart))
		case d.name == "DTEND" && p.End != nil:
			emit(renderTime("DTEND", *p.End, allDay, dtend))
		case d.name == "DURATION" && p.End != nil:
			// DTEND replaces DURATION.
		case d.name == "SEQUENCE":
			n, err := strconv.Atoi(strings.TrimSpace(d.value))
			if err != nil || n < 0 {
				n = 0
			}
			emit("SEQUENCE:" + strconv.Itoa(n+1))
		case d.name == "DTSTAMP" || d.name == "LAST-MODIFIED":
			emit(d.name + ":" + stamp)
		default:
			out.WriteString(l.text)
			continue
		}
		done[d.name] = true
	}
	return out.String(), nil
}

// renderTime renders DTSTART/DTEND for Patch in the form of the existing
// property spec (nil = none).
func renderTime(name string, t time.Time, allDay bool, spec *Prop) string {
	if allDay {
		return name + ";VALUE=DATE:" + t.Format(dateLayout)
	}
	if spec != nil && !isDateValue(*spec, spec.Value) {
		v := strings.TrimSpace(spec.Value)
		if tzid := spec.Param("TZID"); tzid != "" {
			if loc, ok := resolveZone(tzid); ok {
				return name + ";TZID=" + paramValue(tzid) + ":" + t.In(loc).Format(localLayout)
			}
		} else if !strings.HasSuffix(strings.ToUpper(v), "Z") {
			return name + ":" + t.Format(localLayout)
		}
	}
	return name + ":" + t.UTC().Format(stampLayout)
}
