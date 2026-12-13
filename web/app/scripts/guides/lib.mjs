// Reads web/app/guides (Markdown) and renders it. See guides/README.md for the authoring rules;
// this file is where they are enforced. Anything wrong is collected and reported together, and
// fails the build: a guide with a dead link or a missing screenshot never ships.
import { createHash } from "node:crypto";
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { join, posix, relative, sep } from "node:path";
import { Marked } from "marked";
import { EDITIONS, parseFrontMatter } from "./front-matter.mjs";

const SLUG = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;

export const hashOf = data => createHash("sha256").update(data).digest("hex").slice(0, 12);

const SLOT = /<!-- slot: ([a-z0-9-]+) -->([\s\S]*?)<!-- \/slot -->/g;

/**
 * Slots mark the passages that differ between editions. The text inside is the open-source
 * version; `fill(name)` returns another edition's text, or undefined to keep what is there.
 * A fill is used as written apart from its final newline, so one that starts with a blank line can
 * add rows to the end of a table.
 */
export function applySlots(body, fill) {
  const names = [];
  const text = body.replace(SLOT, (_, name, original) => {
    names.push(name);
    const replacement = fill(name);
    if (replacement === undefined) return original.replace(/^\n|\n$/g, "");
    return replacement.replace(/\n$/, "");
  });
  return { text, names };
}

const SITE_ONLY = /<!-- site-only -->([\s\S]*?)<!-- \/site-only -->/g;

export const escapeHtml = value =>
  String(value).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

