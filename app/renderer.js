'use strict';

let API_BASE = 'http://127.0.0.1:8765';

const $ = (id) => document.getElementById(id);

function formatBytes(n) {
  if (n == null || isNaN(n)) return '—';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  let v = Number(n);
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
  const decimals = v < 10 ? 2 : v < 100 ? 1 : 0;
  return `${v.toFixed(decimals)} ${units[i]}`;
}

/* -------- Odometer (per-digit rolling wheel) --------
   When the digit count changes (e.g., "150 MB" -> "98.5 MB"), the DOM is
   rebuilt. New digit columns are pre-positioned at their target with
   `transition: none` so they don't visibly flash through "0" before
   animating. Subsequent same-structure updates use the CSS transition. */
function setOdo(el, text) {
  if (!el) return;
  const t = String(text == null ? '—' : text);
  if (el.dataset.target === t) return;
  el.dataset.target = t;

  const struct = t.replace(/[0-9]/g, '#');
  const structureChanged = el.dataset.struct !== struct;

  if (structureChanged) {
    el.dataset.struct = struct;
    let html = '';
    for (const ch of t) {
      if (/[0-9]/.test(ch)) {
        const idx = parseInt(ch, 10);
        // Initial transform inline + transition:none so first paint shows the
        // target digit immediately, no roll-from-zero.
        html += '<span class="odo-digit"><span class="odo-roll" '
          + `style="transform: translateY(-${idx}em); transition: none;">`
          + '<span>0</span><span>1</span><span>2</span><span>3</span><span>4</span>'
          + '<span>5</span><span>6</span><span>7</span><span>8</span><span>9</span>'
          + '</span></span>';
      } else {
        const safe = ch === ' ' ? ' ' : ch;
        html += `<span class="odo-static">${safe}</span>`;
      }
    }
    el.innerHTML = html;
    // Re-enable transitions on the next frame so future updates animate.
    requestAnimationFrame(() => {
      el.querySelectorAll('.odo-roll').forEach(r => { r.style.transition = ''; });
    });
    return;
  }

  // Same structure: just update transforms; CSS transition handles the roll.
  const digits = el.querySelectorAll('.odo-digit');
  let i = 0;
  for (const ch of t) {
    if (/[0-9]/.test(ch)) {
      const idx = parseInt(ch, 10);
      const roll = digits[i].querySelector('.odo-roll');
      if (roll) roll.style.transform = `translateY(-${idx}em)`;
      i++;
    }
  }
}

/* -------- window auto-resize -------- */
let _resizeTimer = null;
function autosize() {
  if (_resizeTimer) cancelAnimationFrame(_resizeTimer);
  _resizeTimer = requestAnimationFrame(() => {
    _resizeTimer = null;
    if (!window.bm || !window.bm.resize) return;
    // body.getBoundingClientRect() reflects the actual rendered height after
    // display:none changes; scrollHeight can be stale on some platforms.
    const h = Math.ceil(document.body.getBoundingClientRect().height);
    window.bm.resize(h);
  });
}

function setStatus(state, text) {
  const dot = $('status-dot');
  dot.classList.remove('online', 'offline', 'connecting');
  dot.classList.add(state);
  $('status-text').textContent = text;
}

async function fetchJSON(path) {
  const res = await fetch(API_BASE + path);
  if (!res.ok) {
    const body = await res.text().catch(() => '');
    throw new Error(`${res.status} ${res.statusText}: ${body.slice(0, 120)}`);
  }
  return res.json();
}

async function refreshStatus() {
  try {
    const cur = await fetchJSON('/api/current');
    setStatus('online', `connected · ${new Date(cur.ts * 1000).toLocaleTimeString()}`);
  } catch {
    setStatus('connecting', 'waiting for first samples…');
  }
}

async function refreshToday() {
  try {
    const u = await fetchJSON('/api/usage?range=today');
    setOdo($('today-val'), formatBytes((u.download_bytes || 0) + (u.upload_bytes || 0)));
    $('today-sub').innerHTML = `↓ ${formatBytes(u.download_bytes)} · ↑ ${formatBytes(u.upload_bytes)}`;
  } catch {
    setOdo($('today-val'), '—');
    $('today-sub').textContent = '';
  }
}

