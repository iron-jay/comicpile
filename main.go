// Comic Pile: a tiny comic reader. Point it at a folder; the website is that folder.
// No accounts, no database, no metadata. CBZ, CBR and PDF.
package main

import (
	"archive/zip"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"html/template"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

//go:embed web
var webFS embed.FS

var (
	root  *os.Root
	tmpl  *template.Template
	title string

	libraryNotice string // shown on an empty front page when the configured library was missing
)

// The Docker build sets these to /comics, /cache and 99:100. They aren't ENV lines in the
// image because Unraid's Apps tab turns those into form fields that invite a host path.
var (
	containerDir   string
	containerCache string
	containerUID   string
	containerGID   string
)

func main() {
	dir := flag.String("dir", envOr("DIR", cmp.Or(containerDir, "./comics")), "comics root folder")
	addr := flag.String("addr", envOr("ADDR", ":8080"), "listen address")
	flag.StringVar(&title, "title", envOr("TITLE", "Comic Pile"), "site title")
	cache := flag.String("cache", envOr("CACHE", cmp.Or(containerCache, filepath.Join(os.TempDir(), "comic-pile-cache"))), "cache folder for extracted CBR pages")
	books := flag.Int("cache-books", envInt("CACHE_BOOKS", 20), "how many extracted CBRs to keep on disk")
	state := flag.String("state", envOr("STATE", defaultStateDir()), "folder for reading progress (default: systemd StateDirectory, else the cache folder)")
	flag.Parse()
	if *state == "" {
		*state = *cache
	}
	dropRoot(*cache, *state)
	initCache(*cache, max(*books, 1))
	initProgress(*state)

	var err error
	root, err = os.OpenRoot(*dir)
	if errors.Is(err, fs.ErrNotExist) && containerDir != "" && *dir != containerDir {
		libraryNotice = "COMIC_PILE_DIR is set to " + *dir + ", which doesn't exist inside the container. Map that folder to " +
			containerDir + " instead, and remove COMIC_PILE_DIR."
		log.Print(libraryNotice, " Using ", containerDir, " for now.")
		*dir = containerDir
		root, err = os.OpenRoot(*dir)
	}
	if err != nil {
		log.Fatalf("open %s: %v", *dir, err)
	}
	if _, err := fs.ReadDir(root.FS(), "."); err != nil {
		log.Printf("can't list %s as user %d:%d: %v", *dir, os.Getuid(), os.Getgid(), err)
	}
	tmpl = template.Must(template.New("").Funcs(template.FuncMap{
		"esc": escPath,
	}).ParseFS(webFS, "web/*.html"))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/browse/", http.StatusFound)
	})
	mux.HandleFunc("GET /browse/{p...}", handleBrowse)
	mux.HandleFunc("GET /read/{p...}", handleRead)
	mux.HandleFunc("GET /pages/{p...}", handlePages)
	mux.HandleFunc("GET /page/{n}/{p...}", handlePage)
	mux.HandleFunc("GET /cover/{p...}", handleCover)
	mux.HandleFunc("GET /file/{p...}", handleFile)
	mux.HandleFunc("PUT /api/progress/{p...}", handleProgressPut)
	mux.HandleFunc("PUT /api/read/{p...}", handleReadPut)
	mux.HandleFunc("GET /api/folders/{p...}", handleFolderProgress)
	static, _ := fs.Sub(webFS, "web/static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

	srv := &http.Server{Addr: *addr, Handler: logRequests(mux)}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		log.Printf("comic-pile serving %s on %s", *dir, *addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	// On stop/restart: finish in-flight requests, then write progress out.
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdown)
	saveProgress()
	log.Print("stopped")
}

// systemd sets STATE_DIRECTORY when the unit has StateDirectory= (may be a colon list).
func defaultStateDir() string {
	return strings.Split(os.Getenv("STATE_DIRECTORY"), ":")[0]
}

