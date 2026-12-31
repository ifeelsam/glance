package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileNames(t *testing.T) {
	got := fileRoots(Config{Files: []string{"/srv/media", "/mnt/media", "/"}})
	if got[0].Name != "media" || got[1].Name != "media 2" || got[2].Name != "Server" {
		t.Fatalf("%+v", got)
	}
	for name, want := range map[string]string{"a.JPG": "image", "b.mkv": "other", "c.mp4": "video", "d.flac": "audio", "e.pdf": "pdf", "f.yml": "text", "g": "other", "h.html": "text"} {
		if kindOf(name) != want {
			t.Errorf("kindOf(%q) = %s, want %s", name, kindOf(name), want)
		}
	}
	// Nothing a browser could run is ever served as itself.
	if ct := contentType("x.html", "text"); !strings.HasPrefix(ct, "text/plain") {
		t.Error("html must be served as plain text:", ct)
	}
	if ct := contentType("x.svg", "image"); !strings.HasPrefix(ct, "image/svg") {
		t.Error(ct) // an <img> may show it; the sandbox header covers opening it directly
	}
}

func TestFiles(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "media"), filepath.Join(base, "private")
	write := func(p, body string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "notes.txt"), "hello files")
	write(filepath.Join(root, "page.html"), "<script>alert(1)</script>")
	write(filepath.Join(root, "sub", "deep.png"), "png bytes")
	write(filepath.Join(root, ".secret"), "dot")
	write(filepath.Join(root, "bin.dat"), "a\x00b")
	write(filepath.Join(outside, "passwords.txt"), "hunter2")
	os.Symlink("sub", filepath.Join(root, "inside"))                              // stays in
	os.Symlink(outside, filepath.Join(root, "escape"))                            // folder out
	os.Symlink(filepath.Join(outside, "passwords.txt"), filepath.Join(root, "p")) // file out
	os.Symlink("../private", filepath.Join(root, "sub", "up"))

	config := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(config, []byte(`{"title":"t","files":["`+root+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	g := testGate(t, config)
	mux := http.NewServeMux()
	fileRoutes(mux, g)
	cookie := pairForTest(g.keys, "Laptop")
	do := func(target, with string, headers ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://192.168.1.38:7070"+target, nil)
		r.RemoteAddr = "192.168.1.20:5000"
		if with != "" {
			r.AddCookie(&http.Cookie{Name: "glance-device", Value: with})
		}
		for i := 0; i+1 < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	// Who may look
	if w := do("/api/files?root=0", ""); w.Code != 401 || !strings.Contains(w.Body.String(), "Pair this device to browse files") {
		t.Fatalf("unpaired: %d %s", w.Code, w.Body)
	}
	if w := do("/api/files?root=0", cookie, "CF-Connecting-IP", "203.0.113.7"); w.Code == 200 {
		t.Fatal("away from home needs the away rules")
	}

	// The listing: folders first, no dot files, and nothing that leads out.
	w := do("/api/files?root=0", cookie)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	body := w.Body.String()
	for _, name := range []string{"notes.txt", "sub", "inside", "bin.dat"} {
		if !strings.Contains(body, `"name":"`+name+`"`) {
			t.Errorf("%s should be listed: %s", name, body)
		}
	}
	for _, name := range []string{".secret", "escape", `"p"`, "passwords"} {
		if strings.Contains(body, name) {
			t.Errorf("%s must not be listed: %s", name, body)
		}
	}
	if !strings.Contains(do("/api/files?root=0&hidden=1", cookie).Body.String(), ".secret") {
		t.Error("hidden=1 shows dot files")
	}
	if !strings.Contains(do("/api/files?root=0&path=inside", cookie).Body.String(), "deep.png") {
		t.Error("a link that stays inside the folder is followed")
	}

	// Files
	if w := do("/api/files/raw?root=0&path=notes.txt", cookie); w.Code != 200 || w.Body.String() != "hello files" ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline") {
		t.Fatalf("raw: %d %q %v", w.Code, w.Body, w.Header())
	}
	if w := do("/api/files/raw?root=0&path=notes.txt", cookie, "Range", "bytes=0-4"); w.Code != 206 || w.Body.String() != "hello" {
		t.Errorf("range: %d %q", w.Code, w.Body)
	}
	if w := do("/api/files/raw?root=0&path=page.html", cookie); !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("html must not be served as html: %v", w.Header())
	}
	if w := do("/api/files/raw?root=0&path=notes.txt&download=1", cookie); !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Error("download=1 must download")
	}
	if w := do("/api/files/raw?root=0&path=bin.dat", cookie); !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Error("unknown types download")
	}
	if w := do("/api/files/text?root=0&path=bin.dat", cookie); w.Code != http.StatusUnsupportedMediaType {
		t.Error("binary files are not previewed as text:", w.Code)
	}

	// Nothing outside the folder, however it is asked for.
	for _, target := range []string{
		"/api/files/raw?root=0&path=../private/passwords.txt",
		"/api/files/raw?root=0&path=escape/passwords.txt",
		"/api/files/raw?root=0&path=p",
		"/api/files/raw?root=0&path=sub/up/passwords.txt",
		"/api/files/raw?root=0&path=%2Fetc%2Fpasswd",
		"/api/files/raw?root=0&path=..%2Fprivate%2Fpasswords.txt",
		"/api/files/raw?root=0&path=sub/../../private/passwords.txt",
		"/api/files/text?root=0&path=escape/passwords.txt",
		"/api/files?root=0&path=escape",
		"/api/files?root=0&path=..",
		"/api/files?root=5&path=notes.txt",
		"/api/files?root=-1",
	} {
		w := do(target, cookie)
		if w.Code == 200 || strings.Contains(w.Body.String(), "hunter2") {
			t.Errorf("%s: %d %q", target, w.Code, w.Body)
		}
	}
	if w := do("/api/files/raw?root=0&path=sub", cookie); w.Code != 400 {
		t.Error("a folder is not a file:", w.Code)
	}
	if w := do("/api/files?root=0&path=notes.txt", cookie); w.Code != 400 {
		t.Error("a file is not a folder:", w.Code)
	}
	if w := do("/api/files/raw?root=0&path=missing.txt", cookie); w.Code != 404 {
		t.Error(w.Code)
	}

	// Off until folders are listed.
	os.WriteFile(config, []byte(`{"title":"t"}`), 0o600)
	if w := do("/api/files?root=0", cookie); w.Code != 404 {
		t.Error("no folders configured:", w.Code)
	}
	// Relative paths are a config mistake.
	os.WriteFile(config, []byte(`{"title":"t","files":["media"]}`), 0o600)
	if _, err := loadConfig(config); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Error("a relative folder must be refused:", err)
	}
}

