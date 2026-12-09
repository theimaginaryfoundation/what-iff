#!/usr/bin/env node
// Lists the guides that describe code a change touches, and that the change leaves alone.
//
//   git diff --name-only origin/main... | node web/app/scripts/guides/affected.mjs
//
// Each guide names the code it describes in its front matter (`covers`: paths from the repository
// root, where a folder means everything in it). This is a prompt to look, not a verdict: most
// refactors need no guide change. With --github it prints warnings GitHub shows on the pull request.
import { readFileSync, readdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { guidesRoot, parseFrontMatter } from "./front-matter.mjs";

const root = guidesRoot(dirname(fileURLToPath(import.meta.url)));
const changed = readFileSync(0, "utf8").split("\n").filter(Boolean);
const code = changed.filter(path => !/\.spec\.ts$|_test\.go$|\.md$/.test(path));
const github = process.argv.includes("--github");

let found = 0;
for (const file of readdirSync(root).filter(f => f.endsWith(".md") && f !== "README.md")) {
  const slug = file.slice(0, -3);
  const { meta } = parseFrontMatter(readFileSync(join(root, file), "utf8"), file);
  const touched = code.filter(path => (meta.covers ?? []).some(cover => path === cover || path.startsWith(`${cover}/`)));
  const updated = changed.some(path => path.endsWith(`web/app/guides/${file}`) || path.includes(`web/app/guides/slots/${slug}/`) || path.includes(`web/app/guides/images/${slug}/`));
  if (!touched.length || updated) continue;
  found++;
  const message = `guides/${file} describes code this change touches (${touched.slice(0, 3).join(", ")}${touched.length > 3 ? `, and ${touched.length - 3} more` : ""}). Does it still match?`;
  console.log(github ? `::warning title=Check the ${meta.title} guide::${message}` : message);
}
if (!found) console.log("No guide describes the code this change touches, or they are already updated.");
