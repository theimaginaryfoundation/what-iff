#!/usr/bin/env node
// Builds the user guides in web/app/guides.
//
//   node scripts/guides/build.mjs                    for the app: public/assets/guides (gitignored)
//   node scripts/guides/build.mjs --site <dir>       for a website: page bodies, images, manifest
//   node scripts/guides/build.mjs --check            check only, write nothing
//   node scripts/guides/build.mjs --dev              for the app, but a problem is only a warning
//
// The app build runs before every `npm run build*`, like write-version.mjs. `npm start` and
// `npm run watch` use --dev, so a guide you are halfway through writing (or still taking
// screenshots for) does not stop the app: it keeps the guides it last built. It also leaves the
// hashes out, because a running `ng serve` only knows the files that were there when it started.
//
// Every file an app build writes is named after its content except manifest.json, which names the
// others: serve that one with no-cache and the rest can be cached forever. A website build uses
// plain names instead, for its pages and its images.
import { copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { guidesRoot } from "./front-matter.mjs";
import { buildGuides, hashOf, manifestEntry } from "./lib.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const app = join(here, "..", "..");
const args = process.argv.slice(2);
const site = args[0] === "--site" ? args[1] : undefined;
const check = args[0] === "--check";
const dev = args[0] === "--dev";
if (args.length && !site && !check && !dev) {
  console.error("usage: build.mjs [--site <dir> | --check | --dev]");
  process.exit(2);
}

/** Every guide the app's own code links to, as guidePath('slug') or guidePath('slug', 'anchor'). */
function appLinks() {
  const links = [];
  const visit = dir => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const path = join(dir, entry.name);
      if (entry.isDirectory()) visit(path);
      else if (/(?<!\.spec)\.(ts|html)$/.test(entry.name)) {
        for (const [, slug, anchor] of readFileSync(path, "utf8").matchAll(/guidePath\('([a-z0-9-]+)'(?:,\s*'([^']+)')?\)/g)) {
          links.push({ slug, anchor, path: path.slice(app.length + 1) });
        }
      }
    }
  };
  visit(join(app, "src"));
  return links;
}

try {
  const built = buildGuides(
    guidesRoot(here),
    site
      ? // No hashes: search engines and other sites link to the images too, so their addresses stay put.
        { guideHref: slug => `/guides/${slug}.html`, imageBase: "/guides/images", site: true, hashedNames: false }
      : // The app sets <base href="/">, so a bare "#heading" would mean the home page.
        { guideHref: slug => `/guides/${slug}`, imageBase: "/assets/guides/images", fullAnchors: true, hashedNames: !dev },
  );
  const dead = appLinks().filter(({ slug, anchor }) => {
    const guide = built.guides.find(g => g.slug === slug);
    return !guide || (anchor && !guide.anchors.includes(anchor));
  });
  if (dead.length) {
    throw new Error(
      `the app links to guides the ${built.edition} edition does not have:\n` +
        dead.map(d => `  - ${d.path}: ${d.slug}${d.anchor ? `#${d.anchor}` : ""}`).join("\n"),
    );
  }

  if (check) {
    // Only here: a Docker build of the app does not have the rest of the repository.
    const stale = built.guides.flatMap(g => (g.covers ?? []).filter(path => !existsSync(join(app, "..", "..", path))).map(path => `  - ${g.file}: ${path}`));
    if (stale.length) throw new Error(`guides cover code that does not exist (moved or renamed?):\n${stale.join("\n")}`);
  } else {
    const out = site ?? join(app, "public", "assets", "guides");
    rmSync(out, { recursive: true, force: true });
    mkdirSync(out, { recursive: true });
    const entries = built.guides.map(guide => {
      // A website and `ng serve` want stable names; the built app wants ones that can be cached forever.
      const file = site || dev ? `${guide.slug}.html` : `${guide.slug}.${hashOf(guide.html)}.html`;
      writeFileSync(join(out, file), guide.html);
      return manifestEntry(guide, file);
    });
    for (const image of built.images) {
      const to = join(out, "images", image.name);
      mkdirSync(dirname(to), { recursive: true });
      copyFileSync(image.file, to);
    }
    const manifest = { edition: built.edition, sections: built.sections, guides: entries, redirects: built.redirects };
    writeFileSync(join(out, "manifest.json"), `${JSON.stringify(manifest, null, 2)}\n`);
  }
  console.log(`guides: ${built.guides.length} guides, ${built.images.length} images (${built.edition} edition)${check ? ", all checks passed" : ""}`);
} catch (err) {
  console.error(`${dev ? "warning" : "error"}: ${err.message}`);
  if (!dev) process.exit(1);
}
