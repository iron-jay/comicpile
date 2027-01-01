// Coming "back" can restore this page from the browser's cache, with stale progress bars.
window.addEventListener('pageshow', (e) => { if (e.persisted) location.reload(); });

// Covers that fail (e.g. a damaged archive) fall back to a plain card.
for (const img of document.querySelectorAll('.cover img')) {
  const fail = () => { const g = document.createElement('span'); g.className = 'glyph'; g.textContent = '?'; img.replaceWith(g); };
  if (img.complete && img.naturalWidth === 0) fail(); else img.addEventListener('error', fail);
}

// Progress bars come from the server. Older versions kept progress in this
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
