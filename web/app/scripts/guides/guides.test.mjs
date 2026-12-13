import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { after, test } from "node:test";
import { buildGuides, renderGuide } from "./lib.mjs";

const roots = [];
after(() => roots.forEach(root => rmSync(root, { recursive: true, force: true })));

const png = Buffer.alloc(24);
png.write("\x89PNG", 0, "latin1");
png.writeUInt32BE(201, 16);
png.writeUInt32BE(100, 20);

const guide = (body, fields = {}) => {
  const meta = { title: "T", summary: "S", description: "D", intro: "I", section: "one", order: 10, editions: "[oss, hosted]", ...fields };
  return `---\n${Object.entries(meta).map(([k, v]) => `${k}: ${v}`).join("\n")}\n---\n\n${body}\n`;
};

function tree(edition, files) {
  const root = mkdtempSync(join(tmpdir(), "guides-"));
  roots.push(root);
  const all = { "edition.json": JSON.stringify({ edition }), "sections.json": '[{"id":"one","title":"One"},{"id":"two","title":"Two"}]', ...files };
  for (const [name, content] of Object.entries(all)) {
    mkdirSync(dirname(join(root, name)), { recursive: true });
    writeFileSync(join(root, name), content);
  }
  return root;
}
const build = (edition, files, options) => buildGuides(tree(edition, files), { guideHref: slug => `/g/${slug}`, imageBase: "/img", ...options });
const render = markdown => renderGuide(markdown, { resolveLink: h => h, resolveImage: () => ({ src: "x.png", width: 1, height: 2 }) });

test("each edition gets its own guides, in section order", () => {
  const files = {
    "late.md": guide("x", { section: "two" }),
    "keys.md": guide("x", { editions: "[oss]", order: 20 }),
    "billing.md": guide("x", { editions: "[hosted]", order: 5 }),
    "start.md": guide("x"),
  };
  assert.deepEqual(build("oss", files).guides.map(g => g.slug), ["start", "keys", "late"]);
  assert.deepEqual(build("hosted", files).guides.map(g => g.slug), ["billing", "start", "late"]);
});

test("a slot shows the open-source text, or the edition's own", () => {
  const body = "It <!-- slot: cost -->is billed to your key<!-- /slot -->.";
  assert.match(build("oss", { "a.md": guide(body) }).guides[0].html, /It is billed to your key\./);
  assert.match(build("hosted", { "a.md": guide(body), "slots/a/cost.md": "uses credits\n" }).guides[0].html, /It uses credits\./);
  assert.doesNotMatch(build("hosted", { "a.md": guide(body), "slots/a/cost.md": "" }).guides[0].html, /billed/);
});

test("a slot fill can add rows to a table", () => {
  const body = "<!-- table: Commands -->\n| A | B |\n| --- | --- |\n| one | 1 |<!-- slot: row --><!-- /slot -->\n| two | 2 |";
  const { html } = build("hosted", { "a.md": guide(body), "slots/a/row.md": "\n| extra | 9 |\n" }).guides[0];
  assert.equal(html.match(/<tr>/g).length, 4);
});

test("every slot must be answered, and every answer needs a slot", () => {
  const body = "<!-- slot: cost -->x<!-- /slot -->";
  assert.throws(() => build("hosted", { "a.md": guide(body) }), /slot "cost" has no hosted text/);
  assert.throws(() => build("hosted", { "a.md": guide("x"), "slots/a/old.md": "y" }), /no guide in this edition has this slot/);
  assert.throws(() => build("oss", { "a.md": guide("<!-- slot: cost -->x") }), /malformed or not closed/);
});

test("dead links, anchors and images fail the build, all at once", () => {
  const files = {
    "a.md": guide("[x](gone.md) [y](b.md#nope) [z](billing.md)"),
    "b.md": guide("## Here"),
    "c.md": guide("![alt](images/none.png)"),
    "billing.md": guide("x", { editions: "[hosted]" }),
    "images/unused.png": png,
  };
  assert.throws(
    () => build("oss", files),
    err =>
      /"gone\.md" goes to a guide that is not/.test(err.message) &&
      /"b\.md#nope" goes to a heading that does not exist/.test(err.message) &&
      /"billing\.md" goes to .* \(put it in a slot\)/.test(err.message) &&
      /images\/none\.png" does not exist/.test(err.message) &&
      /images\/unused\.png: no guide uses this image/.test(err.message),
  );
});

