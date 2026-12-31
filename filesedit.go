package main

// Changes to files: upload, new folder, rename, delete. Only in folders listed under
// "filesWritable", and only for a device that may do risky things. Deleting moves
// the item to ".glance-trash" at the top of the folder; deleting from there is final.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

const trashDir = ".glance-trash"

func inTrash(rel string) bool { return rel == trashDir || strings.HasPrefix(rel, trashDir+"/") }

// writable is openFile for changes: the folder must be one that allows them.
func writable(w http.ResponseWriter, r *http.Request, cfg Config) (opened, bool) {
	o, ok := openFile(w, r, cfg)
	if !ok {
		return o, false
	}
	if !fileRoots(cfg)[o.idx].Writable {
		o.Close()
		problem(w, http.StatusForbidden, "This folder is read only. List it under \"filesWritable\" in the config to change it.")
		return o, false
	}
	return o, true
}

func validName(n string) bool {
	return n != "" && n != "." && n != ".." && len(n) <= 255 && !strings.ContainsAny(n, "/\\\x00")
}

// target is the folder ?path plus the name ?name, checked. Nothing is made in the trash.
func (o opened) target(w http.ResponseWriter, name string) (string, bool) {
	if !validName(name) {
		problem(w, http.StatusBadRequest, "That name is not allowed.")
		return "", false
	}
	if rel := path.Join(o.rel, name); !inTrash(rel) {
		return rel, true
	}
	problem(w, http.StatusBadRequest, "That name is reserved.")
	return "", false
}

func changeProblem(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, fs.ErrExist):
		problem(w, http.StatusConflict, "Something with that name is already there.")
	case errors.Is(err, fs.ErrPermission):
		log.Printf("files: %s: %v", what, err)
		problem(w, http.StatusForbidden, "Glance is not allowed to change this. Give the homelab-screen user write access and add the folder to ReadWritePaths (see SETUP.md).")
	default:
		fileProblem(w, what, err)
	}
}

func filesUpload(w http.ResponseWriter, r *http.Request, cfg Config) {
	o, ok := writable(w, r, cfg)
	if !ok {
		return
	}
	defer o.Close()
	rel, ok := o.target(w, r.URL.Query().Get("name"))
	if !ok {
		return
	}
	f, err := o.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		changeProblem(w, rel, err)
		return
	}
	_, err = io.Copy(f, r.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil { // a half file is worse than none
		o.root.Remove(rel)
		log.Printf("files: upload %s: %v", rel, err)
		problem(w, http.StatusInternalServerError, "The upload did not finish, and nothing was kept. Check there is room on the disk.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func filesMkdir(w http.ResponseWriter, r *http.Request, cfg Config) {
	o, ok := writable(w, r, cfg)
	if !ok {
		return
	}
	defer o.Close()
	rel, ok := o.target(w, r.URL.Query().Get("name"))
	if !ok {
		return
	}
	if err := o.root.Mkdir(rel, 0o755); err != nil {
		changeProblem(w, rel, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// filesRename renames ?path to the name ?to, in the same folder.
func filesRename(w http.ResponseWriter, r *http.Request, cfg Config) {
	o, ok := writable(w, r, cfg)
	if !ok {
		return
	}
	defer o.Close()
	if o.rel == "." || inTrash(o.rel) {
		problem(w, http.StatusBadRequest, "That cannot be renamed.")
		return
	}
	name := r.URL.Query().Get("to")
	to := path.Join(path.Dir(o.rel), name)
	if !validName(name) || inTrash(to) {
		problem(w, http.StatusBadRequest, "That name is not allowed.")
		return
	}
	if _, err := o.root.Lstat(to); err == nil {
		problem(w, http.StatusConflict, "Something with that name is already there.")
		return
	}
	if err := o.root.Rename(o.rel, to); err != nil {
		changeProblem(w, o.rel, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func filesDelete(w http.ResponseWriter, r *http.Request, cfg Config) {
	o, ok := writable(w, r, cfg)
	if !ok {
		return
	}
	defer o.Close()
	if o.rel == "." || o.rel == trashDir {
		problem(w, http.StatusBadRequest, "That cannot be deleted.")
		return
	}
	if inTrash(o.rel) { // already in the trash: this one is final
		if err := o.root.RemoveAll(o.rel); err != nil {
			changeProblem(w, o.rel, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if _, err := o.root.Lstat(o.rel); err != nil {
		changeProblem(w, o.rel, err)
		return
	}
	if err := o.root.Mkdir(trashDir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		changeProblem(w, trashDir, err)
		return
	}
	// Time first, so the trash sorts by when things were deleted and names never clash.
	dest := path.Join(trashDir, fmt.Sprintf("%d-%s", time.Now().UnixMilli(), path.Base(o.rel)))
	if err := o.root.Rename(o.rel, dest); err != nil {
		changeProblem(w, o.rel, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