func TestFilesChange(t *testing.T) {
	base := t.TempDir()
	open, shut := filepath.Join(base, "inbox"), filepath.Join(base, "media")
	for _, d := range []string{open, shut} {
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "keep.txt"), []byte("keep"), 0o644)
	}
	os.Symlink(shut, filepath.Join(open, "escape"))
	config := filepath.Join(t.TempDir(), "config.json")
	conf := func(s string) {
		if err := os.WriteFile(config, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	conf(`{"title":"t","files":["` + open + `","` + shut + `"],"filesWritable":["` + open + `"]}`)
	g := testGate(t, config)
	mux := http.NewServeMux()
	fileRoutes(mux, g)
	cookie := pairForTest(g.keys, "Laptop")
	do := func(method, target, body, with string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://192.168.1.38:7070"+target, strings.NewReader(body))
		r.RemoteAddr = "192.168.1.20:5000"
		if with != "" {
			r.AddCookie(&http.Cookie{Name: "glance-device", Value: with})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	has := func(p string) bool { _, err := os.Lstat(filepath.Join(open, p)); return err == nil }
	want := func(w *httptest.ResponseRecorder, code int, what string) {
		t.Helper()
		if w.Code != code {
			t.Errorf("%s: %d %s", what, w.Code, w.Body)
		}
	}

	// Who may change, and where.
	want(do("PUT", "/api/files/upload?root=0&name=a.txt", "x", ""), 401, "unpaired")
	if has("a.txt") {
		t.Fatal("unpaired upload wrote a file")
	}
	want(do("PUT", "/api/files/upload?root=1&name=a.txt", "x", cookie), 403, "read-only folder")
	want(do("DELETE", "/api/files?root=1&path=keep.txt", "", cookie), 403, "read-only delete")
	if _, err := os.Stat(filepath.Join(shut, "keep.txt")); err != nil {
		t.Fatal("read-only folder was changed")
	}
	if !strings.Contains(do("GET", "/api/files?root=0", "", cookie).Body.String(), `"writable":true`) {
		t.Error("the listing should say which folders are writable")
	}

	// Upload, no overwrite, no odd names.
	want(do("PUT", "/api/files/upload?root=0&name=a.txt", "hello", cookie), 204, "upload")
	if b, _ := os.ReadFile(filepath.Join(open, "a.txt")); string(b) != "hello" {
		t.Errorf("uploaded %q", b)
	}
	want(do("PUT", "/api/files/upload?root=0&name=a.txt", "again", cookie), 409, "overwrite")
	for _, name := range []string{"", ".", "..", "x/y", `x\y`, ".glance-trash"} {
		want(do("PUT", "/api/files/upload?root=0&name="+url.QueryEscape(name), "x", cookie), 400, "name "+name)
	}
	want(do("PUT", "/api/files/upload?root=0&path=escape&name=evil.txt", "x", cookie), 404, "through a link out")
	if _, err := os.Stat(filepath.Join(shut, "evil.txt")); err == nil {
		t.Fatal("upload escaped the folder")
	}
	want(do("PUT", "/api/files/upload?root=0&path=..&name=evil.txt", "x", cookie), 400, "up a level")

	// Folders and renames.
	want(do("POST", "/api/files/mkdir?root=0&name=sub", "", cookie), 204, "mkdir")
	want(do("POST", "/api/files/mkdir?root=0&name=sub", "", cookie), 409, "mkdir twice")
	want(do("PUT", "/api/files/upload?root=0&path=sub&name=b.txt", "b", cookie), 204, "upload into folder")
	want(do("POST", "/api/files/rename?root=0&path=a.txt&to=c.txt", "", cookie), 204, "rename")
	if has("a.txt") || !has("c.txt") {
		t.Error("rename did not rename")
	}
	want(do("POST", "/api/files/rename?root=0&path=c.txt&to=keep.txt", "", cookie), 409, "rename onto another")
	want(do("POST", "/api/files/rename?root=0&path=c.txt&to=../out.txt", "", cookie), 400, "rename out of the folder")
	want(do("POST", "/api/files/rename?root=0&to=top", "", cookie), 400, "rename the folder itself")

	// Delete goes to the trash; from the trash it is final; the folder itself is safe.
	want(do("DELETE", "/api/files?root=0&path=sub", "", cookie), 204, "delete")
	if has("sub") {
		t.Fatal("sub is still there")
	}
	trash, _ := os.ReadDir(filepath.Join(open, trashDir))
	if len(trash) != 1 || !strings.HasSuffix(trash[0].Name(), "-sub") {
		t.Fatalf("trash: %v", trash)
	}
	if _, err := os.Stat(filepath.Join(open, trashDir, trash[0].Name(), "b.txt")); err != nil {
		t.Error("deleting a folder keeps what is in it, in the trash")
	}
	want(do("PUT", "/api/files/upload?root=0&path="+trashDir+"&name=x", "x", cookie), 400, "upload into the trash")
	want(do("POST", "/api/files/rename?root=0&path="+trashDir+"/"+trash[0].Name()+"&to=back", "", cookie), 400, "rename in the trash")
	want(do("DELETE", "/api/files?root=0&path="+trashDir+"/"+trash[0].Name(), "", cookie), 204, "empty the trash")
	if left, _ := os.ReadDir(filepath.Join(open, trashDir)); len(left) != 0 {
		t.Error("the trash should be empty:", left)
	}
	want(do("DELETE", "/api/files?root=0", "", cookie), 400, "delete the folder itself")
	want(do("DELETE", "/api/files?root=0&path="+trashDir, "", cookie), 400, "delete the trash itself")
	want(do("DELETE", "/api/files?root=0&path=escape", "", cookie), 204, "delete a link")
	if _, err := os.Stat(filepath.Join(shut, "keep.txt")); err != nil {
		t.Error("deleting a link must not touch what it points to")
	}
	want(do("DELETE", "/api/files?root=0&path=nothing", "", cookie), 404, "delete missing")

	// A writable folder must be a listed one.
	conf(`{"title":"t","files":["` + open + `"],"filesWritable":["` + shut + `"]}`)
	if _, err := loadConfig(config); err == nil || !strings.Contains(err.Error(), "filesWritable") {
		t.Error("filesWritable must be in files:", err)
	}
}