async function refreshLast3h() {
  try {
    const now = Math.floor(Date.now() / 1000);
    const from = now - 3 * 3600;
    const u = await fetchJSON(`/api/usage?from=${from}&to=${now}`);
    setOdo($('last3h-val'), formatBytes((u.download_bytes || 0) + (u.upload_bytes || 0)));
    $('last3h-sub').innerHTML = `↓ ${formatBytes(u.download_bytes)} · ↑ ${formatBytes(u.upload_bytes)}`;
  } catch {
    setOdo($('last3h-val'), '—');
    $('last3h-sub').textContent = '';
  }
}

function buildRangeURL() {
  const sel = $('range-sel').value;
  if (sel === 'custom') {
    const f = dtLocalToUnix($('from-date').value);
    const t = dtLocalToUnix($('to-date').value);
    if (!f || !t || f >= t) return null;
    return `/api/usage?from=${f}&to=${t}`;
  }
  if (sel === 'yesterday') {
    const now = new Date();
    const start = new Date(now); start.setDate(now.getDate() - 1); start.setHours(0,0,0,0);
    const end = new Date(now); end.setHours(0,0,0,0);
    return `/api/usage?from=${Math.floor(start.getTime()/1000)}&to=${Math.floor(end.getTime()/1000)}`;
  }
  return `/api/usage?range=${sel}`;
}

async function refreshRange() {
  if ($('picker').classList.contains('collapsed')) return;
  const url = buildRangeURL();
  if (!url) {
    setOdo($('range-val'), '—');
    $('range-sub').textContent = 'pick a valid range';
    return;
  }
  try {
    const u = await fetchJSON(url);
    setOdo($('range-val'), formatBytes((u.download_bytes || 0) + (u.upload_bytes || 0)));
    $('range-sub').innerHTML = `↓ ${formatBytes(u.download_bytes)} &nbsp;·&nbsp; ↑ ${formatBytes(u.upload_bytes)}`;
  } catch (e) {
    setOdo($('range-val'), '—');
    $('range-sub').textContent = e.message;
  }
}

// dtLocalToUnix parses a `<input type="datetime-local">` value ("YYYY-MM-DDTHH:MM")
// as a local time and returns unix seconds.
function dtLocalToUnix(s) {
  if (!s) return null;
  const d = new Date(s);
  if (isNaN(d.getTime())) return null;
  return Math.floor(d.getTime() / 1000);
}

function pad(n) { return String(n).padStart(2, '0'); }
function dtLocalNow(offsetMinutes = 0) {
  const d = new Date();
  d.setMinutes(d.getMinutes() + offsetMinutes);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function onRangeChange() {
  const isCustom = $('range-sel').value === 'custom';
  $('custom-inputs').classList.toggle('hidden', !isCustom);
  refreshRange();
  autosize();
}

function togglePicker() {
  const picker = $('picker');
  const expanded = picker.classList.toggle('collapsed') === false;
  $('expand-btn').classList.toggle('open', expanded);
  $('expand-lbl').textContent = expanded ? 'Hide ranges' : 'Compare ranges';
  if (expanded) refreshRange();
  autosize();
}

async function refreshAll() {
  await refreshStatus();
  await refreshToday();
  await refreshLast3h();
  await refreshRange();
}

async function init() {
  if (window.bm && window.bm.apiBase) {
    try { API_BASE = await window.bm.apiBase(); } catch {}
  }
  $('btn-close').addEventListener('click', () => window.bm && window.bm.close());
  $('btn-min').addEventListener('click', () => window.bm && window.bm.minimize());
  $('expand-btn').addEventListener('click', togglePicker);
  $('range-sel').addEventListener('change', onRangeChange);
  $('calc-btn').addEventListener('click', refreshRange);
  $('from-date').value = dtLocalNow(-7 * 24 * 60);
  $('to-date').value = dtLocalNow(0);

  await refreshAll();
  autosize();
  setInterval(refreshStatus, 5000);
  setInterval(() => { refreshToday(); refreshLast3h(); refreshRange(); }, 30000);
}

document.addEventListener('DOMContentLoaded', init);
