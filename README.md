# Shelf

A comic reader that is just your folders. Point it at a directory and the website mirrors it:
every folder is a page, every `.cbz` / `.cbr` / `.pdf` is a book. Nothing else.

- No accounts, no database, no scanning, no metadata lookups
- CBZ, CBR (RAR4 and RAR5, solid included) and PDF; PDFs render in-browser with a bundled pdf.js, with no CDN
- The format is detected from the file header, so `.cbr` files that are really zips (and vice versa) still open
- Natural sort (`Issue 2` before `Issue 10`); hidden files, `__MACOSX` and other file types ignored
- Reader: tap or click left/right thirds, swipe, arrow keys, fit-height/fit-width (`F`), page slider.
  The toolbars hide while you read; tap near the top or bottom edge (or point there with a mouse) to bring them back.
- Reading progress is saved on the server, so it follows you between devices. Covers show how far through you are.
  There are no accounts, so everyone using the site shares one position per book.
- New and changed comics show up on refresh; there's nothing to rescan (folder covers catch up within a minute)
- One static binary, about 10 MB, with the UI embedded and no system `unrar` needed

## Run

```sh
go build -o shelf .
./shelf -dir /mnt/comics -addr :8080 -title "Comics"
```

| Flag | Env | Default | |
|---|---|---|---|
| `-dir` | `SHELF_DIR` | `./comics` | library root |
| `-addr` | `SHELF_ADDR` | `:8080` | listen address |
| `-title` | `SHELF_TITLE` | `Shelf` | site title |
| `-cache` | `SHELF_CACHE` | `$TMPDIR/shelf-cache` | where CBR pages are extracted |
| `-cache-books` | `SHELF_CACHE_BOOKS` | `20` | extracted CBRs kept before the oldest is removed |
| `-state` | `SHELF_STATE` | systemd `StateDirectory`, else the cache folder | where `progress.json` is kept |

### Docker

```sh
docker build -t shelf .
docker run -d --name shelf -p 8080:8080 -v /mnt/comics:/comics:ro shelf
# keep progress (and the CBR cache) across container rebuilds:
#   -v shelf-data:/cache
```

### Unraid

Every push to `main` publishes `ghcr.io/iron-jay/comicshelf:latest` (see `.github/workflows/docker.yml`).
GitHub makes a new package private, so after the first publish open the package's settings on GitHub
and change its visibility to public, or run `docker login ghcr.io` on the Unraid box.

In the Unraid terminal, create the data folder and add the template:

```sh
mkdir -p /mnt/user/appdata/shelf
chown 99:100 /mnt/user/appdata/shelf
wget -O /boot/config/plugins/dockerMan/templates-user/my-shelf.xml \
  https://raw.githubusercontent.com/iron-jay/comicshelf/main/unraid/shelf.xml
```

Then go to **Docker > Add Container**, pick **shelf** under the user templates, set the Comics path to
your share, and apply. The container runs as Unraid's `nobody:users` (99:100), so that user needs read
access to the comics and write access to the data folder.

Without the template:

```sh
docker run -d --name shelf --restart unless-stopped --user 99:100 -p 8080:8080 \
  -e SHELF_TITLE=Comics \
  -v /mnt/user/Comics:/comics:ro -v /mnt/user/appdata/shelf:/cache \
  ghcr.io/iron-jay/comicshelf:latest
```

### systemd (bare LXC)

```ini
# /etc/systemd/system/shelf.service
[Unit]
Description=Shelf comic reader
After=network.target

[Service]
ExecStart=/usr/local/bin/shelf -dir /mnt/comics -addr :8080
DynamicUser=yes
ReadOnlyPaths=/mnt/comics
CacheDirectory=shelf
StateDirectory=shelf
Environment=SHELF_CACHE=/var/cache/shelf
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

## How CBR works

RAR has no cheap random access, and solid archives must be decoded from the start. So the first
time a CBR is opened, it's extracted once into the cache (pages are served from disk after that).
Covers are different: a single pass keeps only the cover image, so browsing a folder full of CBRs
never extracts whole books. The cache only ever holds copies and is safe to delete at any time.

## Reading progress

Each book's page is saved to `progress.json` in the state folder as you read. It's written at
most every couple of seconds and on shutdown, and always atomically. It's plain JSON keyed by the
book's path in the library, so it's easy to back up or edit. Renaming or moving a book starts its
progress over. Progress that older versions kept in a browser is copied up automatically the next
time that browser visits.

## Notes

- Shelf only ever reads. Mount the library read-only.
- Access is confined to the folder through Go's `os.Root`. A symlink that points *outside* the
  library won't be followed, so use bind mounts instead.
- Folder covers come from the first CBZ/CBR found within three levels. PDF covers are drawn
  client-side when they scroll into view.
- Browsing is anonymous by design. If it's reachable beyond your LAN, put it behind your reverse
  proxy or Tailscale.

## URLs

| Path | What |
|---|---|
| `/browse/<folder>/` | folder view |
| `/read/<file>` | reader |
| `/file/<file>` | raw file (download; supports range requests) |
| `PUT /api/progress/<file>` | save progress: `{"page": n, "total": t}` (zero-based page) |
| `/pages/<file.cbz>` · `/page/<n>/<file.cbz>` · `/cover/<file.cbz>` | CBZ page count, page image, cover |
