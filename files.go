package main

// A read-only file browser over the folders listed in the config ("files").
// Nothing outside those folders can be reached: every path goes through os.Root,
// which refuses ".." and symlinks that lead out, even if they change mid-request.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type fileRoot struct {
	Name     string `json:"name"`
	Path     string `json:"-"`
	Writable bool   `json:"writable,omitempty"`
}

// fileRoots names each folder by its last element, and numbers repeats.
func fileRoots(cfg Config) []fileRoot {
	var out []fileRoot
	seen := map[string]int{}
	for _, p := range cfg.Files {
		name := filepath.Base(filepath.Clean(p))
		if name == "/" || name == "." {
			name = "Server"
		}
		seen[name]++
		if n := seen[name]; n > 1 {
			name = fmt.Sprintf("%s %d", name, n)
		}
		out = append(out, fileRoot{name, p, slices.Contains(cfg.FilesWritable, p)})
	}
	return out
}

// kindOf says how a file is shown, from its extension alone.
func kindOf(name string) string {
	switch strings.ToLower(strings.TrimPrefix(path.Ext(name), ".")) {
	case "jpg", "jpeg", "png", "gif", "webp", "avif", "bmp", "svg":
		return "image"
	case "mp4", "m4v", "webm", "mov", "ogv":
		return "video"
	case "mp3", "m4a", "m4b", "aac", "flac", "ogg", "oga", "opus", "wav":
		return "audio"
	case "pdf":
		return "pdf"
	case "txt", "log", "md", "json", "yml", "yaml", "toml", "ini", "conf", "cfg", "env", "csv", "tsv", "xml", "sh", "py", "js", "ts", "go", "rs", "c", "h", "css", "html", "sql", "service", "nfo", "srt", "vtt":
		return "text"
	}
	return "other"
}

// contentType is what a file is served as. Anything a browser could run (HTML,
// SVG scripts) is either plain text or kept in a sandbox.
func contentType(name, kind string) string {
	switch kind {
	case "text":
		return "text/plain; charset=utf-8"
	case "pdf":
		return "application/pdf"
	case "image", "video", "audio":
		if t := mime.TypeByExtension(strings.ToLower(path.Ext(name))); t != "" {
			return t
		}
	}
	return "application/octet-stream"
}

type FileEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir,omitempty"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"` // seconds since epoch
	Kind string `json:"kind"`
}

type FileList struct {
	Roots     []fileRoot  `json:"roots"`
	Root      int         `json:"root"`
	Path      string      `json:"path"`
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated,omitempty"`
}

const maxEntries = 5000

// opened is a folder or file inside one of the roots.
type opened struct {
	root *os.Root
	rel  string
	idx  int
}

func (o opened) Close() { o.root.Close() }

// open finds ?root=N&path=sub/dir. On failure it has already answered.
func openFile(w http.ResponseWriter, r *http.Request, cfg Config) (opened, bool) {
	roots := fileRoots(cfg)
	idx, err := strconv.Atoi(r.URL.Query().Get("root"))
	if err != nil || idx < 0 || idx >= len(roots) {
		problem(w, http.StatusBadRequest, "Unknown folder.")
		return opened{}, false
	}
	rel := strings.Trim(r.URL.Query().Get("path"), "/")
	if rel == "" {
		rel = "."
	}
	if !fs.ValidPath(rel) || strings.ContainsRune(rel, 0) {
		problem(w, http.StatusBadRequest, "That path is not allowed.")
		return opened{}, false
	}
	root, err := os.OpenRoot(roots[idx].Path)
	if err != nil {
		fileProblem(w, roots[idx].Name, err)
		return opened{}, false
	}
	return opened{root, rel, idx}, true
}

func fileProblem(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, fs.ErrPermission):
		log.Printf("files: %s: %v", what, err)
		problem(w, http.StatusForbidden, "Glance is not allowed to read this. Give the homelab-screen user read access to the folder (see SETUP.md).")
	case errors.Is(err, fs.ErrNotExist):
		problem(w, http.StatusNotFound, "That is not there any more.")
	default: // includes a symlink that leads out of the folder
		log.Printf("files: %s: %v", what, err)
		problem(w, http.StatusNotFound, "That cannot be opened.")
	}
}

