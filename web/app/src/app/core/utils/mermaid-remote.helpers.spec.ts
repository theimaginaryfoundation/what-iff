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
    ['a style split by a semicolon', `stateDiagram-v2\n classDef z background:u;rl(${U}1.png)`],
    ['a style split by a directive', `stateDiagram-v2\n classDef z background:ur%%{a:b}%%l(${U}1.png)`],
    ['an address split by a directive', 'stateDiagram-v2\n classDef z background:url(http%%{a:b}%%s:%%{a:b}%%/x)'],
    ['an image set', `stateDiagram-v2\n classDef z background:image-set('${U}1.png' 1x)`],
    ['a colour in a directive', '%%{init: {"c4":{"person_bg_color":"url(//other.test/1)"}}}%%\nC4Context'],
    ['an HTML label', `sequenceDiagram\n A->>B: $$x$$ <img src='${U}1.png'>`],
    ['an HTML label with entities', 'sequenceDiagram\n A->>B: $$x$$ #lt;img src=#47;#47;other.test/1.png#gt;'],
  ])('holds back a diagram with %s', (_what, source) => {
    expect(mayLoadFromElsewhere(source)).toBe(true);
  });

  it.each([
    ['nothing special', 'flowchart LR\n A[Start] --> B{Ok?}\n B -->|yes| C'],
    ['an address in a label and a link', `flowchart LR\n A["GET ${U}v1<br/><b>fast</b>"] --> B\n click A href "${U}" _blank`],
    ['an address beside plain styles', `flowchart LR\n A["${U}"]\n style A fill:#fff,stroke:#333;\n classDef x fill:rgb(1,2,3);`],
    ['a shape and an address', `flowchart TD\n A@{ shape: rect, label: "Docs ${U}" }`],
    ['a line break in a message', `sequenceDiagram\n A->>B: POST ${U}y\\nwith body`],
    [
      'a stereotype',
      'classDiagram\n class Shape {\n <<interface>>\n +draw(int x) List~int~\n }\n Shape <|-- Circle\n style Shape fill:#fff;',
    ],
    ['a relationship', `erDiagram\n A ||--o{ B : has\n A { string url "${U}" }`],
  ])('draws a diagram with %s', (_what, source) => {
    expect(mayLoadFromElsewhere(source)).toBe(false);
  });
});
