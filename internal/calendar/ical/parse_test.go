package ical

import (
	"strings"
	"testing"
)

func TestParseUnfoldEscapes(t *testing.T) {
	raw := cal(
		"BEGIN:VEVENT",
		"UID:a",
		`SUMMARY:Hallo\, Welt\; mit\nZeile und \\ Backslash`,
		"DESCRIPTION:Eine lan",
		" ge Zeile",
		"\tmit Tab",
		`LOCATION;LANGUAGE=de;X-Q="a:b;c",zwei:Küche: oben`,
		"DTSTART:20261124T080000Z",
		"BEGIN:VALARM",
		"DESCRIPTION:Alarm",
		"END:VALARM",
		"END:VEVENT",
		"BEGIN:VTODO",
		"UID:todo",
		"DTSTART:20261124T080000Z",
		"END:VTODO",
	)
	for _, variant := range []string{raw, strings.ReplaceAll(raw, "\r\n", "\n")} {
		c, err := Parse(strings.NewReader(variant))
		if err != nil {
			t.Fatal(err)
		}
		if c.Name != "VCALENDAR" || len(c.Children) != 2 || c.Children[0].Name != "VEVENT" {
			t.Fatalf("structure: %+v", c)
		}
		var loc *Prop
		for i := range c.Children[0].Props {
			if c.Children[0].Props[i].Name == "LOCATION" {
				loc = &c.Children[0].Props[i]
			}
		}
		if loc == nil || loc.Value != "Küche: oben" || strings.Join(loc.Params["X-Q"], "|") != "a:b;c|zwei" || loc.Params["LANGUAGE"][0] != "de" {
			t.Fatalf("location prop: %+v", loc)
		}
		evs := Events(c, berlin(t))
		if len(evs) != 1 {
			t.Fatalf("events: %d", len(evs))
		}
		e := evs[0]
		if e.Summary != "Hallo, Welt; mit\nZeile und \\ Backslash" {
			t.Fatalf("summary %q", e.Summary)
		}
		if e.Description != "Eine lange Zeilemit Tab" {
			t.Fatalf("description %q", e.Description)
		}
		if e.Location != "Küche: oben" {
			t.Fatalf("location %q", e.Location)
		}
	}
}

func TestParseRejectsHugeOrDeep(t *testing.T) {
	deep := strings.Repeat("BEGIN:X\r\n", 9) + strings.Repeat("END:X\r\n", 9)
	var many strings.Builder
	many.WriteString("BEGIN:VCALENDAR\r\n")
	for i := 0; i < 20001; i++ {
		many.WriteString("BEGIN:VEVENT\r\nEND:VEVENT\r\n")
	}
	many.WriteString("END:VCALENDAR\r\n")
	cases := map[string]string{
		"huge line":     "BEGIN:VCALENDAR\r\nX-A:" + strings.Repeat("a", 1<<20) + "\r\nEND:VCALENDAR\r\n",
		"huge folded":   "BEGIN:VCALENDAR\r\nX-A:" + strings.Repeat("aaaaaaaaaa\r\n ", 120000) + "\r\nEND:VCALENDAR\r\n",
		"deep":          deep,
		"many":          many.String(),
		"empty":         "",
		"unbalanced":    "BEGIN:VCALENDAR\r\nEND:VEVENT\r\n",
		"unterminated":  "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\n",
		"binary":        "\x00\xff\xfe;;::\"\r\n\t\r\n",
		"end without":   "END:VCALENDAR\r\n",
		"begin no name": "BEGIN:\r\nEND:\r\n",
	}
	for name, in := range cases {
		if _, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	// Malformed property lines are dropped, not fatal.
	c, err := Parse(strings.NewReader("BEGIN:VCALENDAR\r\nGARBAGE\r\nX-A;P=\"open:v\r\nX-B:ok\r\nEND:VCALENDAR\r\n"))
	if err != nil || len(c.Props) != 1 || c.Props[0].Name != "X-B" {
		t.Fatalf("lenient lines: %v %+v", err, c)
	}
	// Exactly at the limits is fine.
	ok := strings.Repeat("BEGIN:X\r\n", 8) + strings.Repeat("END:X\r\n", 8)
	if _, err := Parse(strings.NewReader(ok)); err != nil {
		t.Fatalf("depth 8: %v", err)
	}
}

func TestParseBOM(t *testing.T) {
	raw := "\xEF\xBB\xBF" + cal(ev("UID:bom", "DTSTART:20261124T080000Z")...)
	c, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "VCALENDAR" || len(Events(c, berlin(t))) != 1 {
		t.Fatalf("structure: %+v", c)
	}
}
