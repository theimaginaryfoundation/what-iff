package browser

// Scripts run in an isolated world: they see the page's document, and the page can't see them or
// change the functions they use.

// describeJS returns the Element a node belongs to. A click on the text inside a button is a
// click on the button, so it looks outward for the nearest control.
const describeJS = `function () {
  const controls = 'a[href],button,input,select,textarea,summary,label,option,[role=button],[role=link],[role=menuitem],[role=checkbox],[role=radio],[role=switch],[role=tab],[role=option],[role=combobox],[role=textbox],[role=searchbox],[contenteditable=""],[contenteditable=true],[onclick]';
  let el = this.nodeType === 1 ? this : this.parentElement;
  if (!el) return { opaque: true };
  el = el.closest(controls) || el;
  if (el.tagName === 'LABEL' && el.control) el = el.control;
  const tag = el.tagName.toLowerCase();
  if (tag === 'iframe' || tag === 'canvas' || tag === 'object' || tag === 'embed') return { tag, opaque: true, name: el.title || '' };
  const text = v => (v || '').replace(/\s+/g, ' ').trim();
  const labelOf = e => {
    const by = (e.getAttribute('aria-labelledby') || '').split(/\s+/).filter(Boolean)
      .map(id => e.getRootNode().getElementById && e.getRootNode().getElementById(id)).filter(Boolean).map(n => n.innerText).join(' ');
    return text(by || e.getAttribute('aria-label') || (e.labels && [...e.labels].map(l => l.innerText).join(' ')) || e.placeholder || '');
  };
  const secret = e => {
    if (!e.matches || !e.matches('input,textarea,[contenteditable]')) return false;
    if (e.type === 'password' || e.dataset.wasPassword === '1') return true;
    const auto = (e.getAttribute('autocomplete') || '').toLowerCase();
    if (/\bcc-|one-time-code|current-password|new-password/.test(auto)) return true;
    const hay = [e.name, e.id, labelOf(e)].join(' ').replace(/([a-z])([A-Z])/g, '$1 $2').replace(/[_\-.\[\]]+/g, ' ').toLowerCase();
    return /\b(pass ?word|passcode|pass ?phrase|pin( code)?|card ?(number|no|num)|cc ?(number|num|no)|cvv2?|cvc2?|csc|security code|verification code|one ?time (code|password)|otp|2fa|mfa|ssn|social security|national insurance|tax ?id|passport( number| no)?|driver'?s? licen[cs]e|iban|routing( number)?|sort code|account number|bank account)\b/.test(hay);
  };
  const editable = e => e.isContentEditable || e.tagName === 'TEXTAREA' || e.getAttribute('role') === 'textbox' ||
    (e.tagName === 'INPUT' && !/^(button|submit|reset|image|checkbox|radio|file|range|color|hidden)$/.test(e.type));
  const roleOf = e => e.getAttribute('role') || ({ a: 'link', button: 'button', select: 'combobox', textarea: 'textbox', summary: 'button' })[tag] ||
    (tag === 'input' ? ({ submit: 'button', button: 'button', reset: 'button', image: 'button', checkbox: 'checkbox', radio: 'radio', range: 'slider', search: 'searchbox', file: 'file upload' })[e.type] || 'textbox' : '');
  const form = el.form || el.closest('form');
  const searchy = e => !!e && (e.type === 'search' || /^search/.test(e.getAttribute('role') || '') || /^(q|query|search|keywords?)$/i.test(e.name || ''));
  const inputs = form ? [...form.elements].filter(e => e.matches('input,select,textarea') && e.type !== 'hidden') : [];
  const typed = inputs.filter(editable);
  // A search form asks one thing and changes nothing: marked as search, or a GET with one search field.
  const searchForm = !!form && typed.length <= 2 && !typed.some(secret) && form.method !== 'post' &&
    (form.getAttribute('role') === 'search' || !!form.closest('[role=search],search') || typed.some(searchy));
  const submits = !!form && ((tag === 'button' && el.type === 'submit') || (tag === 'input' && /^(submit|image)$/.test(el.type)));
  const isSecret = secret(el);
  const isButtonInput = tag === 'input' && /^(submit|button|reset|image)$/.test(el.type);
  const shown = e => e.type === 'checkbox' || e.type === 'radio' ? (e.checked ? 'yes' : '') :
    e.tagName === 'SELECT' ? [...e.selectedOptions].map(o => text(o.textContent)).join(', ') : text(e.value);
  return {
    tag, type: el.type || '', role: roleOf(el), secret: isSecret, editable: editable(el),
    name: text(labelOf(el) || (isButtonInput ? el.value || el.alt : '') || (editable(el) ? '' : el.innerText) || el.title ||
      (el.querySelector && el.querySelector('img[alt],svg title') ? (el.querySelector('img[alt]') || {}).alt || (el.querySelector('svg title') || {}).textContent : '')).slice(0, 200),
    href: el.href && typeof el.href === 'string' ? el.href.slice(0, 500) : '',
    disabled: !!el.disabled || el.getAttribute('aria-disabled') === 'true',
    value: isSecret ? '' : (editable(el) ? text(el.isContentEditable ? el.innerText : el.value) : '').slice(0, 200),
    submits, inForm: !!form, search: searchForm || (editable(el) && searchy(el) && !(form && form.method === 'post')),
    lang: document.documentElement.lang || '',
    fields: inputs.filter(e => shown(e)).slice(0, 25).map(e => ({ label: (labelOf(e) || e.name || e.type).slice(0, 80), secret: secret(e), value: secret(e) ? '' : shown(e).slice(0, 200) })),
  };
}`

