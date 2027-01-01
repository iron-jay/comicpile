package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNextBook(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{
		"Saga/Issue 1.cbz", "Saga/Issue 1.pdf", "Saga/Issue 2.cbz", "Saga/Issue 10.pdf",
		"Saga/.Issue 3.cbz", "Saga/Issue 4.txt", "Saga/Issue 5/Extra.cbz", "Top #1.cbz", "Top #2.cbr",
	} {
		full := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if root, err = os.OpenRoot(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })

	for p, want := range map[string]string{
		"Saga/Issue 1.cbz":  "Saga/Issue 2.cbz",
		"Saga/Issue 1.pdf":  "Saga/Issue 2.cbz",
		"Saga/Issue 2.cbz":  "Saga/Issue 10.pdf",
		"Saga/Issue 10.pdf": "",
		"Top #1.cbz":        "Top #2.cbr",
	} {
		got := ""
		if n := nextBook(p); n != nil {
			got = n.Path
		}
		if got != want {
			t.Errorf("nextBook(%q) = %q, want %q", p, got, want)
		}
	}
}