// env reads COMIC_PILE_<k>, falling back to the SHELF_<k> name used before the rename.
func env(k string) string {
	if v := os.Getenv("COMIC_PILE_" + k); v != "" {
		return v
	}
	return os.Getenv("SHELF_" + k)
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(env(k)); err == nil {
		return n
	}
	return def
}

func envOr(k, def string) string {
	if v := env(k); v != "" {
		return v
	}
	return def
}

// ---------- paths ----------

// clean turns a URL path into a root-relative path ("." for the root).
// os.Root already refuses to escape the folder; this just normalises.
func clean(p string) string {
	p = path.Clean("/" + p)
	if p == "/" {
		return "."
	}
	return strings.TrimPrefix(p, "/")
}

func escPath(p string) string {
	if p == "." || p == "" {
		return ""
	}
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

func kind(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".cbz":
		return "cbz"
	case ".cbr":
		return "cbr"
	case ".pdf":
		return "pdf"
	}
	return ""
}

// isArchive: a comic made of image pages (as opposed to a PDF).
func isArchive(name string) bool { k := kind(name); return k == "cbz" || k == "cbr" }

// sniff reports the real container format, since .cbr files are often zips and
// vice versa. Falls back to the extension if the header is unrecognised.
func sniff(p string) string {
	f, err := root.Open(p)
	if err != nil {
		return kind(p)
	}
	defer f.Close()
	var b [7]byte
	n, _ := io.ReadFull(f, b[:])
	switch {
	case n >= 4 && string(b[:4]) == "PK\x03\x04":
		return "cbz"
	case n >= 7 && string(b[:7]) == "Rar!\x1a\x07\x00", n >= 7 && string(b[:6]) == "Rar!\x1a\x07":
		return "cbr"
	}
	return kind(p)
}

func isImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".bmp":
		return true
	}
	return false
}

// ---------- natural sort: "Issue 2" before "Issue 10" ----------

func natLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		ra, rb := rune(a[0]), rune(b[0])
		if unicode.IsDigit(ra) && unicode.IsDigit(rb) {
			na, ia := leadingDigits(a)
			nb, ib := leadingDigits(b)
			ta, tb := strings.TrimLeft(na, "0"), strings.TrimLeft(nb, "0")
			if len(ta) != len(tb) {
				return len(ta) < len(tb)
			}
			if ta != tb {
				return ta < tb
			}
			a, b = a[ia:], b[ib:]
			continue
		}
		if ra != rb {
			return ra < rb
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func leadingDigits(s string) (string, int) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i], i
}

// ---------- browse ----------

type crumb struct{ Name, Path string }

type entry struct {
	Name   string
	Path   string
	Kind   string // dir | cbz | pdf
	Cover  string // root-relative path of a CBZ to take a cover from, "" if none
	CoverV string // changes when the cover's file changes, so browsers don't show a stale one
	Pct    int    // reading progress, 0 = not started
}

func handleBrowse(w http.ResponseWriter, r *http.Request) {
	p := clean(r.PathValue("p"))
	ents, err := fs.ReadDir(root.FS(), p)
	if err != nil {
		notFound(w, err)
		return
	}
	var dirs, books []entry
	for _, e := range ents {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := path.Join(p, name)
		if p == "." {
			full = name
		}
		if e.IsDir() {
			dirs = append(dirs, entry{Name: name, Path: full, Kind: "dir", Cover: firstArchive(full, 3)})
		} else if k := kind(name); k != "" {
			en := entry{Name: strings.TrimSuffix(name, filepath.Ext(name)), Path: full, Kind: k, Pct: percent(full)}
			if k != "pdf" {
				en.Cover = full
			}
			books = append(books, en)
		}
	}
	for _, list := range [][]entry{dirs, books} {
		for i := range list {
			list[i].CoverV = fileVersion(list[i].Cover)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return natLess(dirs[i].Name, dirs[j].Name) })
	sort.Slice(books, func(i, j int) bool { return natLess(books[i].Name, books[j].Name) })

	render(w, "browse.html", map[string]any{
		"Title":  title,
		"Here":   here(p),
		"Crumbs": crumbs(p),
		"Up":     parent(p),
		"Dirs":   dirs,
		"Books":  books,
		"Empty":  len(dirs)+len(books) == 0,
		"Root":   p == ".",
		"Notice": libraryNotice,
	})
}

