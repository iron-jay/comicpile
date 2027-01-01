package main

// CBR (RAR) support. Unlike zip, RAR has no cheap random access (solid archives
// must be decoded front to back), so a book is extracted once into a disk cache
// on first read and pages are served from there. Covers take one streaming pass
// and keep only the cover image, so browsing a folder never extracts whole books.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nwaples/rardecode/v2"
)

var (
	cacheDir   string
	cacheBooks int // max extracted books kept on disk

	extractMu sync.Mutex
	inflight  = map[string]*sync.WaitGroup{} // cache key -> extraction in progress
	inflightE = map[string]error{}
)

const maxPageBytes = 256 << 20 // refuse absurd single entries (zip-bomb style)

func initCache(dir string, books int) {
	cacheDir, cacheBooks = dir, books
	for _, sub := range []string{"books", "covers"} {
		if err := os.MkdirAll(filepath.Join(cacheDir, sub), 0o755); err != nil {
			log.Fatalf("data folder %s must be writable by user %d:%d: %v", cacheDir, os.Getuid(), os.Getgid(), err)
		}
	}
	// Leftovers from an interrupted extraction.
	if tmp, _ := filepath.Glob(filepath.Join(cacheDir, "books", "*.tmp*")); len(tmp) > 0 {
		for _, t := range tmp {
			os.RemoveAll(t)
		}
	}
}

// cacheKey identifies one version of one archive.
func cacheKey(p string) (string, error) {
	st, err := root.Stat(p)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d", p, st.Size(), st.ModTime().UnixNano())))
	return hex.EncodeToString(h[:12]), nil
}

func openRar(p string) (*rardecode.ReadCloser, error) {
	// FileSystem keeps every open (including multi-volume parts) inside the library root.
	return rardecode.OpenReader(p, rardecode.FileSystem(root.FS()), rardecode.MaxReadFileSize(maxPageBytes))
}

func usableEntry(name string) bool {
	base := path.Base(name)
	return isImage(base) && !strings.HasPrefix(base, ".") && !strings.Contains(name, "__MACOSX")
}

// ---------- full extraction (reading) ----------

type cbrManifest struct {
	Pages []string `json:"pages"` // file names inside the book's cache dir, in reading order
}

// cbrBook returns the cache dir and ordered page files, extracting if needed.
func cbrBook(p string) (string, []string, error) {
	key, err := cacheKey(p)
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Join(cacheDir, "books", key)

	for {
		if pages, err := readManifest(dir); err == nil {
			now := time.Now()
			os.Chtimes(dir, now, now) // mark as recently used for eviction
			return dir, pages, nil
		}
		extractMu.Lock()
		if wg, busy := inflight[key]; busy {
			extractMu.Unlock()
			wg.Wait()
			extractMu.Lock()
			err := inflightE[key]
			extractMu.Unlock()
			if err != nil {
				return "", nil, err
			}
			continue // the other request finished; read its manifest
		}
		wg := &sync.WaitGroup{}
		wg.Add(1)
		inflight[key] = wg
		extractMu.Unlock()

		t := time.Now()
		err := extractCBR(p, dir)
		if err == nil {
			log.Printf("extracted %s in %s", p, time.Since(t).Round(time.Millisecond))
			go evictBooks()
		}

		extractMu.Lock()
		delete(inflight, key)
		inflightE[key] = err
		extractMu.Unlock()
		wg.Done()
		go func() { // forget the result shortly after waiters have seen it
			time.Sleep(time.Minute)
			extractMu.Lock()
			delete(inflightE, key)
			extractMu.Unlock()
		}()
		if err != nil {
			return "", nil, err
		}
	}
}

func readManifest(dir string) ([]string, error) {
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var m cbrManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m.Pages, nil
}

