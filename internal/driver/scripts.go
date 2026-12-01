package driver

const snapshotJS = `() => {
  const out = [];
  const seen = new Set();
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return null;
    const s = getComputedStyle(el);
    if (s.visibility === 'hidden' || s.display === 'none' || s.opacity === '0') return null;
    return r;
  };
  const push = (el, kind) => {
    if (seen.has(el)) return;
    const r = isVisible(el);
    if (!r) return;
    seen.add(el);
    out.push({
      kind,
      tag: el.tagName.toLowerCase(),
      text: (el.innerText || el.value || el.placeholder || '').trim().slice(0, 140),
      aria: el.getAttribute('aria-label') || '',
      ph: el.getAttribute('placeholder') || '',
      x: Math.round(r.x),
      y: Math.round(r.y),
      w: Math.round(r.width),
      h: Math.round(r.height),
    });
  };
  document.querySelectorAll(
    "button,a,input,textarea,select,[role=button],[role=link],[role=textbox],[role=tab],[contenteditable=true],[tabindex='0']"
  ).forEach(e => push(e, 'ui'));
  // Also surface clickable cards/containers (e.g. Pomelli Angular div.*-button cards)
  document.querySelectorAll("div,section,article,li").forEach(el => {
    if (seen.has(el)) return;
    if (el.querySelector("button, a, input, textarea, select")) return;
    const s = getComputedStyle(el);
    const cls = (typeof el.className === 'string' ? el.className : '').toLowerCase();
    const isCardLike = s.cursor === 'pointer' || cls.includes('button');
    if (!isCardLike) return;
    const txt = (el.innerText || '').trim();
    if (!txt || txt.length > 200) return;
    if (el.parentElement) {
      const pCls = (typeof el.parentElement.className === 'string' ? el.parentElement.className : '').toLowerCase();
      if (getComputedStyle(el.parentElement).cursor === 'pointer' || pCls.includes('button')) return;
    }
    push(el, 'card');
  });
  document.querySelectorAll("h1,h2,h3,[role=heading]").forEach(e => push(e, 'h'));
  return { url: location.href, title: document.title, els: out.slice(0, 200) };
}`

const clickTextJS = `(needle) => {
  const lc = (needle || '').toLowerCase();
  if (!lc) return { clicked: false, matches: 0, via: '' };
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none' && s.opacity !== '0';
  };

  // Pass 1: standard interactive elements matching visible text
  const primary = Array.from(document.querySelectorAll(
    "button, a, [role='button'], [role='tab'], [role='menuitem'], [role='option']"
  )).filter(el => isVisible(el) && ((el.innerText || '').toLowerCase().includes(lc)));
  if (primary.length > 0) {
    primary.sort((a, b) => (a.innerText || '').length - (b.innerText || '').length);
    primary[0].scrollIntoView({ block: 'center', inline: 'center' });
    primary[0].click();
    return { clicked: true, matches: primary.length, via: 'interactive-text' };
  }

  // Pass 2: visible elements matching aria-label (no CSS selector interpolation)
  const ariaMatches = Array.from(document.querySelectorAll('[aria-label]')).filter(el => {
    if (!isVisible(el)) return false;
    const label = (el.getAttribute('aria-label') || '').toLowerCase();
    return label.includes(lc);
  });
  if (ariaMatches.length > 0) {
    ariaMatches[0].scrollIntoView({ block: 'center', inline: 'center' });
    ariaMatches[0].click();
    return { clicked: true, matches: ariaMatches.length, via: 'aria-label' };
  }

  // Pass 3: any visible element containing the text -> walk up to clickable ancestor
  const all = [];
  for (const el of document.querySelectorAll('*')) {
    const txt = el.innerText;
    if (!txt || !txt.toLowerCase().includes(lc)) continue;
    if (!isVisible(el)) continue;
    all.push({ el, len: txt.length });
  }
  if (!all.length) return { clicked: false, matches: 0, via: '' };
  all.sort((a, b) => a.len - b.len);
  let cur = all[0].el;
  let target = cur;
  for (let i = 0; i < 6 && cur; i++, cur = cur.parentElement) {
    const s = getComputedStyle(cur);
    if (s.cursor === 'pointer' || cur.onclick || cur.getAttribute('role') === 'button') {
      target = cur;
      break;
    }
  }
  target.scrollIntoView({ block: 'center', inline: 'center' });
  target.click();
  return { clicked: true, matches: 1, via: 'js-fallback' };
}`

const focusInputJS = `(customSel) => {
  const sel = customSel || "input, textarea, [contenteditable='true'], [role='textbox']";
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    if (s.visibility === 'hidden' || s.display === 'none' || s.opacity === '0') return false;
    if (el.disabled) return false;
    if (el.tagName === 'INPUT' && ['hidden', 'checkbox', 'radio', 'file', 'submit', 'button'].includes((el.type || '').toLowerCase())) {
      return false;
    }
    return true;
  };
  for (const el of document.querySelectorAll(sel)) {
    if (!isVisible(el)) continue;
    el.scrollIntoView({ block: 'center', inline: 'center' });
    el.focus();
    el.click();
    const isContentEditable = !!el.isContentEditable;
    return { found: true, tag: el.tagName.toLowerCase(), isContentEditable };
  }
  return { found: false, tag: '', isContentEditable: false };
}`