// pointJS scrolls the element into view and returns where to press it, in its frame's viewport, or
// what covers it there.
const pointJS = `function () {
  const el = this.nodeType === 1 ? this : this.parentElement;
  if (!el || !el.isConnected) return { gone: true };
  el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
  const r = [...el.getClientRects()].find(r => r.width > 0 && r.height > 0);
  if (!r) return { hidden: true };
  const x = Math.min(Math.max(r.left + r.width / 2, 1), innerWidth - 1), y = Math.min(Math.max(r.top + r.height / 2, 1), innerHeight - 1);
  const root = el.getRootNode();
  const top = (root.elementFromPoint ? root : document).elementFromPoint(x, y);
  const label = top && top.closest && top.closest('label');
  const ok = top && (el === top || el.contains(top) || (label && (label.control === el || label.contains(el))) || (top.shadowRoot && top.shadowRoot.contains(el)));
  if (!ok) return { covered: top ? (top.innerText || top.tagName).replace(/\s+/g, ' ').trim().slice(0, 80) : 'something else' };
  return { x, y };
}`

// focusJS focuses a field and selects what it holds, so typing replaces it. It answers whether the
// field has the focus: a page may move it elsewhere.
const focusJS = `function (replace) {
  this.scrollIntoView({ block: 'center', behavior: 'instant' });
  this.focus();
  let active = document.activeElement;
  while (active && active.shadowRoot && active.shadowRoot.activeElement) active = active.shadowRoot.activeElement;
  if (active !== this && !this.contains(active)) return false;
  if (this.select && replace) this.select();
  else if (this.isContentEditable) { const s = getSelection(); s.selectAllChildren(this); if (!replace) s.collapseToEnd(); }
  else if (this.setSelectionRange && !replace) { try { this.setSelectionRange(this.value.length, this.value.length); } catch {} }
  return true;
}`

// selectJS picks an option of a list by its text or value, and lists the options if none matches.
const selectJS = `function (want) {
  const el = this.tagName === 'OPTION' ? this.closest('select') : this;
  if (!el || el.tagName !== 'SELECT') return { notSelect: true };
  const norm = s => (s || '').replace(/\s+/g, ' ').trim().toLowerCase();
  const options = [...el.options];
  const hit = options.find(o => norm(o.textContent) === norm(want)) || options.find(o => o.value === want) ||
    options.find(o => norm(o.textContent).startsWith(norm(want)));
  if (!hit || hit.disabled) return { options: options.filter(o => !o.disabled).slice(0, 60).map(o => o.textContent.trim()) };
  el.value = hit.value;
  hit.selected = true;
  el.dispatchEvent(new Event('input', { bubbles: true }));
  el.dispatchEvent(new Event('change', { bubbles: true }));
  return { chosen: hit.textContent.trim() };
}`

// secretRectsJS returns where to paint over a picture of the page: fields that hold a secret, and
// frames that look like a payment form (their fields can't be read from here).
const secretRectsJS = `(() => {
  const describe = ` + describeJS + `;
  const out = [];
  const visit = (root, dx, dy) => {
    for (const el of root.querySelectorAll('input,textarea,iframe')) {
      const r = el.getBoundingClientRect();
      if (r.width < 1 || r.height < 1) continue;
      let hide = false;
      if (el.tagName === 'IFRAME') {
        let doc = null;
        try { doc = el.contentDocument; } catch {}
        if (doc) { visit(doc, dx + r.left + el.clientLeft, dy + r.top + el.clientTop); continue; }
        hide = /pay|card|checkout|stripe|braintree|adyen|square|cvv|cvc/i.test([el.src, el.title, el.name].join(' '));
      } else hide = el.value && describe.call(el).secret;
      if (hide) out.push([dx + r.left, dy + r.top, r.width, r.height]);
    }
    for (const el of root.querySelectorAll('*')) if (el.shadowRoot) visit(el.shadowRoot, dx, dy);
  };
  visit(document, 0, 0);
  return out;
})()`