func here(p string) string {
	if p == "." {
		return title
	}
	return path.Base(p)
}

func parent(p string) string {
	if p == "." {
		return ""
	}
	d := path.Dir(p)
	if d == "." {
		return "/browse/"
	}
	return "/browse/" + escPath(d) + "/"
}

func crumbs(p string) []crumb {
	out := []crumb{{Name: title, Path: "/browse/"}}
	if p == "." {
		return out
	}
	acc := ""
	for _, s := range strings.Split(p, "/") {
		acc = path.Join(acc, s)
		out = append(out, crumb{Name: s, Path: "/browse/" + escPath(acc) + "/"})
	}
	return out
}

// fileVersion is a short tag from size+mtime, used as a cache-buster in cover URLs.
func fileVersion(p string) string {
	if p == "" {
		return ""
	}
	st, err := root.Stat(p)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(st.ModTime().Unix(), 36) + "-" + strconv.FormatInt(st.Size(), 36)
}

// firstArchive finds a CBZ/CBR inside dir (breadth-first-ish, limited depth) to use as a folder cover.
// Results are cached briefly so a big library isn't re-walked on every page view, but short
// enough that new folders and newly added comics get their covers within a minute.
type coverHit struct {
	path string
	at   time.Time
}

var coverCache sync.Map // dir -> coverHit

const coverTTL = time.Minute

func firstArchive(dir string, depth int) string {
	if v, ok := coverCache.Load(dir); ok && time.Since(v.(coverHit).at) < coverTTL {
		return v.(coverHit).path
	}
	found := ""
	ents, err := fs.ReadDir(root.FS(), dir)
	if err == nil {
		names := make([]string, 0, len(ents))
		for _, e := range ents {
			names = append(names, e.Name())
		}
		sort.Slice(names, func(i, j int) bool { return natLess(names[i], names[j]) })
		isDir := map[string]bool{}
		for _, e := range ents {
			isDir[e.Name()] = e.IsDir()
		}
		for _, n := range names {
			if !isDir[n] && isArchive(n) {
				found = path.Join(dir, n)
				break
			}
		}
		if found == "" && depth > 0 {
			for _, n := range names {
				if isDir[n] && !strings.HasPrefix(n, ".") {
					if f := firstArchive(path.Join(dir, n), depth-1); f != "" {
						found = f
						break
					}
				}
			}
		}
	}
	coverCache.Store(dir, coverHit{path: found, at: time.Now()})
	return found
}

// ---------- reader ----------

func handleRead(w http.ResponseWriter, r *http.Request) {
	p := clean(r.PathValue("p"))
	k := kind(p)
	if k == "" {
		http.Error(w, "unsupported file", http.StatusBadRequest)
		return
	}
	if _, err := root.Stat(p); err != nil {
		notFound(w, err)
		return
	}
	start := -1 // -1: no saved progress on the server
	if v, ok := getProgress(p); ok {
		start = v.Page
		if v.Read {
			start = 0 // finished books restart
		}
	}
	render(w, "read.html", map[string]any{
		"Start": start,
		"Title": title,
		"Name":  strings.TrimSuffix(path.Base(p), filepath.Ext(p)),
		"Kind":  k,
		"Path":  p,
		"Esc":   escPath(p),
		"Up":    parent(p),
		"Next":  nextBook(p),
	})
}

// CBZ page index, cached by path + modtime so archives are only listed once.
type pageList struct {
	mod   time.Time
	pages []string
}

var pageCache sync.Map // path -> pageList

