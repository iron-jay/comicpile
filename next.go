package main

import (
	"io/fs"
	"path"
	"strings"
)

// nextBook finds the book that follows p in its folder, in the order the folder
// page lists them. It returns nil when p is the last one. Another copy of the same
// issue (Issue 1.cbz and Issue 1.pdf) doesn't count as the next one.
func nextBook(p string) *entry {
	dir := path.Dir(p)
	ents, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return nil
	}
	cur := bookName(p)
	var next *entry
	for _, e := range ents {
		k := kind(e.Name())
		if e.IsDir() || k == "" || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		name := bookName(e.Name())
		if !natLess(cur, name) || (next != nil && !natLess(name, next.Name)) {
			continue
		}
		next = &entry{Name: name, Path: path.Join(dir, e.Name()), Kind: k}
	}
	if next != nil && isArchive(next.Path) {
		next.Cover = next.Path
		next.CoverV = fileVersion(next.Path)
	}
	return next
}

func bookName(p string) string {
	return strings.TrimSuffix(path.Base(p), path.Ext(p))
}
