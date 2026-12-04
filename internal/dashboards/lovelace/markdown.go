package lovelace

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	// {% set items = state_attr('sensor.x', 'key') %}
	mdSet = regexp.MustCompile(`(?s)\{%-?\s*set\s+(\w+)\s*=\s*state_attr\(\s*['"]([^'"]+)['"]\s*,\s*['"]([^'"]+)['"]\s*\)`)
	// {% for item in state_attr('sensor.x', 'key')[:5] %} or {% for item in items[:5] %}
	mdFor   = regexp.MustCompile(`\{%-?\s*for\s+(\w+)\s+in\s+([^%]+?)\s*-?%\}`)
	mdAttr  = regexp.MustCompile(`state_attr\(\s*['"]([^'"]+)['"]\s*,\s*['"]([^'"]+)['"]\s*\)`)
	mdSlice = regexp.MustCompile(`\[\s*(?:0)?\s*:\s*(\d+)\s*\]`)
	mdTrunc = regexp.MustCompile(`(?:\[\s*:\s*(\d+)\s*\]|truncate\(\s*(\d+))`)
	mdMark  = regexp.MustCompile("(?m)^\\s*(#|>|[-*] |\\d+\\. )|\\*\\*|__|\\]\\(|\\|")
)

var newsFields = []struct {
	field string
	names []string
}{
	{"field_title", []string{"title", "titel", "headline", "name"}},
	{"field_link", []string{"link", "url"}},
	{"field_source", []string{"source", "quelle"}},
	{"field_age", []string{"age", "alter", "time", "published"}},
	{"field_category", []string{"category", "kategorie"}},
	{"field_important", []string{"important", "wichtig"}},
}

var staleRe = regexp.MustCompile(`(?i)(stale|veraltet|outdated|expired)`)

// markdown reads a markdown card: a loop over a list attribute of one
// entity becomes a news list, a plain text a text widget, a template
// whose entities cannot be read is impossible.
func (t *translator) markdown(cs *cardState, m map[string]any) []wOut {
	content := str(m, "content")
	if strings.TrimSpace(content) == "" {
		cs.fail(CodeBadConfig, "content")
		return nil
	}
	if w := t.newsList(cs, m, content); w != nil {
		return []wOut{*w}
	}
	if strings.Contains(content, "{{") || strings.Contains(content, "{%") {
		plain := strings.TrimSpace(tplBlock.ReplaceAllString(content, ""))
		if plain == "" {
			cs.fail(CodeTemplate, "")
			return nil
		}
		cs.replace(CodeTemplate, "")
		return []wOut{t.widget("text", map[string]any{"text": plain})}
	}
	if mdMark.MatchString(content) {
		cs.replace(CodeMarkdown, "")
	}
	return []wOut{t.widget("text", map[string]any{"text": strings.TrimSpace(content)})}
}

func (t *translator) newsList(cs *cardState, m map[string]any, content string) *wOut {
	type src struct{ ent, key string }
	vars := map[string]src{}
	for _, s := range mdSet.FindAllStringSubmatch(content, -1) {
		vars[s[1]] = src{s[2], s[3]}
	}
	var item string
	var source src
	var slice string
	for _, f := range mdFor.FindAllStringSubmatch(content, -1) {
		expr := strings.TrimSpace(f[2])
		if a := mdAttr.FindStringSubmatch(expr); a != nil {
			item, source, slice = f[1], src{a[1], a[2]}, expr
			break
		}
		name := strings.FieldsFunc(expr, func(r rune) bool { return r == '[' || r == ' ' || r == '|' })
		if len(name) > 0 {
			if s, ok := vars[name[0]]; ok {
				item, source, slice = f[1], s, expr
				break
			}
		}
	}
	if item == "" {
		return nil
	}
	cp, ok := t.r.Entity(source.ent)
	if !ok {
		cs.fail(CodeUnknownEntity, source.ent)
		return nil
	}
	cfg := map[string]any{"key": source.key, "name": strings.TrimSpace(str(m, "title"))}
	if s := mdSlice.FindStringSubmatch(slice); s != nil {
		if n, err := strconv.Atoi(s[1]); err == nil && n >= 1 {
			cfg["max_items"] = min(n, 50)
		}
	}
	// Fields the loop reads from each item.
	use := regexp.MustCompile(`\b` + regexp.QuoteMeta(item) + `(?:\.(\w+)|\[\s*['"](\w+)['"]\s*\])`)
	read := map[string]bool{}
	for _, u := range use.FindAllStringSubmatch(content, -1) {
		f := u[1]
		if f == "" {
			f = u[2]
		}
		read[strings.ToLower(f)] = true
		// truncate of the title: item.titel[:58] / item.titel | truncate(58)
	}
	for _, nf := range newsFields {
		for _, n := range nf.names {
			if read[n] {
				cfg[nf.field] = n
				break
			}
		}
	}
	if tr := regexp.MustCompile(`\b` + regexp.QuoteMeta(item) + `\.\w+\s*(?:\[\s*:\s*(\d+)\s*\]|\|\s*truncate\(\s*(\d+))`).FindStringSubmatch(content); tr != nil {
		v := tr[1]
		if v == "" {
			v = tr[2]
		}
		if n, err := strconv.Atoi(v); err == nil && n <= 300 {
			cfg["truncate"] = n
		}
	}
	for _, a := range mdAttr.FindAllStringSubmatch(content, -1) {
		if a[1] == source.ent && a[2] != source.key && staleRe.MatchString(a[2]) {
			cfg["stale_key"] = a[2]
			break
		}
	}
	cs.replace(CodeBestEffort, "news_list")
	w := t.capWidget("news_list", cp, cfg)
	return &w
}
