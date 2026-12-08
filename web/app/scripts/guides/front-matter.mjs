// What each guide says about itself. No dependencies, so it runs without an npm install.
import { dirname, join } from "node:path";

export const EDITIONS = ["oss", "hosted"];

const REQUIRED_FIELDS = ["title", "summary", "description", "intro", "section", "order", "editions"];
const OPTIONAL_FIELDS = ["heading", "redirect_from", "covers", "replaces"];
const LIST_FIELDS = new Set(["editions", "redirect_from", "covers"]);

/** Front matter is `key: value` lines; a list is `key: [a, b]`. Deliberately not all of YAML. */
export function parseFrontMatter(text, name) {
  const match = /^---\r?\n([\s\S]*?)\r?\n---\r?\n/.exec(text);
  if (!match) throw new Error(`${name}: missing front matter`);
  const meta = {};
  for (const line of match[1].split(/\r?\n/)) {
    if (!line.trim()) continue;
    const field = /^([a-z_]+):\s*(.*)$/.exec(line);
    if (!field) throw new Error(`${name}: cannot read front matter line "${line}"`);
    const [, key, raw] = field;
    if (!REQUIRED_FIELDS.includes(key) && !OPTIONAL_FIELDS.includes(key)) throw new Error(`${name}: unknown front matter field "${key}"`);
    if (LIST_FIELDS.has(key)) {
      const list = /^\[(.*)\]$/.exec(raw);
      if (!list) throw new Error(`${name}: ${key} must be a list, like [a, b]`);
      meta[key] = list[1].split(",").map(item => item.trim()).filter(Boolean);
    } else meta[key] = raw.trim();
  }
  for (const key of REQUIRED_FIELDS) if (!meta[key]?.length) throw new Error(`${name}: front matter needs "${key}"`);
  meta.order = Number(meta.order);
  if (!Number.isFinite(meta.order)) throw new Error(`${name}: order must be a number`);
  for (const edition of meta.editions) if (!EDITIONS.includes(edition)) throw new Error(`${name}: unknown edition "${edition}"`);
  return { meta, body: text.slice(match[0].length) };
}

export const guidesRoot = scriptDir => join(dirname(dirname(scriptDir)), "guides");
