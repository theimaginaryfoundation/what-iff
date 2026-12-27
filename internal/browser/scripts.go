package browser

// Scripts run in an isolated world: they see the page's document, and the page can't see them or
// change the functions they use.

// describeJS returns the Element a node belongs to. A click on the text inside a button is a
// click on the button, so it looks outward for the nearest control. Controls further out get the
// click as well, so what they say counts too.
const describeJS = `function () {
  const controls = 'a[href],button,input,select,textarea,summary,label,option,[role=button],[role=link],[role=menuitem],[role=checkbox],[role=radio],[role=switch],[role=tab],[role=option],[role=combobox],[role=textbox],[role=searchbox],[contenteditable=""],[contenteditable=true],[onclick]';
  const start = this.nodeType === 1 ? this : this.parentElement;
  if (!start) return { opaque: true };
  if (/^(iframe|canvas|object|embed)$/i.test(start.tagName)) return { tag: start.tagName.toLowerCase(), opaque: true, name: start.title || '' };
  const up = e => e.assignedSlot || e.parentElement || (e.getRootNode() || {}).host || null;
  const chain = [];
  for (let e = start; e && chain.length < 400; e = up(e)) chain.push(e);
  let el = chain.find(e => e.matches(controls));
  // Not marked up as a control: it is one if it looks pressable, and otherwise part of the page.
  const plain = !el && getComputedStyle(start).cursor !== 'pointer';
  el = el || start;
  if (el.tagName === 'LABEL' && el.control) el = el.control;
  const tag = el.tagName.toLowerCase();
  const text = v => (v || '').replace(/\s+/g, ' ').trim();
  const labelOf = e => {
    const by = (e.getAttribute('aria-labelledby') || '').split(/\s+/).filter(Boolean)
      .map(id => e.getRootNode().getElementById && e.getRootNode().getElementById(id)).filter(Boolean).map(n => n.innerText).join(' ');
    return text(by || e.getAttribute('aria-label') || (e.labels && [...e.labels].map(l => l.innerText).join(' ')) || e.placeholder || '');
  };
  const secret = e => {
    if (!e.matches || !e.matches('input,textarea,[contenteditable]')) return false;
    if (e.type === 'password') return true;
    const auto = (e.getAttribute('autocomplete') || '').toLowerCase();
    if (/\bcc-|one-time-code|current-password|new-password/.test(auto)) return true;
    const words = s => text(s).normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/([a-z])([A-Z])/g, '$1 $2').replace(/[_\-.\[\]:*/]+/g, ' ').toLowerCase().trim();
    const label = words([labelOf(e), e.placeholder, e.title].join(' ')), own = words([e.name, e.id].join(' ')), hay = own + ' ' + label;
    if (/\b(pass ?words?|passwd|pwd|passcode|pass ?phrase|pin( ?code| number)?|card ?(number|no|num|nr)|cc ?(number|num|no|csc|cvc|cvv)|cvv2?|cvc2?|csc|security (code|number)|otp|totp|2fa|mfa|ssn|social (security|insurance)|national insurance|tax ?(id|number|payer)|passport|driver'?s? licen[cs]e|iban|routing|sort code|account (number|no)|bank account|id (number|no|card)|identity (number|card|no)|(national|government|state|citizen|personal) id|cpf|cnpj|aadhaar|pan (number|card)|personnummer|nric|curp|bsn|contrasena|senha|passwort|kennwort|mot de passe|wachtwoord|parola|numero (de|di|do) (la )?(carte|carta|cartao|tarjeta)|kartennummer|kartnummer|codigo de (seguridad|seguranca|verificacion|verificacao)|code de (securite|verification|confirmation)|sicherheitscode|prufnummer)\b/.test(hay)) return true;
    if (/\bpass\b/.test(own) || /^(your )?(credit |debit |payment |bank )?card$/.test(label) || /\bdigit \d/.test(label)) return true;
    if (e.tagName !== 'INPUT') return false;
    // A code is a secret unless it is one of the kinds that aren't: "SMS code", "enter the 6-digit code".
    if (/\bcodes?\b/.test(label.replace(/\b(post(al)?|zip|promo(tion(al)?)?|discount|coupon|voucher|offer|country|area|dial(ing)?|phone|booking|product|item|style|referral|invite|invitation|qr|bar|source|dress|error|colou?r|tracking|reference|airport|station|language|currency|class|course|department|store|branch) codes?\b/g, ''))) return true;
    // A code split into one box for each digit.
    const boxes = e.maxLength === 1 && e.closest('form,fieldset,div:has(input[maxlength="1"] ~ input[maxlength="1"]),div:has(> * > input[maxlength="1"])');
    return !!boxes && boxes.querySelectorAll('input[maxlength="1"]').length >= 4;
  };
  const editable = e => e.isContentEditable || e.tagName === 'TEXTAREA' || e.getAttribute('role') === 'textbox' ||
    (e.tagName === 'INPUT' && !/^(button|submit|reset|image|checkbox|radio|file|range|color|hidden)$/.test(e.type));
  const roleOf = e => e.getAttribute('role') || ({ a: 'link', button: 'button', select: 'combobox', textarea: 'textbox', summary: 'button' })[tag] ||
    (tag === 'input' ? ({ submit: 'button', button: 'button', reset: 'button', image: 'button', checkbox: 'checkbox', radio: 'radio', range: 'slider', search: 'searchbox', file: 'file upload' })[e.type] || 'textbox' : '');
  const form = el.form || el.closest('form');
  const searchy = e => !!e && e.tagName !== 'TEXTAREA' && (e.type === 'search' || /^search/.test(e.getAttribute('role') || '') || /^(q|query|search|keywords?)$/i.test(e.getAttribute('name') || ''));
  // A field of the form can be called "elements" or "method" and hide the form's own, so ask the prototypes.
  const formElements = Object.getOwnPropertyDescriptor(HTMLFormElement.prototype, 'elements').get;
  const attr = (e, name) => (Element.prototype.getAttribute.call(e, name) || '').toLowerCase();
  const inputs = form ? [...formElements.call(form)].filter(e => e.matches('input,select,textarea') && e.type !== 'hidden') : [];
  const typed = inputs.filter(editable);
  const post = !!form && (attr(el, 'formmethod') || attr(form, 'method')) === 'post';
  // A search form asks one thing and changes nothing.
  const searchForm = !!form && !post && typed.length === 1 && typed[0].tagName === 'INPUT' && !secret(typed[0]) &&
    (attr(form, 'role') === 'search' || !!Element.prototype.closest.call(form, '[role=search],search') || searchy(typed[0]));
  const sends = e => (e.tagName === 'BUTTON' && e.type === 'submit' && !!e.form) || (e.tagName === 'INPUT' && /^(submit|image)$/.test(e.type) && !!e.form);
  const isSecret = secret(el);
  const isButtonInput = e => e.tagName === 'INPUT' && /^(submit|button|reset|image)$/.test(e.type);
  const shown = e => e.type === 'checkbox' || e.type === 'radio' ? (e.checked ? 'yes' : '') :
    e.tagName === 'SELECT' ? [...e.selectedOptions].map(o => text(o.textContent)).join(', ') : text(e.isContentEditable ? e.innerText : e.value);
  const inner = e => editable(e) || e.tagName === 'SELECT' ? '' : text(e.innerText);
  const picture = e => { const i = e.querySelector('img[alt]'), t = e.querySelector('svg title'); return text((i && i.alt) || (t && t.textContent) || ''); };
  const nameOf = e => labelOf(e) || (isButtonInput(e) ? text(e.value || e.alt) : '') || inner(e) || text(e.title) || picture(e);
  // Everything the control says of itself, and what those around it say: a label can hide the text.
  const says = [labelOf(el), isButtonInput(el) ? text(el.value) : '', isButtonInput(el) ? text(el.alt) : '', text(el.title), inner(el).slice(0, 300), picture(el)];
  let submits = sends(el);
  const outer = chain.slice(chain.indexOf(el) + 1);
  for (const e of outer) {
    if (e === document.body || e === document.documentElement) break;
    if (e.tagName !== 'FORM' && (e.matches(controls) || plain || getComputedStyle(e).cursor === 'pointer')) {
      if (e.matches(controls) && e.tagName !== 'LABEL') submits = submits || sends(e);
      const t = inner(e);
      says.push(labelOf(e), t.length <= 80 ? t : '');
    }
    if (says.length > 40) break;
  }
  // What pressing it may send: its form, or outside a form what is written nearby, or anywhere.
  let filled = inputs;
  if (!form && !plain) {
    const written = root => [...root.querySelectorAll('input,textarea,[contenteditable=""],[contenteditable=true]')].filter(e => editable(e) && shown(e));
    filled = [];
    for (const e of outer) if (e !== document.documentElement && (filled = written(e)).length) break;
  }
  filled = filled.filter(e => e !== el && shown(e));
  const whole = [shown(el)].concat(filled.map(e => secret(e) ? '' : labelOf(e) + '\u0000' + shown(e))).join('\u0001');
  let h1 = 0xdeadbeef, h2 = 0x41c6ce57;
  for (let i = 0; i < whole.length; i++) {
    const c = whole.charCodeAt(i);
    h1 = Math.imul(h1 ^ c, 2654435761); h2 = Math.imul(h2 ^ c, 1597334677);
  }
  const cut = (v, n) => v.length > n ? v.slice(0, n) + '… (' + (v.length - n) + ' more characters)' : v;
  const href = el.href && typeof el.href === 'string' ? el.href : '';
  return {
    tag, type: el.type || '', role: roleOf(el), secret: isSecret, editable: editable(el), plain,
    name: plain ? nameOf(el).slice(0, 80) : nameOf(el).slice(0, 200), says: [...new Set(says.filter(Boolean))],
    href: href.slice(0, 500),
    navigates: tag === 'a' && /^https?:/.test(href) && !/^#/.test(el.getAttribute('href')) && href.split('#')[0] !== location.href.split('#')[0] && !el.hasAttribute('onclick') && roleOf(el) === 'link',
    disabled: !!el.disabled || el.getAttribute('aria-disabled') === 'true',
    value: isSecret ? '' : editable(el) ? cut(shown(el), 2000) : '',
    submits, inForm: !!form, search: searchForm || (editable(el) && searchy(el) && !form),
    lang: document.documentElement.lang || '',
    fields: filled.slice(0, 40).map(e => ({ label: (labelOf(e) || e.getAttribute('name') || (e.isContentEditable ? 'Text' : e.type)).slice(0, 80), secret: secret(e), value: secret(e) ? '' : cut(shown(e), 2000) })),
    moreFields: Math.max(0, filled.length - 40), digest: whole.length + ':' + (h1 >>> 0) + ':' + (h2 >>> 0),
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

// typeJS puts text in a field, in place of what it holds or after it. Focusing, checking where the
// focus went and typing are one step, so a page can't move the text to another field in between.
const typeJS = `function (words, append) {
  this.scrollIntoView({ block: 'center', behavior: 'instant' });
  this.focus();
  let active = document.activeElement;
  while (active && active.shadowRoot && active.shadowRoot.activeElement) active = active.shadowRoot.activeElement;
  if (active !== this && !this.contains(active)) return { elsewhere: true };
  // These show a picker, and take a whole value or none.
  const formats = { date: 'YYYY-MM-DD', time: 'HH:MM (24 hours)', month: 'YYYY-MM', week: 'YYYY-Www', 'datetime-local': 'YYYY-MM-DDTHH:MM' };
  const format = this.tagName === 'INPUT' && formats[this.type];
  if (format) {
    this.value = words;
    this.dispatchEvent(new Event('input', { bubbles: true }));
    this.dispatchEvent(new Event('change', { bubbles: true }));
    return words && !this.value ? { format } : {};
  }
  if (this.isContentEditable) { const s = getSelection(); s.selectAllChildren(this); if (append) s.collapseToEnd(); }
  else if (this.select && !append) this.select();
  else if (this.setSelectionRange) { try { this.setSelectionRange(this.value.length, this.value.length); } catch {} }
  document.execCommand(words ? 'insertText' : 'delete', false, words);
  return words && !this.isContentEditable && 'value' in this && !this.value ? { empty: true } : {};
}`

// selectJS picks an option of a list by its text or value, and lists the options if none matches.
// With look it only says which it would be.
const selectJS = `function (want, look) {
  const el = this.tagName === 'OPTION' ? this.closest('select') : this;
  if (!el || el.tagName !== 'SELECT') return { notSelect: true };
  const norm = s => (s || '').replace(/\s+/g, ' ').trim().toLowerCase();
  const options = [...el.options];
  const hit = options.find(o => norm(o.textContent) === norm(want)) || options.find(o => o.value === want) ||
    options.find(o => norm(o.textContent).startsWith(norm(want)));
  if (!hit || hit.disabled) return { options: options.filter(o => !o.disabled).slice(0, 60).map(o => o.textContent.trim()) };
  if (look) return { chosen: hit.textContent.trim() };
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

// paneBinding is what paneJS tells the live view through.
const paneBinding = "__whatiffPane"

// paneJS runs in the page's own world while a person watches, and passes on what would otherwise
// stay in the browser: text the page copies (its "Copy" buttons use the browser's clipboard, which
// isn't the person's), and a right click the page doesn't handle, whose menu isn't in the picture.
const paneJS = `(() => {
  if (globalThis.__whatiffPaneOn) return;
  Object.defineProperty(globalThis, '__whatiffPaneOn', { value: true });
  const tell = m => {
    try { globalThis.` + paneBinding + `(JSON.stringify(m)); return true; } catch { return false; }
  };
  const selected = () => {
    let a = document.activeElement;
    while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement;
    if (a && /^(INPUT|TEXTAREA)$/.test(a.tagName) && a.type !== 'password' && a.selectionStart !== a.selectionEnd) return a.value.slice(a.selectionStart, a.selectionEnd);
    return String(getSelection());
  };
  const board = globalThis.Clipboard && Clipboard.prototype;
  if (board) {
    const { writeText, write } = board;
    board.writeText = function (text) {
      return tell({ type: 'copied', text: String(text) }) ? Promise.resolve() : writeText.call(this, text);
    };
    board.write = async function (items) {
      for (const item of items) {
        if (!item.types.includes('text/plain')) continue;
        if (tell({ type: 'copied', text: await (await item.getType('text/plain')).text() })) return;
      }
      return write.call(this, items);
    };
  }
  addEventListener('copy', e => {
    const text = e.defaultPrevented && e.clipboardData ? e.clipboardData.getData('text/plain') : selected();
    if (text) tell({ type: 'copied', text });
  });
  addEventListener('contextmenu', e => {
    if (e.defaultPrevented) return;
    const link = e.composedPath().find(n => n.tagName === 'A' && /^(https?|mailto):/.test(n.href));
    if (tell({ type: 'menu', text: selected(), url: link ? link.href : '' })) e.preventDefault();
  });
})()`

// selectionJS is the text selected in a frame.
const selectionJS = `(() => {
  let a = document.activeElement;
  while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement;
  if (a && /^(INPUT|TEXTAREA)$/.test(a.tagName) && a.type !== 'password' && a.selectionStart !== a.selectionEnd) return a.value.slice(a.selectionStart, a.selectionEnd);
  return String(getSelection());
})()`

// formJS describes a form's button, or its first field: what the form holds, and a digest of it.
const formJS = `function () {
  const describe = ` + describeJS + `;
  const fields = Object.getOwnPropertyDescriptor(HTMLFormElement.prototype, 'elements').get.call(this);
  const el = [...fields].find(e => /^(submit|image)$/.test(e.type)) || fields[0];
  return el ? describe.call(el) : {};
}`

// formSecretJS is whether one of a form's fields with these names takes a secret.
const formSecretJS = `function (names) {
  const describe = ` + describeJS + `;
  const fields = Object.getOwnPropertyDescriptor(HTMLFormElement.prototype, 'elements').get.call(this);
  return [...fields].some(e => (names.includes(e.name) || names.includes(e.id)) && describe.call(e).secret);
}`

// namesSecretJS is whether a field with one of these names would take a secret.
const namesSecretJS = `(() => {
  const describe = ` + describeJS + `;
  return %s.some(name => {
    const field = document.createElement('input');
    field.name = name;
    field.setAttribute('aria-label', name.replace(/([a-z])([A-Z])/g, '$1 $2').replace(/[_-]+/g, ' '));
    return describe.call(field).secret;
  });
})()`
