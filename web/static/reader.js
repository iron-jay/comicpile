// Reader for CBZ (server-extracted pages) and PDF (rendered in-browser by pdf.js).
const body = document.body;
const kind = body.dataset.kind;
const filePath = body.dataset.path;
const esc = body.dataset.esc;
const stage = document.getElementById('stage');
const seek = document.getElementById('seek');
const countEl = document.getElementById('count');
const upHref = document.querySelector('.top a.btn').href;

// Fit mode is a per-device preference, so it stays in this browser.
// Reading progress lives on the server so it follows you between devices.
const store = {
  get(k, d) { try { const v = localStorage.getItem(k); return v === null ? d : JSON.parse(v); } catch { return d; } },
  set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch {} },
  del(k) { try { localStorage.removeItem(k); } catch {} },
};
const legacyKey = 'shelf:progress:' + filePath; // where older versions kept progress
const serverStart = Number(body.dataset.start); // -1 if the server has nothing yet

// Saves are debounced so flicking through pages sends one request, not twenty.
let saveTimer = null, unsaved = null;
function saveProgress(page) {
  unsaved = { page, total };
  clearTimeout(saveTimer);
  saveTimer = setTimeout(flushProgress, 400);
}
function flushProgress() {
  clearTimeout(saveTimer);
  if (!unsaved) return Promise.resolve();
  const bodyJSON = JSON.stringify(unsaved);
  unsaved = null;
  return fetch('/api/progress/' + esc, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: bodyJSON,
    keepalive: true, // lets the request finish even as the page closes
  }).then((r) => { if (r.ok) store.del(legacyKey); }).catch(() => {});
}
// Leaving the page (back button, closing the tab, phone locking) saves immediately.
window.addEventListener('pagehide', flushProgress);
// The back button waits for the save, so the folder page shows the new position.
function leave() {
  const t = setTimeout(() => { location.href = upHref; }, 1500); // never hang on a slow save
  flushProgress().finally(() => { clearTimeout(t); location.href = upHref; });
}
document.querySelector('.top a.btn').addEventListener('click', (e) => { e.preventDefault(); leave(); });
document.addEventListener('visibilitychange', () => { if (document.hidden) flushProgress(); });

let fit = store.get('comic-pile:fit', store.get('shelf:fit', 'height')); // shelf: the app's old name
let total = 0;
let current = 0;
let source;

function applyFit() {
  body.classList.toggle('fit-height', fit === 'height');
  body.classList.toggle('fit-width', fit === 'width');
  document.getElementById('fit').textContent = fit === 'height' ? '↕' : '↔';
}

// ---------- sources ----------
async function cbzSource() {
  const res = await fetch('/pages/' + esc);
  if (!res.ok) throw new Error('could not open archive');
  const { count } = await res.json();
  const url = (n) => `/page/${n}/${esc}`;
  const cache = new Map();
  const load = (n) => {
    if (!cache.has(n)) {
      const img = new Image();
      img.decoding = 'async';
      img.alt = `Page ${n + 1}`;
      img.src = url(n);
      cache.set(n, img);
      if (cache.size > 8) cache.delete(cache.keys().next().value);
    }
    return cache.get(n);
  };
  return {
    count,
    async show(n) {
      const img = load(n);
      stage.replaceChildren(img);
      load(n + 1); load(n + 2); // preload ahead
      if (n > 0) load(n - 1);
    },
  };
}

async function pdfSource() {
  const pdfjs = await import('/static/pdfjs/pdf.min.mjs');
  pdfjs.GlobalWorkerOptions.workerSrc = '/static/pdfjs/pdf.worker.min.mjs';
  const doc = await pdfjs.getDocument({ url: '/file/' + esc, disableAutoFetch: true }).promise;
  let task = null;
  return {
    count: doc.numPages,
    async show(n) {
      const page = await doc.getPage(n + 1);
      const base = page.getViewport({ scale: 1 });
      const dpr = window.devicePixelRatio || 1;
      const vw = window.innerWidth, vh = window.innerHeight;
      const cssScale = fit === 'width'
        ? Math.min(vw, 1100) / base.width
        : Math.min(vw / base.width, vh / base.height);
      const vp = page.getViewport({ scale: cssScale * dpr });
      const canvas = document.createElement('canvas');
      canvas.width = Math.floor(vp.width);
      canvas.height = Math.floor(vp.height);
      canvas.style.width = Math.floor(vp.width / dpr) + 'px';
      canvas.style.height = Math.floor(vp.height / dpr) + 'px';
      if (task) task.cancel();
      task = page.render({ canvasContext: canvas.getContext('2d'), viewport: vp });
      try { await task.promise; } catch (e) { if (e?.name === 'RenderingCancelledException') return; throw e; }
      stage.replaceChildren(canvas);
    },
  };
}

