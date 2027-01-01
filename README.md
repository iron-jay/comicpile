# Comic Pile

A comic reader that is just your folders. Point it at a directory and the website mirrors it:
every folder is a page, every `.cbz` / `.cbr` / `.pdf` is a book. Nothing else.

- No accounts, no database, no scanning, no metadata lookups
- CBZ, CBR (RAR4 and RAR5, solid included) and PDF; PDFs render in-browser with a bundled pdf.js, with no CDN
- The format is detected from the file header, so `.cbr` files that are really zips (and vice versa) still open
- Natural sort (`Issue 2` before `Issue 10`); hidden files, `__MACOSX` and other file types ignored
- Reader: tap or click left/right thirds, swipe, arrow keys, fit-height/fit-width (`F`), page slider.
  The toolbars hide while you read; tap near the top or bottom edge (or point there with a mouse) to bring them back.
- Going past the last page offers the next issue in the folder, or the way back to the list
- Reading progress is saved on the server, so it follows you between devices. Covers show how far through you are,
  and folder covers show it for everything inside, subfolders included.
  There are no accounts, so everyone using the site shares one position per book.
- The three-dot menu on a cover marks an issue as read or unread. On a folder, it marks everything inside as read,
  subfolders included.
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

The image is on Docker Hub as [`ironjay59/comic-pile`](https://hub.docker.com/r/ironjay59/comic-pile):

```sh
docker run -d --name comic-pile --restart unless-stopped -p 8080:8080 \
  -v /path/to/comics:/comics:ro \
  -v comic-pile-data:/cache \
  ironjay59/comic-pile:latest
```

Then open `http://localhost:8080`.

| In the container | What to map |
|---|---|
| `/comics` | your comics folder (read-only is fine) |
| `/cache` | a data folder, which keeps reading progress and the CBR cache across updates |
| port `8080` | the web page |
| `PUID` / `PGID` | the user that reads your comics and owns the data folder, `99` / `100` by default |

The container starts as root, gives the data folder to that user, and then runs as that user.
Your comics must be readable by it. To skip the root step, use `docker run --user` with a data folder
that user can already write to.

To build it yourself: `docker build -t comic-pile .`

### Unraid

**With the template (labelled fields, ready to fill in).** In the Unraid terminal:

```sh
wget -O /boot/config/plugins/dockerMan/templates-user/my-comic-pile.xml \
  https://raw.githubusercontent.com/iron-jay/comicpile/main/unraid/comic-pile.xml
```

Then go to **Docker > Add Container**, pick **comic-pile** under the user templates, choose your
comics share under **Path: /comics**, and apply.

**From a Docker Hub search in the Apps tab.** Unraid builds the form from the image, so it knows the port
and the two folders but not where yours are. Fill these in before you apply:

| Container path | Host path |
|---|---|
| `/comics` | your comics share, such as `/mnt/user/Comics` |
| `/cache` | `/mnt/user/appdata/comic-pile` |

Your Unraid paths only go in those two host path fields. If the form has a `COMIC_PILE_DIR` variable (older
versions of the image showed one), leave it as `/comics` or remove it. The app can't see `/mnt/user/...` directly.

If `/cache` is left empty, reading progress is lost when the container is updated or edited.

**If it doesn't start,** click the container's icon and choose **Logs**. The last line says why.

### Publishing

Every push to `main` publishes `ghcr.io/iron-jay/comicpile:latest`, and also `<username>/comic-pile` on
Docker Hub when the repository has a `DOCKERHUB_USERNAME` Actions variable and a `DOCKERHUB_TOKEN`
Actions secret (a Docker Hub access token with Read & Write).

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
| `PUT /api/read/<file or folder>` | mark as read or unread: `{"read": true}` |
| `GET /api/folders/<folder>` | progress of each folder inside it, as a percentage |
| `/pages/<file.cbz>` · `/page/<n>/<file.cbz>` · `/cover/<file.cbz>` | CBZ page count, page image, cover |

## Licence

MIT, see [LICENSE](LICENSE). The bundled pdf.js is under the Apache License 2.0, in `web/static/pdfjs/LICENSE`.