func cbzPages(p string) ([]string, error) {
	st, err := root.Stat(p)
	if err != nil {
		return nil, err
	}
	if v, ok := pageCache.Load(p); ok && v.(pageList).mod.Equal(st.ModTime()) {
		return v.(pageList).pages, nil
	}
	zr, f, err := openZip(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var pages []string
	for _, zf := range zr.File {
		base := path.Base(zf.Name)
		if zf.FileInfo().IsDir() || strings.HasPrefix(base, ".") || strings.Contains(zf.Name, "__MACOSX") {
			continue
		}
		if isImage(base) {
			pages = append(pages, zf.Name)
		}
	}
	sort.Slice(pages, func(i, j int) bool { return natLess(pages[i], pages[j]) })
	pageCache.Store(p, pageList{mod: st.ModTime(), pages: pages})
	return pages, nil
}

func openZip(p string) (*zip.Reader, *os.File, error) {
	f, err := root.Open(p)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return zr, f, nil
}

func handlePages(w http.ResponseWriter, r *http.Request) {
	p := clean(r.PathValue("p"))
	if !isArchive(p) {
		http.Error(w, "not a comic archive", http.StatusBadRequest)
		return
	}
	pages, err := archivePages(p)
	if err != nil {
		notFound(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]int{"count": len(pages)})
}

func handlePage(w http.ResponseWriter, r *http.Request) {
	p := clean(r.PathValue("p"))
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || !isArchive(p) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	servePage(w, r, p, n)
}

func handleCover(w http.ResponseWriter, r *http.Request) {
	p := clean(r.PathValue("p"))
	if !isArchive(p) {
		http.NotFound(w, r)
		return
	}
	if sniff(p) == "cbr" {
		cover, err := cbrCover(p) // one pass, cover only; never extracts the whole book
		if err != nil {
			notFound(w, err)
			return
		}
		serveCached(w, r, cover)
		return
	}
	servePage(w, r, p, 0)
}

// archivePages returns the page list for either archive type.
func archivePages(p string) ([]string, error) {
	if sniff(p) == "cbr" {
		_, pages, err := cbrBook(p)
		return pages, err
	}
	return cbzPages(p)
}

func serveCached(w http.ResponseWriter, r *http.Request, file string) {
	f, err := os.Open(file)
	if err != nil {
		notFound(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		notFound(w, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}

func servePage(w http.ResponseWriter, r *http.Request, p string, n int) {
	if sniff(p) == "cbr" {
		dir, pages, err := cbrBook(p)
		if err != nil {
			notFound(w, err)
			return
		}
		if n < 0 || n >= len(pages) {
			http.NotFound(w, r)
			return
		}
		serveCached(w, r, filepath.Join(dir, pages[n]))
		return
	}
	pages, err := cbzPages(p)
	if err != nil {
		notFound(w, err)
		return
	}
	if n < 0 || n >= len(pages) {
		http.NotFound(w, r)
		return
	}
	zr, f, err := openZip(p)
	if err != nil {
		notFound(w, err)
		return
	}
	defer f.Close()
	zf, err := zr.Open(pages[n])
	if err != nil {
		notFound(w, err)
		return
	}
	defer zf.Close()
	if ct := mime.TypeByExtension(strings.ToLower(path.Ext(pages[n]))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	// Pages never change unless the archive does; let browsers cache hard.
	w.Header().Set("Cache-Control", "public, max-age=86400")
	io.Copy(w, zf)
}

// handleFile serves the raw archive/PDF (used by the PDF reader, and as a download).
func handleFile(w http.ResponseWriter, r *http.Request) {
	p := clean(r.PathValue("p"))
	if kind(p) == "" {
		http.NotFound(w, r)
		return
	}
	f, err := root.Open(p)
	if err != nil {
		notFound(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, st.Name(), st.ModTime(), f) // supports range requests
}

// ---------- helpers ----------

func render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
	}
}

func notFound(w http.ResponseWriter, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	log.Printf("error: %v", err)
	http.Error(w, "not found", http.StatusNotFound)
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := time.Now()
		h.ServeHTTP(w, r)
		if !strings.HasPrefix(r.URL.Path, "/page/") && !strings.HasPrefix(r.URL.Path, "/cover/") {
			log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(t).Round(time.Millisecond))
		}
	})
}
