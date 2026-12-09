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

const clickTextJS = `(needle, requestedIndex, allowGlobalMenu) => {
  const lc = (needle || '').trim().toLowerCase();
  if (!lc) return { clicked: false, matches: 0, via: '' };
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    for (let cur = el; cur && cur.nodeType === 1; cur = cur.parentElement) {
      const s = getComputedStyle(cur);
      if (s.visibility === 'hidden' || s.display === 'none' || parseFloat(s.opacity) === 0) {
        return false;
      }
    }
    return true;
  };
  const visibleAriaLabels = (el) => {
    const out = [];
    const own = (el.getAttribute('aria-label') || '').trim();
    if (own) out.push(own);
    for (const d of el.querySelectorAll('[aria-label]')) {
      if (!isVisible(d)) continue;
      const lbl = (d.getAttribute('aria-label') || '').trim();
      if (lbl) out.push(lbl);
    }
    return out;
  };
  const destructiveNeedles = [
    'reset business profile',
    'delete business',
    'delete account',
    'delete business profile',
  ];
  const isDestructive = (el, extraLabels) => {
    const parts = [el.innerText || ''].concat(visibleAriaLabels(el), extraLabels || []);
    const t = parts.join(' ').toLowerCase();
    return destructiveNeedles.some(d => t.includes(d));
  };
  const isGlobalOverflow = (el, extraLabels) => {
    const r = el.getBoundingClientRect();
    const inTopBar = r.y < 88 && r.x > Math.max(200, window.innerWidth - 220);
    const inHeader = !!el.closest('header, mat-toolbar, [role="banner"]');
    if (!inTopBar && !inHeader) return false;
    const t = (el.innerText || '').trim().toLowerCase();
    const a = visibleAriaLabels(el).concat(extraLabels || []).join(' ').trim().toLowerCase();
    return t === 'more_vert' || t === 'more' || a.includes('more') || a.includes('account') || a.includes('settings') || a.includes('menu');
  };
  const describe = (entry, idx) => {
    const el = entry.el;
    const r = el.getBoundingClientRect();
    const aria = (el.getAttribute('aria-label') || '').trim() || (entry.labels[0] || '');
    return {
      index: idx,
      tag: el.tagName.toLowerCase(),
      text: (el.innerText || '').trim().replace(/\s+/g, ' ').slice(0, 80),
      aria: aria.slice(0, 80),
      x: Math.round(r.x),
      y: Math.round(r.y),
    };
  };
  const pickFrom = (entries, via) => {
    let filtered = entries;
    let blockedGlobal = 0;
    let blockedDestructive = 0;
    if (!allowGlobalMenu) {
      filtered = entries.filter(entry => {
        if (isDestructive(entry.el, entry.labels)) {
          blockedDestructive++;
          return false;
        }
        if (isGlobalOverflow(entry.el, entry.labels)) {
          blockedGlobal++;
          return false;
        }
        return true;
      });
    }
    if (filtered.length === 0) {
      if (blockedDestructive > 0) {
        return { clicked: false, matches: entries.length, blocked: 'destructive', via };
      }
      if (blockedGlobal > 0) {
        return { clicked: false, matches: entries.length, blocked: 'global-menu', via };
      }
      return null;
    }
    // Sort shortest text first for deterministic ordering, then top-to-bottom / left-to-right.
    filtered.sort((a, b) => {
      const dl = (a.el.innerText || '').trim().length - (b.el.innerText || '').trim().length;
      if (dl !== 0) return dl;
      const ra = a.el.getBoundingClientRect();
      const rb = b.el.getBoundingClientRect();
      if (Math.abs(ra.y - rb.y) > 8) return ra.y - rb.y;
      return ra.x - rb.x;
    });
    if (requestedIndex >= 0) {
      if (requestedIndex >= filtered.length) {
        return {
          clicked: false,
          matches: filtered.length,
          out_of_range: true,
          candidates: filtered.slice(0, 10).map(describe),
          via,
        };
      }
      const el = filtered[requestedIndex].el;
      el.scrollIntoView({ block: 'center', inline: 'center' });
      el.click();
      return { clicked: true, matches: filtered.length, index: requestedIndex, via };
    }
    if (filtered.length === 1) {
      filtered[0].el.scrollIntoView({ block: 'center', inline: 'center' });
      filtered[0].el.click();
      return { clicked: true, matches: 1, index: 0, via };
    }
    // If multiple elements match by substring, allow a unique exact text/aria match.
    const exact = filtered.filter(entry => {
      const t = (entry.el.innerText || '').trim().toLowerCase();
      const a = (entry.el.getAttribute('aria-label') || '').trim().toLowerCase();
      return t === lc || a === lc || entry.labels.some(l => l.trim().toLowerCase() === lc);
    });
    if (exact.length === 1) {
      exact[0].el.scrollIntoView({ block: 'center', inline: 'center' });
      exact[0].el.click();
      return { clicked: true, matches: filtered.length, index: filtered.indexOf(exact[0]), via: via + '-exact' };
    }
    return {
      clicked: false,
      ambiguous: true,
      matches: filtered.length,
      candidates: filtered.slice(0, 10).map(describe),
      via,
    };
  };

  // Pass 1: combine standard interactive text matches AND visible aria-label matches,
  // requiring the matched element itself to be visible and resolving to its owning control
  // while preserving matched descendant labels for guard and exact-match checks.
  const controlSel = "button, a, [role='button'], [role='tab'], [role='menuitem'], [role='option']";
  const toControl = (el) => (el && el.closest ? (el.closest(controlSel) || el) : el);
  const combinedMap = new Map();
  const combined = [];
  const addUnique = (matchedEl, matchedLabel) => {
    if (!matchedEl || !isVisible(matchedEl)) return;
    const ctrl = toControl(matchedEl);
    if (!ctrl || !isVisible(ctrl)) return;
    let entry = combinedMap.get(ctrl);
    if (!entry) {
      entry = { el: ctrl, labels: [] };
      combinedMap.set(ctrl, entry);
      combined.push(entry);
    }
    if (matchedLabel && !entry.labels.includes(matchedLabel)) {
      entry.labels.push(matchedLabel);
    }
  };
  for (const el of document.querySelectorAll(controlSel)) {
    if ((el.innerText || '').toLowerCase().includes(lc)) addUnique(el, '');
  }
  for (const el of document.querySelectorAll('[aria-label]')) {
    const rawLabel = (el.getAttribute('aria-label') || '').trim();
    if (rawLabel.toLowerCase().includes(lc)) addUnique(el, rawLabel);
  }
  if (combined.length > 0) {
    const r = pickFrom(combined, 'interactive-or-aria');
    if (r) return r;
  }

  // Pass 2: fallback — visible elements containing text walked up to clickable ancestors,
  // routed through pickFrom so requestedIndex and ambiguity/destructive guards still apply.
  const fallbackTargets = [];
  const seenTargets = new Set();
  for (const el of document.querySelectorAll('*')) {
    const txt = el.innerText;
    if (!txt || !txt.toLowerCase().includes(lc)) continue;
    if (!isVisible(el)) continue;
    let cur = el;
    let target = el;
    for (let i = 0; i < 6 && cur; i++, cur = cur.parentElement) {
      const s = getComputedStyle(cur);
      if (s.cursor === 'pointer' || cur.onclick || cur.getAttribute('role') === 'button') {
        target = cur;
        break;
      }
    }
    if (!seenTargets.has(target) && isVisible(target)) {
      seenTargets.add(target);
      fallbackTargets.push({ el: target, labels: [] });
    }
  }
  if (!fallbackTargets.length) return { clicked: false, matches: 0, via: '' };
  const fr = pickFrom(fallbackTargets, 'js-fallback');
  return fr || { clicked: false, matches: 0, via: '' };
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

const busyCheckJS = `(phrases, includeSidebar) => {
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none' && s.opacity !== '0';
  };
  const inSidebar = (el) => !!el.closest('nav, [role="navigation"], mat-sidenav, mat-nav-list, aside');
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
    if (!includeSidebar && inSidebar(el)) continue;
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
    if (!includeSidebar && inSidebar(el)) continue;
    const txt = (el.innerText || '').trim().toLowerCase();
    if (!txt || txt.length > 140) continue;
    for (const p of phrases) {
      if (txt.includes(p)) return true;
    }
  }
  return false;
}`

const sidebarCatalogBusyJS = `() => {
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none' && s.opacity !== '0';
  };
  for (const nav of document.querySelectorAll('nav, [role="navigation"], mat-sidenav, mat-nav-list, aside')) {
    if (!isVisible(nav)) continue;
    const t = (nav.innerText || '').toLowerCase();
    if (t.includes('catalog') && t.includes('generating')) return true;
  }
  return false;
}`

const detectFailureBannerJS = `(phrases) => {
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    const s = getComputedStyle(el);
    return s.visibility !== 'hidden' && s.display !== 'none' && s.opacity !== '0';
  };
  const sel = [
    '[role="alert"]',
    'mat-snack-bar-container',
    '.mat-mdc-snack-bar-container',
    '.cdk-overlay-pane [role="dialog"]',
    '[class*="error" i]',
    '[class*="toast" i]',
    '[class*="banner" i]',
    '[class*="empty-state" i]',
  ].join(',');
  for (const el of document.querySelectorAll(sel)) {
    if (!isVisible(el)) continue;
    // Skip marketing creative cards/textareas so user copy never triggers false failure detection.
    if (el.closest('textarea, [contenteditable="true"]')) continue;
    const txt = (el.innerText || '').trim();
    if (!txt || txt.length > 260) continue;
    const lc = txt.toLowerCase();
    for (const p of phrases) {
      if (lc.includes(p)) {
        return { failed: true, message: txt.slice(0, 200) };
      }
    }
  }
  return { failed: false, message: '' };
}`

const listImagesJS = `(minPx) => {
  const isVisible = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    for (let cur = el; cur && cur.nodeType === 1; cur = cur.parentElement) {
      const s = getComputedStyle(cur);
      if (s.visibility === 'hidden' || s.display === 'none' || parseFloat(s.opacity) === 0) {
        return false;
      }
    }
    return true;
  };
  return Array.from(document.images)
    .filter(i => isVisible(i) && i.naturalWidth >= minPx && i.naturalHeight >= minPx)
    .map(i => ({
      src: i.currentSrc || i.src || '',
      alt: i.alt || '',
      width: i.naturalWidth || 0,
      height: i.naturalHeight || 0,
      in_sidebar: !!i.closest('nav, [role="navigation"], mat-sidenav, mat-nav-list, aside, header, mat-toolbar'),
    }));
}`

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