// ---------- end of book ----------
// Going forward from the last page offers the next issue. The dialog is only on
// the page when there is one. Esc, ← or a click outside returns to the last page.
const finished = document.getElementById('finished');
finished?.addEventListener('click', (e) => { if (e.target === finished) finished.close(); });
document.getElementById('finished-back')?.addEventListener('click', (e) => { e.preventDefault(); leave(); });

// ---------- navigation ----------
async function go(n) {
  if (!total) return;
  n = Math.max(0, Math.min(total - 1, n));
  current = n;
  seek.value = n + 1;
  countEl.textContent = `${n + 1} / ${total}`;
  saveProgress(n);
  stage.scrollTo(0, 0);
  try { await source.show(n); } catch (e) { stage.innerHTML = `<p class="msg">${e.message}</p>`; }
}

function step(d) {
  if (!total) return;
  if (d > 0 && current >= total - 1) { finished?.showModal(); return; } // end of book
  if (d < 0 && current <= 0) return;
  body.classList.add('chrome-off'); // get out of the way once reading starts
  go(current + d);
}

function toggleChrome() { body.classList.toggle('chrome-off'); }

// Tap zones: top/bottom edge bands bring the toolbars back; otherwise
// left third = previous, right third = next, middle = show/hide toolbars.
const EDGE = 0.15; // fraction of screen height at the top and bottom
function showChrome() { body.classList.remove('chrome-off'); }

stage.addEventListener('click', (e) => {
  const x = e.clientX / window.innerWidth;
  const y = e.clientY / window.innerHeight;
  if (y < EDGE || y > 1 - EDGE) showChrome();
  else if (x < 1 / 3) step(-1);
  else if (x > 2 / 3) step(1);
  else toggleChrome();
});

// With a mouse, pointing at the top or bottom edge reveals the toolbars too.
if (matchMedia('(hover: hover)').matches) {
  document.addEventListener('mousemove', (e) => {
    if (e.clientY < 60 || e.clientY > window.innerHeight - 60) showChrome();
  });
}

document.getElementById('prev').onclick = () => step(-1);
document.getElementById('next').onclick = () => step(1);
document.getElementById('fit').onclick = () => {
  fit = fit === 'height' ? 'width' : 'height';
  store.set('comic-pile:fit', fit);
  applyFit();
  go(current); // PDFs re-render at the new size
};
seek.addEventListener('change', () => go(seek.value - 1));
seek.addEventListener('input', () => { countEl.textContent = `${seek.value} / ${total}`; });

document.addEventListener('keydown', (e) => {
  if (finished?.open) { // the browser handles Esc, Tab and Enter
    if (e.key === 'ArrowLeft' || e.key === 'PageUp') { e.preventDefault(); finished.close(); }
    return;
  }
  if (e.target === seek) return;
  switch (e.key) {
    case 'ArrowRight': case 'PageDown': case 'd': step(1); break;
    case 'ArrowLeft': case 'PageUp': case 'a': step(-1); break;
    case ' ':
      // In fit-width, space scrolls first and turns the page at the bottom.
      if (fit === 'width' && stage.scrollTop + stage.clientHeight < stage.scrollHeight - 4) return;
      e.preventDefault(); step(e.shiftKey ? -1 : 1); break;
    case 'Home': go(0); break;
    case 'End': go(total - 1); break;
    case 'f': document.getElementById('fit').click(); break;
    case 'Escape': leave(); break;
    default: return;
  }
});

// Swipe left/right on touch screens (fit-height only; fit-width needs vertical scroll).
let touchX = null, touchY = null;
stage.addEventListener('touchstart', (e) => { touchX = e.touches[0].clientX; touchY = e.touches[0].clientY; }, { passive: true });
stage.addEventListener('touchend', (e) => {
  if (touchX === null) return;
  const dx = e.changedTouches[0].clientX - touchX, dy = e.changedTouches[0].clientY - touchY;
  touchX = null;
  if (Math.abs(dx) > 60 && Math.abs(dx) > Math.abs(dy) * 1.5) step(dx < 0 ? 1 : -1);
});

let resizeTimer;
window.addEventListener('resize', () => {
  if (kind !== 'pdf') return;
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => go(current), 200);
});

// ---------- start ----------
applyFit();
stage.innerHTML = '<p class="msg">Loading…</p>';
try {
  source = kind === 'pdf' ? await pdfSource() : await cbzSource();
  total = source.count;
  seek.max = total;
  if (!total) { stage.innerHTML = '<p class="msg">No pages found in this file.</p>'; }
  else {
    // Server progress wins; fall back once to progress an older version kept in this browser.
    let saved = serverStart >= 0 ? serverStart : (store.get(legacyKey, null)?.page ?? -1);
    if (saved >= total) saved = -1; // the file changed and has fewer pages now
    const start = saved >= 0 && saved < total - 1 ? saved : 0; // finished books restart
    go(start);
  }
} catch (e) {
  stage.innerHTML = `<p class="msg">Couldn't open this file: ${e.message}</p>`;
}