const setInputValueJS = `(customSel, value) => {
  const sel = customSel || "input, textarea, [contenteditable='true'], [role='textbox']";
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    if (s.visibility === 'hidden' || s.display === 'none' || s.opacity === '0') return false;
    if (el.disabled) return false;
    if (el.tagName === 'INPUT' && ['hidden', 'checkbox', 'radio', 'file', 'submit', 'button'].includes((el.type || '').toLowerCase())) {
      return false;
    }
    return true;
  };
  for (const el of document.querySelectorAll(sel)) {
    if (!isVisible(el)) continue;
    el.focus();
    if (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') {
      const proto = el.tagName === 'INPUT' ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
      const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
      if (setter) setter.call(el, value);
      else el.value = value;
      el.dispatchEvent(new Event('input', { bubbles: true }));
      el.dispatchEvent(new Event('change', { bubbles: true }));
      return { ok: true, mode: 'native-setter' };
    }
    return { ok: false, mode: 'needs-keyboard' };
  }
  return { ok: false, mode: 'not-found' };
}`

const busyCheckJS = `(phrases) => {
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none' && s.opacity !== '0';
  };
  const progressSel = [
    '[role="progressbar"]',
    '[aria-busy="true"]',
    'mat-spinner',
    'mat-progress-bar',
    'mat-progress-spinner',
    '[class*="spinner" i]',
    '[class*="skeleton" i]',
    'app-shimmer-loader',
    '[class*="shimmer-loader" i]',
  ].join(',');
  for (const el of document.querySelectorAll(progressSel)) {
    if (!isVisible(el)) continue;
    // Ignore static/completed determinate meters (e.g. Pomelli's "100% complete" profile bar)
    const mode = (el.getAttribute('mode') || '').toLowerCase();
    const now = el.getAttribute('aria-valuenow');
    const max = el.getAttribute('aria-valuemax') || '100';
    if (mode === 'determinate' || (now !== null && now === max)) continue;
    return true;
  }
  const statusSel = '[role="status"], [aria-live], button, [class*="loading" i], [class*="status" i], [class*="progress" i]';
  for (const el of document.querySelectorAll(statusSel)) {
    if (!isVisible(el)) continue;
    const txt = (el.innerText || '').trim().toLowerCase();
    if (!txt || txt.length > 140) continue;
    for (const p of phrases) {
      if (txt.includes(p)) return true;
    }
  }
  return false;
}`

const listImagesJS = `(minPx) => Array.from(document.images)
  .filter(i => i.naturalWidth >= minPx && i.naturalHeight >= minPx)
  .map(i => i.currentSrc || i.src)`

const accountAvatarAriaJS = `() => {
  const selectors = [
    'a[href*="accounts.google.com/SignOutOptions"][aria-label]',
    'a[role="button"][aria-label*="Google"]',
    'button[aria-label*="Google"]',
    'a[href*="accounts.google.com"][aria-label]'
  ];
  const labels = [];
  const seen = new Set();
  for (const sel of selectors) {
    for (const el of document.querySelectorAll(sel)) {
      const label = (el.getAttribute('aria-label') || '').trim();
      if (label && !seen.has(label)) {
        seen.add(label);
        labels.push(label);
      }
    }
  }
  return labels;
}`

const pageSignalsJS = `() => {
  const isVis = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none' && s.opacity !== '0';
  };
  // Pomelli's workspace sidebar uses Material icon ligatures (language-independent)
  // alongside section labels. Checking for these avoids false positives on generic header navs.
  const workspaceMarkers = [
    'smart_campaign',
    'camera_filter_auto',
    'book_5',
    'genetics',
    'campaigns',
    'photoshoot',
    'brand book',
  ];
  const hasWorkspaceNav = Array.from(document.querySelectorAll('nav, [role="navigation"], mat-sidenav, mat-nav-list'))
    .some(el => {
      if (!isVis(el)) return false;
      const t = (el.innerText || '').toLowerCase();
      let hits = 0;
      for (const m of workspaceMarkers) {
        if (t.includes(m)) hits++;
      }
      return hits >= 2;
    });
  // Exclude textareas inside feedback/dialog overlays.
  const hasCampaignTextarea = Array.from(document.querySelectorAll('textarea'))
    .some(el => isVis(el) && !el.closest('[role="dialog"], .cdk-overlay-pane'));

  // Clear previous onboarding-input tags, then tag the exact website input we detect
  // so ExtractDNA fills the identical element.
  for (const prev of document.querySelectorAll('[data-pomelli-onboarding-input]')) {
    prev.removeAttribute('data-pomelli-onboarding-input');
  }
  let hasOnboardingInput = false;
  for (const el of document.querySelectorAll('input')) {
    if (!isVis(el) || el.disabled) continue;
    const t = (el.type || 'text').toLowerCase();
    if (!['text', 'url', 'search', ''].includes(t)) continue;
    const ph = (el.getAttribute('placeholder') || '').toLowerCase();
    const aria = (el.getAttribute('aria-label') || '').toLowerCase();
    const isWebsiteInput = t === 'url' ||
      ph.includes('www.') ||
      ph.includes('http') ||
      ph.includes('website') ||
      ph.includes('example') ||
      aria.includes('website') ||
      aria.includes('url');
    if (isWebsiteInput) {
      el.setAttribute('data-pomelli-onboarding-input', '1');
      hasOnboardingInput = true;
      break;
    }
  }
  return {
    has_workspace_ui: hasWorkspaceNav || (hasCampaignTextarea && !hasOnboardingInput),
    has_onboarding_input: hasOnboardingInput,
  };
}`

const fetchInPageJS = `async (url) => {
  const resp = await fetch(url, { credentials: 'include' });
  if (!resp.ok) {
    return { ok: false, status: resp.status, contentType: resp.headers.get('content-type') || '', b64: '' };
  }
  const buf = await resp.arrayBuffer();
  const bytes = new Uint8Array(buf);
  let binary = '';
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return {
    ok: true,
    status: resp.status,
    contentType: resp.headers.get('content-type') || '',
    b64: btoa(binary),
  };
}`
