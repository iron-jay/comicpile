// Coming "back" can restore this page from the browser's cache, with stale progress bars.
window.addEventListener('pageshow', (e) => { if (e.persisted) location.reload(); });

// Covers that fail (e.g. a damaged archive) fall back to a plain card.
for (const img of document.querySelectorAll('.cover img')) {
  const fail = () => { const g = document.createElement('span'); g.className = 'glyph'; g.textContent = '?'; img.replaceWith(g); };
  if (img.complete && img.naturalWidth === 0) fail(); else img.addEventListener('error', fail);
}

function setProgress(card, pct) {
  card.dataset.pct = pct;
  card.classList.toggle('started', pct > 0);
  card.querySelector('.progress i').style.width = pct + '%';
}

// Folder bars arrive after the page, since working them out means listing every subfolder.
const folders = document.querySelectorAll('.card.folder');
if (folders.length) {
  fetch(location.pathname.replace(/^\/browse\//, '/api/folders/')).then((r) => (r.ok ? r.json() : {})).then((pcts) => {
    for (const card of folders) {
      // Skip a folder that was marked as read while this was loading.
      if (!card.dataset.pct) setProgress(card, pcts[card.dataset.path] ?? 0);
    }
  }).catch(() => {});
}

// Progress bars on issues come from the server. Older versions kept progress in this
// browser only; copy any of that up once, for books the server doesn't know yet.
for (const card of document.querySelectorAll('.card.book[data-pct="0"]')) {
  const key = 'shelf:progress:' + card.dataset.path;
  let p = null;
  try { p = JSON.parse(localStorage.getItem(key)); } catch {}
  if (!p || !(p.total > 0) || !(p.page >= 0) || p.page >= p.total) continue;
  const esc = card.getAttribute('href').slice('/read/'.length);
  fetch('/api/progress/' + esc, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ page: p.page, total: p.total }),
  }).then((r) => {
    if (!r.ok) return;
    try { localStorage.removeItem(key); } catch {}
    card.classList.add('started');
    card.querySelector('.progress i').style.width = Math.min(100, ((p.page + 1) / p.total) * 100) + '%';
  }).catch(() => {});
}

// ---------- three-dot menu ----------
const menu = document.getElementById('menu');
const menuItem = menu.firstElementChild;
const toastEl = document.getElementById('toast');
let menuFor = null; // the three-dot button whose menu is open

const isRead = (card) => card.dataset.pct === '100';

function openMenu(btn) {
  closeMenu();
  menuFor = btn;
  btn.setAttribute('aria-expanded', 'true');
  const card = btn.previousElementSibling;
  menuItem.textContent = card.matches('.book') && isRead(card) ? 'Mark as unread' : 'Mark as read';
  menu.hidden = false;
  // Under the button, or above it when there's no room, and never off the side of a phone.
  const b = btn.getBoundingClientRect();
  const below = b.bottom + menu.offsetHeight + 8 <= window.innerHeight;
  menu.style.left = window.scrollX + Math.max(8, b.right - menu.offsetWidth) + 'px';
  menu.style.top = window.scrollY + (below ? b.bottom : b.top - menu.offsetHeight) + 'px';
  menuItem.focus({ preventScroll: true });
}

function closeMenu() {
  if (!menuFor) return;
  menuFor.setAttribute('aria-expanded', 'false');
  menuFor = null;
  menu.hidden = true;
}

let toastTimer;
function toast(text) {
  toastEl.textContent = text;
  toastEl.classList.add('show');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => toastEl.classList.remove('show'), 3000);
}

async function mark(card, read) {
  const isBook = card.matches('.book');
  const esc = card.getAttribute('href').replace(/^\/(read|browse)\//, '');
  try {
    const r = await fetch('/api/read/' + esc, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ read }),
    });
    if (!r.ok) throw new Error(r.status);
    const { count } = await r.json();
    if (isBook) {
      setProgress(card, read ? 100 : 0);
      toast(read ? 'Marked as read' : 'Marked as unread');
    } else {
      if (count) setProgress(card, 100);
      toast(count ? `Marked ${count} ${count === 1 ? 'issue' : 'issues'} as read` : 'No issues in this folder');
    }
  } catch {
    toast("Couldn't save that. Try again.");
  }
}

for (const btn of document.querySelectorAll('.more')) {
  btn.addEventListener('click', () => { if (menuFor === btn) closeMenu(); else openMenu(btn); });
}
menuItem.addEventListener('click', () => {
  const btn = menuFor, card = btn.previousElementSibling;
  const read = !(card.matches('.book') && isRead(card));
  closeMenu();
  btn.focus({ preventScroll: true });
  mark(card, read);
});
document.addEventListener('pointerdown', (e) => {
  if (menuFor && !menu.contains(e.target) && !menuFor.contains(e.target)) closeMenu();
});
document.addEventListener('keydown', (e) => {
  if (!menuFor || (e.key !== 'Escape' && e.key !== 'Tab')) return;
  menuFor.focus({ preventScroll: true });
  closeMenu();
});
window.addEventListener('resize', closeMenu);

const pdfCovers = document.querySelectorAll('canvas.pdfcover');
if (pdfCovers.length) {
  let pdfjs;
  const queue = [];
  let running = 0;
  const MAX = 2; // don't hammer the server with every PDF at once

  const pump = async () => {
    while (running < MAX && queue.length) {
      const canvas = queue.shift();
      running++;
      render(canvas).catch(() => {}).finally(() => { running--; pump(); });
    }
  };

  const render = async (canvas) => {
    pdfjs ??= await import('/static/pdfjs/pdf.min.mjs');
    pdfjs.GlobalWorkerOptions.workerSrc = '/static/pdfjs/pdf.worker.min.mjs';
    // Range requests mean only the first page's bytes are usually fetched.
    const doc = await pdfjs.getDocument({ url: canvas.dataset.src, disableAutoFetch: true, disableStream: true }).promise;
    const page = await doc.getPage(1);
    const base = page.getViewport({ scale: 1 });
    const vp = page.getViewport({ scale: (canvas.clientWidth * (window.devicePixelRatio || 1)) / base.width });
    canvas.width = vp.width;
    canvas.height = vp.height;
    await page.render({ canvasContext: canvas.getContext('2d'), viewport: vp }).promise;
    canvas.nextElementSibling?.remove(); // drop the "PDF" placeholder glyph
    doc.destroy();
  };

  const io = new IntersectionObserver((entries) => {
    for (const e of entries) {
      if (e.isIntersecting) { io.unobserve(e.target); queue.push(e.target); }
    }
    pump();
  }, { rootMargin: '200px' });
  pdfCovers.forEach((c) => io.observe(c));
}
