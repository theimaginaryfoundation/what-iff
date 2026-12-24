/**
 * Whether drawing a Mermaid diagram may make the browser request something from another site.
 *
 * Mermaid builds its drawing in the page, so a picture, a style or an HTML label with an address in
 * it is requested while it draws, before the finished SVG can be cleaned. The source is checked
 * instead. A diagram is held back when it has both something that could be an address and something
 * that loads one. Mermaid takes text apart and puts it back together in several places (escapes in
 * its YAML and JSON, entities, tags, semicolons, directives), so an encoded character counts as what
 * it might be. That holds back a few harmless diagrams, which are one click away; an address alone,
 * as in a label or a node's link, holds back none.
 */
export function mayLoadFromElsewhere(source: string): boolean {
  const variants = [source, source.replace(/<[^>]*>|[;\s]+/g, '')];
  return variants.some(text => ADDRESS.test(text)) && variants.some(text => LOADS.test(text));
}

/** An encoded character in CSS, YAML or JSON, or a line continued on the next. `\n` in a label is not one. */
const ENCODED = String.raw`\\(?:[0-9a-fux/\\]|\r?\n)`;

/** A directive inside a line: Mermaid cuts it out, which joins the text around it. */
const JOINED = String.raw`\S%%\{`;

const ADDRESS = new RegExp(
  [
    '[\\\\/]{2}',
    'https?:',
    ENCODED,
    JOINED,
    // A slash, colon or backslash as an entity, in HTML's form or Mermaid's (`#47;`).
    '[&#]#?(?:0*(?:47|58|92)|x0*(?:2f|3a|5c)|sol|colon|bsol)\\b',
  ].join('|'),
  'i',
);

const LOADS = new RegExp(
  [
    // A tag other than plain text formatting, or the start of one as an entity.
    '<(?!/?(?:br|b|i|u|s|em|strong|sub|sup|small|code)\\s*/?>)[a-z!]',
    '[&#]#?(?:lt|0*60|x0*3c)\\b',
    // CSS that takes an address.
    '(?:url|src|image(?:-set)?)\\(',
    '@import',
    // A node's picture (`A@{ img: … }`), and a sequence participant's.
    '@\\{[\\s\\S]*?(?:img|icon)',
    'properties',
    ENCODED,
    JOINED,
  ].join('|'),
  'i',
);
