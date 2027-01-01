# Comic Pile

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
go build -o comic-pile .
./comic-pile -dir /mnt/comics -addr :8080 -title "Comics"
```

| Flag | Env | Default | |
|---|---|---|---|
| `-dir` | `COMIC_PILE_DIR` | `./comics` | library root |
| `-addr` | `COMIC_PILE_ADDR` | `:8080` | listen address |
| `-title` | `COMIC_PILE_TITLE` | `Comic Pile` | site title |
| `-cache` | `COMIC_PILE_CACHE` | `$TMPDIR/comic-pile-cache` | where CBR pages are extracted |
| `-cache-books` | `COMIC_PILE_CACHE_BOOKS` | `20` | extracted CBRs kept before the oldest is removed |
| `-state` | `COMIC_PILE_STATE` | systemd `StateDirectory`, else the cache folder | where `progress.json` is kept |

Comic Pile used to be called Shelf. The old `SHELF_*` variables still work when the new one is not set.

### Docker

```sh
docker build -t comic-pile .
docker run -d --name comic-pile -p 8080:8080 -v /mnt/comics:/comics:ro comic-pile
# keep progress (and the CBR cache) across container rebuilds:
#   -v comic-pile-data:/cache
```

### Unraid

Every push to `main` publishes `ghcr.io/iron-jay/comicshelf:latest` (see `.github/workflows/docker.yml`).
The package is public, so Unraid can pull it without logging in.
It also publishes to Docker Hub as `<username>/comic-pile` once the repository has a `DOCKERHUB_USERNAME`
Actions variable and a `DOCKERHUB_TOKEN` Actions secret (a Docker Hub access token with Read & Write).

In the Unraid terminal, create the data folder and add the template:

```sh
mkdir -p /mnt/user/appdata/comic-pile
chown 99:100 /mnt/user/appdata/comic-pile
wget -O /boot/config/plugins/dockerMan/templates-user/my-comic-pile.xml \
  https://raw.githubusercontent.com/iron-jay/comicshelf/main/unraid/comic-pile.xml
```

Then go to **Docker > Add Container**, pick **comic-pile** under the user templates, set the Comics path to
your share, and apply. The container runs as Unraid's `nobody:users` (99:100), so that user needs read
access to the comics and write access to the data folder.

Without the template:

```sh
docker run -d --name comic-pile --restart unless-stopped --user 99:100 -p 8080:8080 \
  -e COMIC_PILE_TITLE=Comics \
  -v /mnt/user/Comics:/comics:ro -v /mnt/user/appdata/comic-pile:/cache \
  ghcr.io/iron-jay/comicshelf:latest
```

### systemd (bare LXC)

```ini
# /etc/systemd/system/comic-pile.service
[Unit]
Description=Comic Pile comic reader
After=network.target

[Service]
ExecStart=/usr/local/bin/comic-pile -dir /mnt/comics -addr :8080
DynamicUser=yes
ReadOnlyPaths=/mnt/comics
CacheDirectory=comic-pile
StateDirectory=comic-pile
Environment=COMIC_PILE_CACHE=/var/cache/comic-pile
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

- Comic Pile only ever reads. Mount the library read-only.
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
