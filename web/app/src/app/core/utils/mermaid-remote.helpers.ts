/**
 * Whether drawing a Mermaid diagram may make the browser request something from another site.
 *
 * Mermaid builds its drawing in the page, so a picture, a style or an HTML label with an address in
 * it is requested while it draws, before the finished SVG can be cleaned. The source is checked
 * instead. A diagram is held back when it has both something that could be an address and something
 * that loads one. Mermaid takes text apart and puts it back together in several places (comments,
 * escapes in its YAML and JSON, entities, tags, semicolons, directives), so the text is also checked
 * put together, and an encoded character counts as what it might be. That holds back a few harmless
 * diagrams, which are one click away; an address alone, as in a label or a node's link, holds back none.
 */
export function mayLoadFromElsewhere(source: string): boolean {
  const variants = readings(source);
  return variants.some(text => ADDRESS.test(text)) && variants.some(text => LOADS.test(text));
}

/**
 * The source, and what may be left of it once Mermaid and the browser have read it: without comment
 * lines, which Mermaid cuts out of a value that spans lines; without line breaks and tabs, written
 * out or as `\n`, which the browser drops from an address; and without tags. Each is checked beside
 * the others, because leaving something out can also take an address with it.
 */
function readings(source: string): string[] {
  const uncommented = source.replace(/\r\n?/g, '\n').replace(/^[^\S\n]*%%(?!\{)[^\n]+\n?/gm, '');
  return [source, uncommented].flatMap(text => {
    const joined = text.replace(/\\n|[;\s]+/g, '');
    return [text, joined, joined.replace(/<[^<>]*>/g, '')];
  });
}

/**
 * An encoded character in CSS, YAML or JSON, or a line continued on the next. In CSS a backslash may
 * stand before any character. `\n` is a line break in a label, so it does not count; it hides no
 * letter of what loads an address, and readings() leaves it out of addresses.
 */
const ENCODED = String.raw`\\(?:[^n]|\r?\n)`;

/** A directive inside a line: Mermaid cuts it out, which joins the text around it. */
const JOINED = String.raw`\S%%\{`;

/**
 * Mermaid's own stand-in for the `&` of an entity, U+FB02 and U+00B0. Mermaid writes it while it
 * parses and turns it into `&` later, also where the source holds the two characters itself or
 * entities for them.
 */
const PLACEHOLDER = String.raw`(?:\ufb02|[&#]#?(?:fllig|0*64258|x0*fb02));?(?:\u00b0|[&#]#?(?:deg|0*176|x0*b0))`;

const ADDRESS = new RegExp(
  [
    '[\\\\/]{2}',
    'https?:',
    ENCODED,
    JOINED,
    PLACEHOLDER,
    // A slash, colon or backslash as an entity, in HTML's form or Mermaid's (`#47;`), or a tab or line
    // break, which the browser drops from an address.
    '[&#]#?(?:0*(?:47|58|92)|x0*(?:2f|3a|5c)|sol|colon|bsol|tab|newline)\\b',
    // Any other character by its number, as it may be a letter of `https:`. Mermaid's form counts up to
    // 127, the last one an address can need, so that most grey colours (`#333;`) do not.
    '&#',
    '#0*(?:\\d\\d?|1[01]\\d|12[0-7]);',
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
    '@\\{(?:(?!@\\{)[\\s\\S])*?(?:img|icon)',
    'properties',
    ENCODED,
    JOINED,
    PLACEHOLDER,
  ].join('|'),
  'i',
);