export const slugify = text =>
  text
    .toLowerCase()
    .replace(/<[^>]+>/g, "")
    .replace(/&[a-z]+;|&#\d+;/g, "")
    .replace(/[^\p{L}\p{N}\s-]/gu, "")
    .trim()
    .replace(/\s+/g, "-");

/** Width and height from a PNG header. Guide images are PNGs. */
function pngSize(data, file) {
  if (data.length < 24 || data.toString("latin1", 1, 4) !== "PNG") throw new Error(`${file} is not a PNG`);
  return { width: data.readUInt32BE(16), height: data.readUInt32BE(20) };
}

// The app shows guides without Angular's sanitizer, so the only raw HTML a guide may hold is what is
// named here. Links and images are not: only the Markdown ones are checked.
const PLAIN_HTML =
  /<!--[^<>]*-->|<\/?(?:a|caption|code|div|kbd|strong|table|tbody|td|th|thead|tr)(?:\s+(?:class|colspan|id|scope)="[^"<>]*")*\s*>/g;

function checkHtml(html) {
  const rest = html.replace(PLAIN_HTML, "");
  if (rest.includes("<")) throw new Error(`HTML that guides may not use: ${rest.slice(rest.indexOf("<")).trim().slice(0, 60)} (put placeholders in backticks; see guides/README.md)`);
}

const TABLE_CAPTION = /^<!-- table: ([\s\S]*?) -->\s*$/;
const MESSAGE_TEMPLATE = /^<!-- message-template -->\s*$/;

/** Comments that describe the next block are folded into it. */
function foldMarkers(tokens) {
  const out = [];
  let pending = null;
  for (const token of tokens) {
    if (token.type === "html") {
      const caption = TABLE_CAPTION.exec(token.raw.trim());
      if (caption) {
        pending = { type: "table", key: "guideCaption", value: caption[1] };
        continue;
      }
      if (MESSAGE_TEMPLATE.test(token.raw.trim())) {
        pending = { type: "blockquote", key: "guideTemplate", value: true };
        continue;
      }
    }
    if (pending && token.type !== "space") {
      if (token.type !== pending.type) throw new Error(`a "${pending.type}" marker comment is followed by a ${token.type}`);
      token[pending.key] = pending.value;
      pending = null;
    }
    if (token.type === "list") for (const item of token.items) item.tokens = foldMarkers(item.tokens);
    else if (token.type === "blockquote") token.tokens = foldMarkers(token.tokens);
    out.push(token);
  }
  if (pending) throw new Error(`a "${pending.type}" marker comment has nothing after it`);
  return out;
}

/**
 * Renders one guide's Markdown to HTML. `resolveLink(href)` and `resolveImage(src)` turn source
 * paths into whatever the target serves.
 */
export function renderGuide(markdown, { resolveLink, resolveImage }) {
  const anchors = [];
  const headings = [];
  const marked = new Marked({ gfm: true });
  const imageTag = token => {
    const image = resolveImage(token.href);
    const alt = token.text.replace(/\\([\\`*_[\]~])/g, "$1").trim();
    if (!alt) throw new Error(`image ${token.href} needs alt text`);
    return `<img src="${escapeHtml(image.src)}" width="${image.width}" height="${image.height}" alt="${escapeHtml(alt)}" loading="lazy" />`;
  };
  marked.use({
    renderer: {
      html(token) {
        checkHtml(token.text);
        return token.text;
      },
      // Inside <kbd> and <code>, marked passes text through as it is.
      text(token) {
        if (token.escaped) checkHtml(token.text);
        return false;
      },
      heading(token) {
        let html = this.parser.parseInline(token.tokens);
        let id;
        html = html.replace(/<a id="([^"]+)"><\/a>/, (_, explicit) => {
          id = explicit;
          return "";
        });
        const base = id ?? slugify(html);
        let unique = base;
        for (let n = 1; anchors.includes(unique); n++) {
          if (id) throw new Error(`two headings use the id "${id}"`);
          unique = `${base}-${n}`;
        }
        anchors.push(unique);
        headings.push({ id: unique, depth: token.depth, html });
        return `<h${token.depth} id="${unique}">${html}</h${token.depth}>\n`;
      },
      // An image on its own is a figure; a line of italics right under it is the caption.
      paragraph(token) {
        const parts = token.tokens.filter(t => !(t.type === "text" && !t.raw.trim()) && t.type !== "br");
        if (parts[0]?.type === "image" && (parts.length === 1 || (parts.length === 2 && parts[1].type === "em"))) {
          const caption = parts[1] ? `<figcaption>${this.parser.parseInline(parts[1].tokens)}</figcaption>` : "";
          return `<figure>${imageTag(parts[0])}${caption}</figure>\n`;
        }
        return `<p>${this.parser.parseInline(token.tokens)}</p>\n`;
      },
      blockquote(token) {
        return `<div class="${token.guideTemplate ? "message-template" : "callout"}">\n${this.parser.parse(token.tokens)}</div>\n`;
      },
      table(token) {
        const cell = c => this.parser.parseInline(c.tokens);
        const head = token.header.map(c => `<th scope="col">${cell(c)}</th>`).join("");
        const rows = token.rows
          .map(row => `<tr>${row.map((c, i) => (i === 0 ? `<th scope="row">${cell(c)}</th>` : `<td>${cell(c)}</td>`)).join("")}</tr>`)
          .join("\n");
        if (!token.guideCaption) throw new Error("a table needs a <!-- table: … --> caption above it for screen readers");
        return (
          `<div class="doc-table-wrap"><table><caption class="sr-only">${escapeHtml(token.guideCaption)}</caption>` +
          `<thead><tr>${head}</tr></thead>\n<tbody>${rows}</tbody></table></div>\n`
        );
      },
      code(token) {
        return `<pre tabindex="0"><code>${escapeHtml(token.text)}</code></pre>\n`;
      },
      link(token) {
        return `<a href="${escapeHtml(resolveLink(token.href))}">${this.parser.parseInline(token.tokens)}</a>`;
      },
      image: imageTag,
    },
  });
  const tokens = marked.lexer(markdown);
  const folded = foldMarkers(tokens);
  folded.links = tokens.links;
  const html = marked.parser(folded);
  for (const [, id] of html.matchAll(/<(?!h[1-6]\b)[a-z]+\b[^>]*\sid="([^"]+)"/g)) anchors.push(id);
  return { html, anchors, headings };
}

const walk = dir =>
  readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const path = join(dir, entry.name);
    return entry.isDirectory() ? walk(path) : [path];
  });

/**
 * Loads the guides of this tree's edition (guides/edition.json) and renders them for a target:
 * `guideHref(slug)` is where the target serves a guide, `imageBase` where it serves images, and
 * `fullAnchors` spells out the page in links to a heading on the same one.
 * `site` keeps the passages marked as only for a website, and `hashedNames` puts a hash of each
 * image's content in its name.
 * Throws one error listing every problem found.
 */
export function buildGuides(root, { guideHref, imageBase, fullAnchors = false, site = false, hashedNames = true }) {
  const problems = [];
  const attempt = (name, run) => {
    try {
      return run();
    } catch (err) {
      problems.push(err.message.startsWith(name) ? err.message : `${name}: ${err.message}`);
      return undefined;
    }
  };

  const { edition } = JSON.parse(readFileSync(join(root, "edition.json"), "utf8"));
  if (!EDITIONS.includes(edition)) throw new Error(`guides/edition.json: unknown edition "${edition}"`);
  const sections = JSON.parse(readFileSync(join(root, "sections.json"), "utf8"));
  const sectionIds = sections.map(s => s.id);

  const all = new Map();
  for (const file of readdirSync(root).filter(f => f.endsWith(".md") && f !== "README.md").sort()) {
    const slug = file.slice(0, -3);
    attempt(file, () => {
      if (!SLUG.test(slug)) throw new Error(`"${slug}" is not a valid guide name (lowercase words joined by hyphens)`);
      const { meta, body } = parseFrontMatter(readFileSync(join(root, file), "utf8"), file);
      if (!sectionIds.includes(meta.section)) throw new Error(`unknown section "${meta.section}" (see sections.json)`);
      all.set(slug, { slug, file, ...meta, body });
    });
  }
  const guides = [...all.values()]
    .filter(g => g.editions.includes(edition))
    .sort((a, b) => sectionIds.indexOf(a.section) - sectionIds.indexOf(b.section) || a.order - b.order || a.slug.localeCompare(b.slug));
  const included = new Map(guides.map(g => [g.slug, g]));

  // Slots: the open-source edition shows what the guide says; any other edition must answer each one.
  const slotDir = join(root, "slots");
  const unusedFills = new Set(existsSync(slotDir) ? walk(slotDir) : []);
  for (const guide of guides) {
    const { text, names } = applySlots(guide.body, name => {
      const file = join(slotDir, guide.slug, `${name}.md`);
      if (existsSync(file)) {
        unusedFills.delete(file);
        return readFileSync(file, "utf8");
      }
      if (edition !== "oss") problems.push(`${guide.file}: slot "${name}" has no ${edition} text (slots/${guide.slug}/${name}.md; an empty file means "nothing here")`);
      return undefined;
    });
    for (const name of new Set(names)) if (names.filter(n => n === name).length > 1) problems.push(`${guide.file}: slot "${name}" is used twice`);
    if (/<!-- \/?slot/.test(text)) problems.push(`${guide.file}: a slot marker is malformed or not closed`);
    guide.markdown = text.replace(SITE_ONLY, site ? "$1" : "");
    if (/<!-- \/?site-only/.test(guide.markdown)) problems.push(`${guide.file}: a site-only marker is malformed or not closed`);
  }
  for (const file of unusedFills) problems.push(`${relative(root, file)}: no guide in this edition has this slot`);

  const images = new Map();
  const links = [];
  for (const guide of guides) {
    attempt(guide.file, () => {
      const rendered = renderGuide(guide.markdown, {
        resolveLink: href => {
          if (/^(https?:|mailto:)/.test(href)) return href;
          const [path, anchor] = href.split("#");
          if (path && !/^[a-z0-9-]+\.md$/.test(path)) throw new Error(`link "${href}" must be a web address, a guide ("billing.md#plans") or an anchor ("#plans")`);
          const slug = path ? path.slice(0, -3) : guide.slug;
          links.push({ from: guide.file, href, slug, anchor });
          if (!path && !fullAnchors) return `#${anchor}`;
          return guideHref(slug) + (anchor ? `#${anchor}` : "");
        },
        resolveImage: src => {
          const path = posix.normalize(src);
          const file = join(root, ...path.split("/"));
          if (!path.startsWith("images/") || !existsSync(file) || !statSync(file).isFile()) throw new Error(`image "${src}" does not exist`);
          if (!images.has(path)) {
            const data = readFileSync(file);
            const scale = path.endsWith("@2x.png") ? 2 : 1;
            const size = pngSize(data, path);
            const name = `${path.slice("images/".length, -4).replace("@2x", "")}${hashedNames ? `.${hashOf(data)}` : ""}.png`;
            images.set(path, { file, name, width: Math.floor(size.width / scale), height: Math.floor(size.height / scale) });
          }
          const image = images.get(path);
          return { src: `${imageBase}/${image.name}`, width: image.width, height: image.height };
        },
      });
      Object.assign(guide, rendered);
    });
  }
  for (const { from, href, slug, anchor } of links) {
    const target = included.get(slug);
    if (!target) {
      problems.push(`${from}: link "${href}" goes to a guide that is not in the ${edition} edition${all.has(slug) ? " (put it in a slot)" : ""}`);
    } else if (anchor && target.anchors && !target.anchors.includes(anchor)) problems.push(`${from}: link "${href}" goes to a heading that does not exist`);
  }

  // An image nobody shows is dead weight in every install, unless another edition's guide uses it.
  const imageDir = join(root, "images");
  if (existsSync(imageDir)) {
    const everywhere = [...all.values()].map(g => g.body).join("\n");
    for (const file of walk(imageDir)) {
      const path = relative(root, file).split(sep).join("/");
      if (!images.has(path) && !everywhere.includes(path)) problems.push(`${path}: no guide uses this image`);
    }
  }

  const redirects = [];
  for (const guide of guides) {
    for (const entry of guide.redirect_from ?? []) {
      const [from, anchor] = entry.split("#");
      if (all.has(from) || redirects.some(r => r.from === from)) problems.push(`${guide.file}: redirect_from "${from}" is already a guide or a redirect`);
      if (anchor && guide.anchors && !guide.anchors.includes(anchor)) problems.push(`${guide.file}: redirect_from "${entry}" goes to a heading that does not exist`);
      redirects.push({ from, to: guide.slug, ...(anchor ? { anchor } : {}) });
    }
  }

  if (problems.length) throw new Error(`guides (${edition} edition): ${problems.length} problem(s)\n  - ${problems.join("\n  - ")}`);
  return {
    edition,
    sections: sections.filter(s => guides.some(g => g.section === s.id)),
    guides,
    redirects,
    images: [...images.values()],
  };
}

/** What both targets publish about a guide, next to its rendered body. */
export const manifestEntry = (guide, file) => ({
  slug: guide.slug,
  title: guide.title,
  heading: guide.heading ?? guide.title,
  summary: guide.summary,
  description: guide.description,
  intro: guide.intro,
  section: guide.section,
  file,
});