func filesList(w http.ResponseWriter, r *http.Request, cfg Config) {
	o, ok := openFile(w, r, cfg)
	if !ok {
		return
	}
	defer o.Close()
	dir, err := o.root.Open(o.rel)
	if err != nil {
		fileProblem(w, o.rel, err)
		return
	}
	defer dir.Close()
	if st, err := dir.Stat(); err != nil || !st.IsDir() {
		problem(w, http.StatusBadRequest, "That is a file, not a folder.")
		return
	}
	items, err := dir.ReadDir(-1)
	if err != nil {
		fileProblem(w, o.rel, err)
		return
	}
	showHidden := r.URL.Query().Get("hidden") == "1"
	out := FileList{Roots: fileRoots(cfg), Root: o.idx, Path: strings.TrimPrefix(o.rel, "."), Entries: []FileEntry{}}
	for _, it := range items {
		name := it.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		info, err := it.Info()
		if err != nil {
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			// Followed only if the target is inside the folder; otherwise left out.
			if info, err = o.root.Stat(path.Join(o.rel, name)); err != nil {
				continue
			}
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			continue // sockets, devices and the like
		}
		e := FileEntry{Name: name, Dir: info.IsDir(), Mod: info.ModTime().Unix(), Kind: "dir"}
		if !e.Dir {
			e.Size, e.Kind = info.Size(), kindOf(name)
		}
		out.Entries = append(out.Entries, e)
		if len(out.Entries) >= maxEntries {
			out.Truncated = true
			break
		}
	}
	slices.SortFunc(out.Entries, func(a, b FileEntry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	jsonOut(w, http.StatusOK, out)
}

// filesRaw sends one file, with Range so video and audio can seek.
func filesRaw(w http.ResponseWriter, r *http.Request, cfg Config) {
	o, ok := openFile(w, r, cfg)
	if !ok {
		return
	}
	defer o.Close()
	f, err := o.root.Open(o.rel)
	if err != nil {
		fileProblem(w, o.rel, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		problem(w, http.StatusBadRequest, "That is a folder, not a file.")
		return
	}
	name := path.Base(o.rel)
	kind := kindOf(name)
	h := w.Header()
	h.Set("Content-Type", contentType(name, kind))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-cache")
	if kind != "pdf" { // Chrome's PDF viewer does not run inside a sandbox
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src 'self'")
	}
	inline := kind != "other" && r.URL.Query().Get("download") != "1"
	if inline {
		h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
	} else {
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	http.ServeContent(w, r, name, st.ModTime(), f)
}

const textLimit = 256 << 10

// filesText is the start of a text file, for the preview.
func filesText(w http.ResponseWriter, r *http.Request, cfg Config) {
	o, ok := openFile(w, r, cfg)
	if !ok {
		return
	}
	defer o.Close()
	f, err := o.root.Open(o.rel)
	if err != nil {
		fileProblem(w, o.rel, err)
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.IsDir() {
		problem(w, http.StatusBadRequest, "That is a folder, not a file.")
		return
	}
	b, err := io.ReadAll(io.LimitReader(f, textLimit+1))
	if err != nil {
		fileProblem(w, o.rel, err)
		return
	}
	if slices.Contains(b[:min(len(b), 8192)], 0) {
		problem(w, http.StatusUnsupportedMediaType, "That is not a text file.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	if len(b) > textLimit {
		b = b[:textLimit]
		h.Set("X-Truncated", "1")
	}
	w.Write([]byte(strings.ToValidUTF8(string(b), "?")))
}

// ---------- Who may browse ----------

// files lets a paired device through, as for logs: file names and contents can be
// private. Away from home the usual away rules apply.
func (g *gate) files(next func(http.ResponseWriter, *http.Request, Config)) http.HandlerFunc {
	return g.filesAt(canAct, next)
}

func (g *gate) filesAt(need level, next func(http.ResponseWriter, *http.Request, Config)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(g.config)
		if err != nil {
			log.Print(err)
			http.Error(w, "config error", http.StatusInternalServerError)
			return
		}
		if len(cfg.Files) == 0 {
			http.NotFound(w, r)
			return
		}
		v := g.keys.judge(r, cfg, g.homeList(), need)
		w.Header().Set("Cache-Control", "no-store")
		if !v.ok() {
			if v.need == "pair" {
				v.message = "Pair this device to browse files."
			}
			refuse(w, v)
			return
		}
		next(w, r.WithContext(r.Context()), cfg)
	}
}

func fileRoutes(mux *http.ServeMux, g *gate) {
	mux.Handle("GET /api/files", g.files(filesList))
	mux.Handle("GET /api/files/raw", g.files(filesRaw))
	mux.Handle("GET /api/files/text", g.files(filesText))
	// Changes need the same standing as restarting a container.
	mux.Handle("PUT /api/files/upload", g.filesAt(canRisk, filesUpload))
	mux.Handle("POST /api/files/mkdir", g.filesAt(canRisk, filesMkdir))
	mux.Handle("POST /api/files/rename", g.filesAt(canRisk, filesRename))
	mux.Handle("DELETE /api/files", g.filesAt(canRisk, filesDelete))
}
