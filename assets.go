package main

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"hash/fnv"
	"html/template"
	"io/fs"
	"mime"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Everything the page needs ships inside the binary: no CDN, works offline.
//
//go:embed *.html static
var files embed.FS

var pages = template.Must(template.New("").Funcs(template.FuncMap{"asset": asset, "dict": func(i int, w widget) map[string]any { return map[string]any{"I": i, "W": w} }}).ParseFS(files, "*.html"))

// asset returns a static file's URL with a content hash, so upgrades are never
// stuck behind a cached copy.
func asset(name string) string {
	b, err := files.ReadFile("static/" + name)
	if err != nil {
		return "/static/" + name
	}
	sum := sha256.Sum256(b)
	return "/static/" + name + "?v=" + hex.EncodeToString(sum[:4])
}

func staticHandler() http.Handler {
	mime.AddExtensionType(".webmanifest", "application/manifest+json")
	mime.AddExtensionType(".woff2", "font/woff2")
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	serve := http.StripPrefix("/static/", http.FileServerFS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// An SVG opened directly must not be able to run anything.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		serve.ServeHTTP(w, r)
	})
}

// brands tints each card with the app's own colour.
var brands = map[string]string{
	"jellyfin": "#8b6cf0", "audiobookshelf": "#d8a25e", "immich": "#4c8dff", "nextcloud": "#0098e0",
	"open-webui": "#9aa4b2", "jellyseerr": "#8b5cf6", "seerr": "#6d7cff", "wizarr": "#fe4155",
	"sonarr": "#35c5f4", "radarr": "#ffc230", "chaptarr": "#c9793f", "readarr": "#d4524a",
	"prowlarr": "#e66000", "qbittorrent": "#4a8fe0", "ollama": "#a3a3a3", "flaresolverr": "#f58025",
	"cloudflare": "#f38020", "docker": "#2496ed",
}

// look is how a service is drawn: its logo, or an initial, and a colour.
type look struct {
	App           string // slug the browser code matches on
	Icon, Initial string
	Brand         template.CSS
}

func slug(name string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), "-")
}

// iconURL finds a bundled logo by slug, or returns "".
func iconURL(name string) string {
	for _, ext := range []string{".svg", ".png"} {
		if _, err := fs.Stat(files, "static/icons/"+name+ext); err == nil {
			return asset("icons/" + name + ext)
		}
	}
	return ""
}

// lookFor uses the service's "icon" (a bundled name or an image URL), else its
// name. Unknown apps get their initial on a colour derived from the name.
func lookFor(s Service) look {
	key := s.Icon
	if key == "" {
		key = s.Name
	}
	var l look
	if strings.HasPrefix(key, "https://") || strings.HasPrefix(key, "http://") {
		l.Icon, key = key, s.Name
	} else {
		key = slug(key)
		l.Icon = iconURL(key)
	}
	first, _ := utf8.DecodeRuneInString(s.Name)
	if first != utf8.RuneError {
		l.Initial = string(unicode.ToUpper(first))
	}
	color, ok := brands[key]
	if !ok {
		h := fnv.New32a()
		h.Write([]byte(key))
		palette := []string{"#a78bfa", "#38bdf8", "#34d399", "#f472b6", "#fbbf24", "#fb7185"}
		color = palette[h.Sum32()%uint32(len(palette))]
	}
	l.Brand = template.CSS(color) // only ever one of the constants above
	l.App = key
	return l
}

// groupIcon picks a symbol for the common group names.
func groupIcon(name string) string {
	switch s := slug(name); s {
	case "media", "files", "ai", "requests", "downloads":
		return s
	}
	return "box"
}
