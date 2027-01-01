package main

// Reading progress, stored on the server so it follows you between devices.
// There are no accounts: everyone who uses the site shares one position per book.
// Kept in memory and written to <state>/progress.json at most every couple of seconds.

import (
	"encoding/json"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type progress struct {
	Page    int   `json:"page"`  // zero-based
	Total   int   `json:"total"` // page count when last read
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
