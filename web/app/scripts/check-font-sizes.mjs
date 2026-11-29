#!/usr/bin/env node
// Fails when a raw font size sneaks back into the app instead of a type ramp token.
//
// Font sizes come from `src/styles/typography.scss`: `var(--text-sm)` in styles, `text-sm` in
// templates. Raw `px` sizes don't follow the Text size preference at all, and ad-hoc `rem`
// values drift off the ramp (there were ~40 distinct ones before the ramp cleanup).
//
// Allowed without a token: rem sizes below the ramp (glyphs inside fixed-size badges) or above
// it (display/hero glyphs), relative units (em, %, smaller, inherit), `pt` (print styles), and
// anything computed (var(), clamp() of tokens, template expressions).
//
// Usage: node scripts/check-font-sizes.mjs [srcDir]
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const srcDir = path.resolve(process.argv[2] ?? path.join(here, '..', 'src'));

const RAMP_MIN_REM = 0.625; // --text-2xs
const RAMP_MAX_REM = 2.25; //  --text-3xl
const SKIP_FILES = [/styles[\\/]typography\.scss$/, /\.spec\.ts$/];

const patterns = [
  { re: /font-size:\s*(\d*\.?\d+)(px|rem)\b/g, fix: 'var(--text-…)' },
  { re: /\btext-\[(\d*\.?\d+)(px|rem)\]/g, fix: 'a text-… utility' },
];

function isAllowed(value, unit) {
  if (unit === 'px') return false;
  return value < RAMP_MIN_REM || value > RAMP_MAX_REM;
}

const problems = [];
function walk(dir) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, ent.name);
    if (ent.isDirectory()) {
      walk(p);
      continue;
    }
    if (!/\.(scss|css|html|ts)$/.test(ent.name) || SKIP_FILES.some((re) => re.test(p))) continue;
    const lines = fs.readFileSync(p, 'utf8').split(/\r?\n/);
    lines.forEach((line, i) => {
      for (const { re, fix } of patterns) {
        for (const m of line.matchAll(re)) {
          if (!isAllowed(parseFloat(m[1]), m[2])) {
            problems.push(`${path.relative(srcDir, p)}:${i + 1}  ${m[0]}  → use ${fix}`);
          }
        }
      }
    });
  }
}

walk(srcDir);

if (problems.length) {
  console.error(`Found ${problems.length} raw font size(s). Use the type ramp in src/styles/typography.scss:\n`);
  for (const line of problems) console.error(`  ${line}`);
  process.exit(1);
}
console.log('✅ All font sizes use the type ramp');
