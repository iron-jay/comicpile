package main

// Reading progress, stored on the server so it follows you between devices.
// There are no accounts: everyone who uses the site shares one position per book.
// Kept in memory and written to <state>/progress.json at most every couple of seconds.

import (
	"encoding/json"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type progress struct {
	Page    int   `json:"page"`           // zero-based
	Total   int   `json:"total"`          // page count when last read, 0 if never opened
	Read    bool  `json:"read,omitempty"` // marked as read by hand; cleared by reading it again
	Updated int64 `json:"updated"`
}

var prog = struct {
	sync.Mutex
	file  string
	m     map[string]progress // root-relative book path -> progress
	dirty bool
}{m: map[string]progress{}}

func initProgress(dir string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatalf("state dir %s: %v", dir, err)
	}
	prog.file = filepath.Join(dir, "progress.json")
	b, err := os.ReadFile(prog.file)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		log.Fatalf("read %s: %v", prog.file, err)
	default:
		if err := json.Unmarshal(b, &prog.m); err != nil {
			// Don't silently start over and then overwrite the user's history.
			log.Fatalf("%s is not valid JSON (%v); fix or remove it", prog.file, err)
		}
	}
	log.Printf("reading progress: %d books in %s", len(prog.m), prog.file)

	go func() {
		for range time.Tick(2 * time.Second) {
			saveProgress()
		}
	}()
}

func saveProgress() {
	prog.Lock()
	if !prog.dirty {
		prog.Unlock()
		return
	}
	b, err := json.MarshalIndent(prog.m, "", " ")
	prog.dirty = false
	prog.Unlock()
	if err != nil {
		log.Printf("progress: %v", err)
		return
	}
	tmp := prog.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err == nil {
		err = os.Rename(tmp, prog.file) // atomic: a crash never leaves a half-written file
	}
	if err != nil {
		log.Printf("progress: save failed: %v", err)
		prog.Lock()
		prog.dirty = true // try again next tick
		prog.Unlock()
	}
}

func getProgress(p string) (progress, bool) {
	prog.Lock()
	defer prog.Unlock()
	v, ok := prog.m[p]
	return v, ok
}

// percent is how far through a book is, for the bar on its cover (0 = not started).
func percent(p string) int {
	v, ok := getProgress(p)
	if v.Read {
		return 100
	}
	if !ok || v.Total <= 0 {
		return 0
	}
	return max(1, min(100, (v.Page+1)*100/v.Total))
}

// PUT /api/progress/<book>  {"page": n, "total": t}
func handleProgressPut(w http.ResponseWriter, r *http.Request) {
	p := clean(r.PathValue("p"))
	// Requiring JSON means another website can't quietly post here from your
	// browser without a CORS preflight, which this server never approves.
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	if kind(p) == "" {
		http.Error(w, "not a comic", http.StatusBadRequest)
		return
	}
	if st, err := root.Stat(p); err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	var in struct{ Page, Total int }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if in.Total < 1 || in.Total > 100000 || in.Page < 0 || in.Page >= in.Total {
		http.Error(w, "page out of range", http.StatusBadRequest)
		return
	}
	prog.Lock()
	prog.m[p] = progress{Page: in.Page, Total: in.Total, Updated: time.Now().Unix()}
	prog.dirty = true
	prog.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// PUT /api/read/<book or folder>  {"read": true|false}
// A folder covers every book inside it, subfolders included. Books are only marked,
// never opened, so this stays quick for big folders. Replies with {"count": books}.
func handleReadPut(w http.ResponseWriter, r *http.Request) {
	p := clean(r.PathValue("p"))
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" { // see handleProgressPut
		http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	var in struct{ Read *bool }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil || in.Read == nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	st, err := root.Stat(p)
	if err != nil {
		notFound(w, err)
		return
	}
	books := []string{p}
	if st.IsDir() {
		if books, err = booksUnder(p); err != nil {
			log.Printf("mark as read: %v", err)
			http.Error(w, "could not read the whole folder", http.StatusInternalServerError)
			return
		}
	} else if kind(p) == "" {
		http.Error(w, "not a comic", http.StatusBadRequest)
		return
	}
	now := time.Now().Unix()
	prog.Lock()
	for _, b := range books {
		if *in.Read {
			v := prog.m[b]
			v.Read, v.Updated = true, now
			prog.m[b] = v
		} else {
			delete(prog.m, b)
		}
		prog.dirty = true
	}
	prog.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]int{"count": len(books)})
}

// booksUnder lists every book in dir and its subfolders, skipping what browsing hides.
func booksUnder(dir string) ([]string, error) {
	var out []string
	err := fs.WalkDir(root.FS(), dir, func(p string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case p != dir && strings.HasPrefix(e.Name(), "."):
			if e.IsDir() {
				return fs.SkipDir
			}
		case !e.IsDir() && kind(p) != "":
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

// GET /api/folders/<folder>  {"<subfolder path>": percent, ...}
// How far through each folder directly inside this one is. The page asks for this after
// it has loaded, because listing a big library on slow disks can take a while.
func handleFolderProgress(w http.ResponseWriter, r *http.Request) {
	p := clean(r.PathValue("p"))
	ents, err := fs.ReadDir(root.FS(), p)
	if err != nil {
		notFound(w, err)
		return
	}
	out := map[string]int{}
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := path.Join(p, e.Name())
		books, err := cachedBooksUnder(dir)
		if err != nil {
			log.Printf("folder progress: %v", err)
			continue // no bar for this one, rather than a wrong one
		}
		out[dir] = folderPercent(books)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(out)
}

// folderPercent averages the books, each counting equally. It is 0 only when nothing
// has been started and 100 only when everything has been read.
func folderPercent(books []string) int {
	sum := 0
	for _, b := range books {
		sum += percent(b)
	}
	if sum == 0 {
		return 0
	}
	return max(1, sum/len(books))
}

type booksHit struct {
	books []string
	at    time.Time
}

var booksCache sync.Map // dir -> booksHit

// cachedBooksUnder remembers the file list as long as folder covers are. Progress is never cached.
func cachedBooksUnder(dir string) ([]string, error) {
	if v, ok := booksCache.Load(dir); ok && time.Since(v.(booksHit).at) < coverTTL {
		return v.(booksHit).books, nil
	}
	books, err := booksUnder(dir)
	if err == nil {
		booksCache.Store(dir, booksHit{books: books, at: time.Now()})
	}
	return books, err
}
