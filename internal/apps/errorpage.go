package apps

import (
	"html/template"
	"net/http"
	"strconv"
	"strings"
)

// errorPage is the self-contained page shown when an app cannot be
// reached or a sign-in link fails. It loads nothing from outside.
var errorPage = template.Must(template.New("error").Parse(`<!doctype html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;font-family:system-ui,sans-serif;background:#f4f4f5;color:#18181b}
main{max-width:28rem;padding:1.5rem;text-align:center}
h1{font-size:1.25rem;margin:0 0 .5rem}
p{margin:0;color:#52525b}
a{display:inline-block;margin-top:1rem;color:inherit}
@media (prefers-color-scheme:dark){body{background:#18181b;color:#f4f4f5}p{color:#a1a1aa}}
</style>
</head>
<body><main><h1>{{.Title}}</h1><p>{{.Text}}</p>{{if .Link}}<a href="{{.Link}}" target="_top">{{.LinkText}}</a>{{end}}</main></body>
</html>
`))

type errorText struct{ Lang, Title, Text, LinkText string }

var unreachableText = map[string]errorText{
	"de": {"de", "App nicht erreichbar", "Die App antwortet gerade nicht. Bitte versuche es später erneut.", ""},
	"en": {"en", "App unreachable", "The app is not responding right now. Please try again later.", ""},
}

var invalidLinkText = map[string]errorText{
	"de": {"de", "Link abgelaufen oder ungültig", "Der Anmeldelink für diese App gilt nicht mehr. Öffne die App erneut über die Plattform.", "App erneut öffnen"},
	"en": {"en", "Link expired or invalid", "The sign-in link for this app is no longer valid. Open the app again from the platform.", "Open the app again"},
}

type errorPageData struct {
	errorText
	Link string
}

// preferredLang picks "en" when Accept-Language rates English above German
// and "de" otherwise.
func preferredLang(acceptLanguage string) string {
	best := map[string]float64{"de": -1, "en": -1}
	for _, part := range strings.Split(acceptLanguage, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
		if _, known := best[primary]; !known {
			continue
		}
		q := 1.0
		for _, p := range strings.Split(params, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
			if ok && strings.EqualFold(k, "q") {
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = f
				}
			}
		}
		if q > best[primary] {
			best[primary] = q
		}
	}
	if best["en"] > 0 && best["en"] > best["de"] {
		return "en"
	}
	return "de"
}

// writeUnreachable answers with 502 and the error page. platform is the
// origin allowed to frame it, so the page shows inside the app frame.
func writeUnreachable(w http.ResponseWriter, r *http.Request, platform string) {
	writeErrorPage(w, r, http.StatusBadGateway, unreachableText, platform, "")
}

// writeInvalidLink answers with 400 when a sign-in ticket cannot be
// redeemed, linking to the app's page on the platform (link).
func writeInvalidLink(w http.ResponseWriter, r *http.Request, platform, link string) {
	writeErrorPage(w, r, http.StatusBadRequest, invalidLinkText, platform, link)
}

func writeErrorPage(w http.ResponseWriter, r *http.Request, status int, texts map[string]errorText, platform, link string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Vary", "Accept-Language")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors "+frameAncestor(platform))
	w.WriteHeader(status)
	_ = errorPage.Execute(w, errorPageData{texts[preferredLang(r.Header.Get("Accept-Language"))], link})
}
