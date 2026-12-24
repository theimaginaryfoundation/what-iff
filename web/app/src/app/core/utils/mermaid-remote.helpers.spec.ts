import { mayLoadFromElsewhere } from './mermaid-remote.helpers';

const U = 'https://other.test/';

describe('mayLoadFromElsewhere', () => {
  it.each([
    ['a node picture', `flowchart TD\n A@{ img: "${U}1.png", label: "x" }`],
    ['a node picture with an escaped key', 'flowchart TD\n A@{ "\\x69mg": "\\x68ttps:\\x2f\\x2fother.test/1.png" }'],
    ['a participant icon', `sequenceDiagram\n participant A\n properties A: {"icon":"${U}1.png"}`],
    ['an icon without a scheme', 'sequenceDiagram\n properties A: {"icon":"//other.test/1.png"}'],
    ['a style', `stateDiagram-v2\n classDef z background:url(${U}1.png)`],
    ['a style with a CSS escape', `stateDiagram-v2\n classDef z background:\\75 rl(${U}1.png)`],
    ['a style with an escaped letter', 'stateDiagram-v2\n classDef z background:u\\rl(//other.test/1)'],
    ['a style with its last letter escaped', 'stateDiagram-v2\n classDef z background:ur\\l(//other.test/1)'],
    ['an image set with an escaped letter', 'stateDiagram-v2\n classDef z background:i\\mage-set("//other.test/1" 1x)'],
    ['an address with an escaped letter', 'stateDiagram-v2\n classDef z background:url(h\\ttps:other.test/1)'],
    ['an escaped letter in a block style', 'block-beta\n a\n style a background:u\\rl(//other.test/1)'],
    ['an escaped letter in a C4 colour', 'C4Context\n UpdateElementStyle(a, $bgColor="u\\rl(//other.test/1)")'],
    ['an escaped letter in its front matter', '---\nconfig:\n  c4:\n    person_bg_color: u\\rl(//other.test/1)\n---\nC4Context'],
    ['a line break in an address', 'flowchart TD\n A@{ img: "ht\\ntp:other.test/1.png" }'],
    ['a tab in an address', 'flowchart TD\n A@{ img: "ht\\ttp:other.test/1.png" }'],
    ['a line break in a participant icon', 'sequenceDiagram\n properties A: {"icon":"ht\\ntp:other.test/1.png"}'],
    ['a comment line in an address', 'flowchart TD\n A@{\n  img: |-\n   ht\n%% note\n   tp:other.test/1.png\n }'],
    ['an address between angle brackets', 'flowchart TD\n A@{ label: "<", img: "ht\\ntp:other.test/1.png", alt: ">" }'],
    ['a style split by a semicolon', `stateDiagram-v2\n classDef z background:u;rl(${U}1.png)`],
    ['a style split by a directive', `stateDiagram-v2\n classDef z background:ur%%{a:b}%%l(${U}1.png)`],
    ['an address split by a directive', 'stateDiagram-v2\n classDef z background:url(http%%{a:b}%%s:%%{a:b}%%/x)'],
    ['an image set', `stateDiagram-v2\n classDef z background:image-set('${U}1.png' 1x)`],
    ['a colour in a directive', '%%{init: {"c4":{"person_bg_color":"url(//other.test/1)"}}}%%\nC4Context'],
    ['an HTML label', `sequenceDiagram\n A->>B: $$x$$ <img src='${U}1.png'>`],
    ['an HTML label with entities', 'sequenceDiagram\n A->>B: $$x$$ #lt;img src=#47;#47;other.test/1.png#gt;'],
    ...['/&Tab;/', '/&NewLine;/', '/&#9/', '&#104ttps:', 'ht&#x74ps:', '/#Tab;/', '/#9;/', '#104;ttps:'].map(start => [
      `an HTML label whose address starts with ${start}`,
      `classDiagram\n class A["$$x$$ <img src='${start}other.test/1.png'>"]`,
    ]),
    // Mermaid's stand-ins for `&#`, `&` and `;`, as themselves and as entities.
    ...[
      '\ufb02°°104¶ßttps:',
      '\ufb02°°104ttps:',
      '/\ufb02°Tab¶ß/',
      '/\ufb02°°9¶ß/',
      '/\ufb02°sol¶ß',
      'https\ufb02°colon¶ß',
      '/&fllig;&deg;sol&para;&szlig;',
      '/\ufb02&deg;sol¶ß',
      '/&fllig;°sol¶ß',
    ].map(start => [
      `an HTML label whose address starts with ${start}`,
      `classDiagram\n class A["$$x$$ <img src='${start}other.test/1.png'>"]`,
    ]),
  ])('holds back a diagram with %s', (_what, source) => {
    expect(mayLoadFromElsewhere(source)).toBe(true);
  });

  it.each([
    ['nothing special', 'flowchart LR\n A[Start] --> B{Ok?}\n B -->|yes| C'],
    ['an address in a label and a link', `flowchart LR\n A["GET ${U}v1<br/><b>fast</b>"] --> B\n click A href "${U}" _blank`],
    ['an address beside plain styles', `flowchart LR\n A["${U}"]\n style A fill:#fff,stroke:#333;\n classDef x fill:rgb(1,2,3);`],
    ['a shape and an address', `flowchart TD\n A@{ shape: rect, label: "Docs ${U}" }`],
    ['a line break in a message', `sequenceDiagram\n A->>B: POST ${U}y\\nwith body`],
    ['a line break in a label', `flowchart LR\n A["GET\\n${U}"] --> B\n style A fill:#fff`],
    ['an address in a comment', `flowchart LR\n %% see ${U}\n A --> B\n style A fill:#fff`],
    [
      'a stereotype',
      'classDiagram\n class Shape {\n <<interface>>\n +draw(int x) List~int~\n }\n Shape <|-- Circle\n style Shape fill:#fff;',
    ],
    ['an icon and grey colours', 'flowchart TD\n A@{ icon: "fa:bell", label: "Bell" }\n style A fill:#333;stroke:#ccc;'],
    ['a ligature and degrees', `flowchart LR\n A["Work\ufb02ow at 20°C, ${U}"] --> B\n style A fill:#fff`],
    ['a relationship', `erDiagram\n A ||--o{ B : has\n A { string url "${U}" }`],
  ])('draws a diagram with %s', (_what, source) => {
    expect(mayLoadFromElsewhere(source)).toBe(false);
  });

  it.each(['@{', '\n', '<', '%%'])('takes little time over a long run of %j', part => {
    const start = performance.now();
    mayLoadFromElsewhere(U + part.repeat(25_000));
    expect(performance.now() - start).toBeLessThan(500);
  });
});
