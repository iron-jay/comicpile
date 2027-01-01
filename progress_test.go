package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMarkRead(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"A/1.cbz", "A/Sub #2/2.pdf", "A/.hidden/3.cbz", "A/notes.txt", "B/4.cbr"} {
		f = filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if root, err = os.OpenRoot(dir); err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/read/{p...}", handleReadPut)
	mux.HandleFunc("PUT /api/progress/{p...}", handleProgressPut)
	put := func(url, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest("PUT", url, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("PUT %s: got %d, want %d", url, w.Code, want)
		}
		return strings.TrimSpace(w.Body.String())
	}
	pct := func(p string, want int) {
		t.Helper()
		if got := percent(p); got != want {
			t.Errorf("percent(%s) = %d, want %d", p, got, want)
		}
	}

	mux.HandleFunc("GET /api/folders/{p...}", handleFolderProgress)
	folders := func(url, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		if got := strings.TrimSpace(w.Body.String()); got != want {
			t.Errorf("GET %s = %s, want %s", url, got, want)
		}
	}

	folders("/api/folders/", `{"A":0,"B":0}`)
	put("/api/progress/A/1.cbz", `{"page":0,"total":100}`, 204)
	folders("/api/folders/", `{"A":1,"B":0}`) // started, so never rounds down to nothing
	put("/api/progress/A/1.cbz", `{"page":1,"total":10}`, 204)
	if got := put("/api/read/A/", `{"read":true}`, 200); got != `{"count":2}` {
		t.Errorf("folder: %s", got)
	}
	pct("A/1.cbz", 100)
	pct("A/Sub #2/2.pdf", 100)
	pct("A/.hidden/3.cbz", 0)
	pct("B/4.cbr", 0)

	put("/api/read/A/Sub%20%232/2.pdf", `{"read":false}`, 200)
	pct("A/Sub #2/2.pdf", 0)
	put("/api/progress/A/1.cbz", `{"page":0,"total":10}`, 204) // reading it again
	pct("A/1.cbz", 10)
	folders("/api/folders/", `{"A":5,"B":0}`)
	put("/api/read/A", `{"read":true}`, 200)
	folders("/api/folders/", `{"A":100,"B":0}`)
	folders("/api/folders/A/", `{"A/Sub #2":100}`)

	put("/api/read/A/notes.txt", `{"read":true}`, 400)
	put("/api/read/A", `{}`, 400)
	put("/api/read/missing", `{"read":true}`, 404)
}
