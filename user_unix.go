//go:build unix

package main

import (
	"cmp"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// dropRoot lets the container start with a data folder owned by anyone. The image
// starts as root: hand the data folders to that user, then
// become that user for good. It does nothing when already running as a normal
// user (docker --user) or when running outside Docker without PUID set.
func dropRoot(dirs ...string) {
	puid, pgid := cmp.Or(os.Getenv("PUID"), containerUID), cmp.Or(os.Getenv("PGID"), containerGID)
	if os.Geteuid() != 0 || puid == "" {
		return
	}
	uid, err1 := strconv.Atoi(puid)
	gid, err2 := strconv.Atoi(pgid)
	if err1 != nil || err2 != nil || uid < 0 || gid < 0 {
		log.Fatalf("PUID and PGID must be numbers, got %q and %q", puid, pgid)
	}
	if uid == 0 {
		return
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Printf("create %s: %v", dir, err)
			continue
		}
		if err := chownTree(dir, uid, gid); err != nil {
			// Network shares can refuse this and still be writable, so carry on.
			log.Printf("could not give %s to user %d:%d: %v", dir, uid, gid, err)
		}
	}
	if err := syscall.Setgroups([]int{gid}); err != nil {
		log.Fatalf("switch to group %d: %v", gid, err)
	}
	if err := syscall.Setgid(gid); err != nil {
		log.Fatalf("switch to group %d: %v", gid, err)
	}
	if err := syscall.Setuid(uid); err != nil {
		log.Fatalf("switch to user %d: %v", uid, err)
	}
	log.Printf("running as user %d:%d", uid, gid)
}

// chownTree changes only what has the wrong owner, and never follows symlinks.
func chownTree(dir string, uid, gid int) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) == uid && int(st.Gid) == gid {
			return nil
		}
		return os.Lchown(p, uid, gid)
	})
}
