// Package ical reads and writes iCalendar data (RFC 5545) and expands
// recurring events into occurrences (spec §5, §6). It is pure: no I/O
// besides the reader handed to Parse, no clock besides the times passed in.
package ical

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Parser limits (spec §5): they bound memory and work for hostile input.
const (
	MaxLineBytes  = 1 << 20 // one unfolded content line
	MaxDepth      = 8       // nesting of BEGIN/END
	MaxComponents = 20000   // BEGIN lines in one stream
)

// Prop is one content line: name (upper case), parameters (names upper
// case, values as given, unquoted) and the raw value (not unescaped).
type Prop struct {
	Name   string
	Value  string
	Params map[string][]string
}

// Param returns the first value of a parameter or "".
func (p Prop) Param(name string) string {
	if v := p.Params[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// Component is a BEGIN/END block with its properties and nested blocks.
type Component struct {
	Name     string
	Props    []Prop
	Children []*Component
}

// Prop returns the first property with the given name.
func (c *Component) Prop(name string) (Prop, bool) {
	for _, p := range c.Props {
		if p.Name == name {
			return p, true
		}
	}
	return Prop{}, false
}

// Parse reads an iCalendar stream. It returns the single top-level
// component (normally VCALENDAR); a stream with several top-level
// components yields a nameless root holding them as children. Structural
// errors (unbalanced BEGIN/END, limits exceeded, no component) fail; a
// malformed property line is dropped so one bad line does not hide a
// whole calendar. Content outside any component is ignored.
func Parse(r io.Reader) (*Component, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	if bom, err := br.Peek(3); err == nil && string(bom) == "\xEF\xBB\xBF" {
		_, _ = br.Discard(3) // UTF-8 BOM (Outlook/Exchange exports)
	}
	lr := &lineReader{r: br}
	var (
		stack []*Component
		tops  []*Component
		count int
	)
	for {
		line, err := lr.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if line == "" {
			continue
		}
		name, params, value, ok := splitLine(line)
		if !ok {
			continue
		}
		switch name {
		case "BEGIN":
			comp := strings.ToUpper(strings.TrimSpace(value))
			if comp == "" {
				return nil, errors.New("ical: BEGIN without name")
			}
			if len(stack) >= MaxDepth {
				return nil, fmt.Errorf("ical: nesting deeper than %d", MaxDepth)
			}
			if count++; count > MaxComponents {
				return nil, fmt.Errorf("ical: more than %d components", MaxComponents)
			}
			c := &Component{Name: comp}
			if len(stack) == 0 {
				tops = append(tops, c)
			} else {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, c)
			}
			stack = append(stack, c)
		case "END":
			comp := strings.ToUpper(strings.TrimSpace(value))
			if len(stack) == 0 || stack[len(stack)-1].Name != comp {
				return nil, fmt.Errorf("ical: unexpected END:%s", comp)
			}
			stack = stack[:len(stack)-1]
		default:
			if len(stack) == 0 {
				continue
			}
			c := stack[len(stack)-1]
			c.Props = append(c.Props, Prop{Name: name, Value: value, Params: params})
		}
	}
	if len(stack) > 0 {
		return nil, fmt.Errorf("ical: missing END:%s", stack[len(stack)-1].Name)
	}
	switch len(tops) {
	case 0:
		return nil, errors.New("ical: no component")
	case 1:
		return tops[0], nil
	default:
		return &Component{Children: tops}, nil
	}
}

// lineReader yields unfolded logical lines (RFC 5545 §3.1).
type lineReader struct {
	r       *bufio.Reader
	pending []byte // first physical line of the next logical line
	has     bool
	eof     bool
}

// physical reads one physical line without its line ending.
func (l *lineReader) physical() ([]byte, error) {
	var buf []byte
	for {
		chunk, err := l.r.ReadSlice('\n')
		if len(buf)+len(chunk) > MaxLineBytes+2 {
			return nil, fmt.Errorf("ical: line longer than %d bytes", MaxLineBytes)
		}
		buf = append(buf, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF {
			if len(buf) == 0 {
				return nil, io.EOF
			}
			if n := len(buf); buf[n-1] == '\r' {
				buf = buf[:n-1]
			}
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
		buf = buf[:len(buf)-1]
		if n := len(buf); n > 0 && buf[n-1] == '\r' {
			buf = buf[:n-1]
		}
		return buf, nil
	}
}

func (l *lineReader) next() (string, error) {
	var line []byte
	if l.has {
		line, l.has = l.pending, false
	} else {
		if l.eof {
			return "", io.EOF
		}
		p, err := l.physical()
		if err == io.EOF {
			l.eof = true
			return "", io.EOF
		}
		if err != nil {
			return "", err
		}
		line = p
	}
	for !l.eof {
		p, err := l.physical()
		if err == io.EOF {
			l.eof = true
			break
		}
		if err != nil {
			return "", err
		}
		if len(p) > 0 && (p[0] == ' ' || p[0] == '\t') {
			if len(line)+len(p)-1 > MaxLineBytes {
				return "", fmt.Errorf("ical: line longer than %d bytes", MaxLineBytes)
			}
			line = append(line, p[1:]...)
			continue
		}
		l.pending, l.has = p, true
		break
	}
	if len(line) > MaxLineBytes {
		return "", fmt.Errorf("ical: line longer than %d bytes", MaxLineBytes)
	}
	return string(line), nil
}

// splitLine splits "NAME;P=a,"b:c":value". ok is false for a malformed
// line (no colon, unterminated quote, empty name).
func splitLine(line string) (name string, params map[string][]string, value string, ok bool) {
	i := strings.IndexAny(line, ";:")
	if i <= 0 {
		return "", nil, "", false
	}
	name = strings.ToUpper(line[:i])
	if line[i] == ':' {
		return name, nil, line[i+1:], true
	}
	params = map[string][]string{}
	pos := i + 1
	for {
		eq := strings.IndexByte(line[pos:], '=')
		if eq <= 0 {
			return "", nil, "", false
		}
		pname := strings.ToUpper(line[pos : pos+eq])
		pos += eq + 1
		var vals []string
		for {
			var v string
			if pos < len(line) && line[pos] == '"' {
				end := strings.IndexByte(line[pos+1:], '"')
				if end < 0 {
					return "", nil, "", false
				}
				v = line[pos+1 : pos+1+end]
				pos += end + 2
			} else {
				end := strings.IndexAny(line[pos:], ",;:")
				if end < 0 {
					return "", nil, "", false
				}
				v = line[pos : pos+end]
				pos += end
			}
			vals = append(vals, v)
			if pos >= len(line) {
				return "", nil, "", false
			}
			if line[pos] == ',' {
				pos++
				continue
			}
			break
		}
		params[pname] = append(params[pname], vals...)
		switch line[pos] {
		case ':':
			return name, params, line[pos+1:], true
		case ';':
			pos++
		default:
			return "", nil, "", false
		}
	}
}

// unescapeText decodes a TEXT value (\n, \N, \, \; \\).
func unescapeText(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i == len(s)-1 {
			b.WriteByte(c)
			continue
		}
		i++
		switch s[i] {
		case 'n', 'N':
			b.WriteByte('\n')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