func extractCBR(p, dir string) error {
	rc, err := openRar(p)
	if err != nil {
		return fmt.Errorf("open cbr: %w", err)
	}
	defer rc.Close()

	tmp, err := os.MkdirTemp(filepath.Dir(dir), filepath.Base(dir)+".tmp")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) // no-op after a successful rename

	type pg struct{ src, file string }
	var pages []pg
	for i := 0; ; i++ {
		h, err := rc.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read cbr: %w", err)
		}
		if h.IsDir || !usableEntry(h.Name) {
			continue
		}
		file := fmt.Sprintf("%05d%s", i, strings.ToLower(path.Ext(h.Name)))
		if err := writeFile(filepath.Join(tmp, file), rc); err != nil {
			return err
		}
		pages = append(pages, pg{src: h.Name, file: file})
	}
	sort.Slice(pages, func(i, j int) bool { return natLess(pages[i].src, pages[j].src) })

	m := cbrManifest{Pages: make([]string, len(pages))}
	for i, x := range pages {
		m.Pages[i] = x.file
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), b, 0o644); err != nil {
		return err
	}
	os.RemoveAll(dir) // a stale partial from a crash, if any
	return os.Rename(tmp, dir)
}

func writeFile(name string, r io.Reader) error {
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(r, maxPageBytes))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// evictBooks keeps only the most recently used cacheBooks extractions.
func evictBooks() {
	ents, err := os.ReadDir(filepath.Join(cacheDir, "books"))
	if err != nil {
		return
	}
	type d struct {
		name string
		t    time.Time
	}
	var ds []d
	for _, e := range ents {
		if !e.IsDir() || strings.Contains(e.Name(), ".tmp") {
			continue
		}
		if info, err := e.Info(); err == nil {
			ds = append(ds, d{e.Name(), info.ModTime()})
		}
	}
	if len(ds) <= cacheBooks {
		return
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i].t.After(ds[j].t) })
	for _, x := range ds[cacheBooks:] {
		os.RemoveAll(filepath.Join(cacheDir, "books", x.name))
	}
}

// ---------- covers ----------

var coverMu sync.Map // key -> *sync.Mutex, so one cover is only built once at a time

// cbrCover returns the path of a cached cover image, building it if needed.
func cbrCover(p string) (string, error) {
	key, err := cacheKey(p)
	if err != nil {
		return "", err
	}
	// If the whole book is already extracted, use its first page.
	if pages, err := readManifest(filepath.Join(cacheDir, "books", key)); err == nil && len(pages) > 0 {
		return filepath.Join(cacheDir, "books", key, pages[0]), nil
	}
	if hit := findCover(key); hit != "" {
		return hit, nil
	}

	m, _ := coverMu.LoadOrStore(key, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	if hit := findCover(key); hit != "" {
		return hit, nil
	}

	rc, err := openRar(p)
	if err != nil {
		return "", err
	}
	defer rc.Close()

	// One pass: keep whichever image sorts first. Covers are almost always
	// first in archive order, so this usually reads just one image.
	best, bestName := []byte(nil), ""
	for {
		h, err := rc.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		if h.IsDir || !usableEntry(h.Name) {
			continue
		}
		if best == nil || natLess(h.Name, bestName) {
			b, err := io.ReadAll(io.LimitReader(rc, maxPageBytes))
			if err != nil {
				return "", err
			}
			best, bestName = b, h.Name
		}
	}
	if best == nil {
		return "", os.ErrNotExist
	}
	out := filepath.Join(cacheDir, "covers", key+strings.ToLower(path.Ext(bestName)))
	tmp := out + ".tmp"
	if err := os.WriteFile(tmp, best, 0o644); err != nil {
		return "", err
	}
	return out, os.Rename(tmp, out)
}

func findCover(key string) string {
	hits, _ := filepath.Glob(filepath.Join(cacheDir, "covers", key+".*"))
	for _, h := range hits {
		if !strings.HasSuffix(h, ".tmp") {
			return h
		}
	}
	return ""
}