test("links resolve for the target", () => {
  const files = { "a.md": guide("## Here\n\n[b](b.md#there) [me](#here) [web](https://x.test/)"), "b.md": guide("## There") };
  assert.match(build("oss", files).guides[0].html, /href="\/g\/b#there".*href="#here".*href="https:\/\/x\.test\/"/);
  assert.match(build("oss", files, { fullAnchors: true }).guides[0].html, /href="\/g\/a#here"/);
});

test("images are named after their content, and @2x ones shown at half size", () => {
  const built = build("oss", { "a.md": guide("![Alt](images/a/shot@2x.png)\n*Caption*"), "images/a/shot@2x.png": png });
  assert.match(built.images[0].name, /^a\/shot\.[0-9a-f]{12}\.png$/);
  assert.match(built.guides[0].html, /<figure><img src="\/img\/a\/shot\.[0-9a-f]{12}\.png" width="100" height="50" alt="Alt".*<figcaption>Caption<\/figcaption><\/figure>/);
});

test("site-only passages stay out of the app", () => {
  const files = { "a.md": guide("Both\n\n<!-- site-only -->\nLive table\n<!-- /site-only -->") };
  assert.doesNotMatch(build("oss", files).guides[0].html, /Live table/);
  assert.match(build("oss", files, { site: true }).guides[0].html, /Live table/);
  assert.throws(() => build("oss", { "a.md": guide("<!-- site-only -->x") }), /site-only marker is malformed/);
});

test("a website's image addresses do not change with the image", () => {
  const files = { "a.md": guide("![Alt](images/a/shot@2x.png)"), "images/a/shot@2x.png": png };
  const built = build("oss", files, { hashedNames: false });
  assert.equal(built.images[0].name, "a/shot.png");
  assert.match(built.guides[0].html, /src="\/img\/a\/shot\.png"/);
});

test("redirects point at a guide and a heading that exist", () => {
  const files = from => ({ "a.md": guide("## Modes", { redirect_from: `[${from}]` }) });
  assert.deepEqual(build("oss", files("old#modes")).redirects, [{ from: "old", to: "a", anchor: "modes" }]);
  assert.throws(() => build("oss", files("old#gone")), /redirect_from "old#gone"/);
  assert.throws(() => build("oss", files("a")), /already a guide/);
});

test("front matter is checked", () => {
  assert.throws(() => build("oss", { "a.md": "# Hi" }), /a\.md: missing front matter/);
  assert.throws(() => build("oss", { "a.md": guide("x", { editions: "[cloud]" }) }), /unknown edition "cloud"/);
  assert.throws(() => build("oss", { "a.md": guide("x", { sumary: "typo" }) }), /unknown front matter field "sumary"/);
  assert.throws(() => build("oss", { "a.md": guide("x", { section: "three" }) }), /unknown section "three"/);
});

test("headings take an explicit id, or one from their text", () => {
  const { html, anchors } = render('## <a id="oauth"></a>2b. Sign In\n\n## What\'s **New**?\n\n## What\'s New?');
  assert.deepEqual(anchors, ["oauth", "whats-new", "whats-new-1"]);
  assert.match(html, /<h2 id="oauth">2b\. Sign In<\/h2>/);
});

test("quotes are callouts, and marked ones message templates", () => {
  assert.match(render("> Note").html, /<div class="callout">/);
  assert.match(render("<!-- message-template -->\n> Hi").html, /<div class="message-template">/);
});

test("a table needs a caption and gets row headers", () => {
  assert.throws(() => render("| A | B |\n| --- | --- |\n| 1 | 2 |"), /needs a <!-- table:/);
  assert.match(render("<!-- table: Cap -->\n| A | B |\n| --- | --- |\n| 1 | 2 |").html, /<caption class="sr-only">Cap<\/caption>.*<th scope="row">1<\/th><td>2<\/td>/s);
});

test("only plain HTML is allowed, wherever it is", () => {
  for (const ok of ["Press <kbd>Ctrl</kbd>", '## <a id="x"></a>Title', '<div class="a">\n<strong>b</strong>\n</div>', "Use `<script>` or `<your key>`", "a < b"]) render(ok);
  for (const bad of [
    "<script>alert(1)</script>",
    "text <img src=x onerror=alert(1)>",
    '<a href="javascript:alert(1)">x</a>',
    '<kbd onclick="alert(1)">x</kbd>',
    "<kbd><img/src=x/onerror=alert(1)></kbd>",
    "<!--><img src=x onerror=alert(1)>-->",
    "## Title <svg onload=alert(1)>",
    "> <iframe src=x></iframe>",
    "Paste <token> here",
  ])
    assert.throws(() => render(bad), /HTML that guides may not use/, bad);
});
