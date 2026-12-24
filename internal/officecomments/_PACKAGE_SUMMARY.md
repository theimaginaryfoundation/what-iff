# Package: `internal/officecomments`

## Role

Reads and writes the comments inside Word, PowerPoint and Excel files on the server (ADR 0x046), so an agent can take part in them as the browser's editors do (ADR 0x045 §2).
Each format works on the file's bytes, writes what the browser writes, and leaves the rest of the package as it was.

## Responsibilities

- **`officecomments`** — the shared `Format` interface (`List`, `Add`, `Reply`, `Resolve` over a file's bytes), `Thread`, `Comment`, `Anchor`, the errors the agent's tool turns into refusals, and how people are named in files (`PersonID`, `ProviderUserID`).
  `limits.go`: `Budget` reads zip entries within `MaxPartBytes` each and `MaxReadBytes` together, and counts what is parsed (`MaxParseBytes`, for pptx, which parses a part each time it needs it) and the text of the threads' places (`MaxPlaceBytes`).
  `Decoder` and `Nodes` bound a part's tree: `MaxXMLDepth` deep, `MaxXMLNodes` elements and attributes, `MaxTagAttrs` attributes on one element; a file past any limit is `ErrTooLarge`.
  The node limit is for each part, or for a Word file's body, headers and footers together, whose trees are all kept; xlsx counts only the elements it keeps, so a worksheet's cells do not count.
  `XMLText` drops the characters XML cannot hold, which every format's escaper applies.
  `Budget.ReadLarge` reads a part past `MaxPartBytes` within the total (an xlsx worksheet a note is linked from); `NotOffice` keeps a depth refusal `ErrTooLarge`.
  The pptx and xlsx packages record the first part they could not read or parse and fail the change on it (`pkg.err`), never taking it for a missing part; pptx caches the parts it read.
  `xmlcheck.go`: every part a change wrote is checked before the file is returned (`CheckChanged`), so a part Office would refuse is an error rather than the file's next version.
  `CheckXML` also refuses what `encoding/xml` lets through: a second root element, text outside the root, an attribute written twice, and an undeclared prefix.
  `TagAttrs` finds the attributes of a start tag as written, whichever quotes they use.
  `officecommentstest.WellFormed` runs `CheckXML` on all of a package's parts, for the formats' tests.
- **`docx`** — Word comments: comments.xml with commentsExtended, commentsIds, commentsExtensible and people.xml.
  Thread and comment ids are Word's durable ids, as the browser reads them.
  Add places a thread on quoted text in the body, splitting runs at its ends and writing the range markers and reference as the browser does.
- **`pptx`** — PowerPoint modern comments (p188) and authors.xml.
  Add places a thread on quoted text in a top-level shape, with the moniker list, `ac:context` hash and `a16:creationId` PowerPoint checks, or on a slide.
  A legacy thread is rewritten in the modern form when it is first changed, as the browser does.
- **`xlsx`** — Excel threaded comments with the persons part, plus the legacy note placeholder and VML shape Excel needs.
  Add takes a cell (one thread per cell); a thread is labelled `Sheet!B3`.

## Dependencies

- **Inbound:** `internal/filecomments` (`Office`), `internal/agent` (`officeCommentFormats`).
- **Outbound:** standard library and `github.com/google/uuid` only.

## Non-obvious decisions

- **Edits, not rewrites.**
  XML parts are edited as text at offsets an `encoding/xml` Decoder finds; nothing is marshalled back, which would change namespace prefixes.
  Untouched zip entries are copied raw in their original order.
- **People.**
  A WhatIff user or agent is a person with the provider `WhatIff` and the user's id, or an agent's whole `agent:<id>`, as its user id; the browser maps them the same way.
- **Known differences from a browser save** (meaning the same, bytes not identical):
  - Word renumbers `w:id` from the highest one rather than from 0.
  - PowerPoint edits a slide's comment part in place rather than regenerating it.
  - Excel writes `dT` in UTC where the browser writes local time without a zone.
  - Excel refuses a new thread on a cell with a plain note.

- **One file at a time.**
  `internal/filecomments` reads one Office file at a time, so the limits are what a server needs room for once.
- **A slide or sheet part listed again is skipped**, as each has a part of its own; the slides after it keep their numbers.

## Testing

- Each format builds small packages in its tests: listing what the browser writes, Add, Reply and Resolve round trips, refusals, an agent author surviving, and untouched entries byte-identical.
- Hostile input: control characters in comments and names (output checked with a strict parser), parts nested past the limit, a slide with no shape tree, a broken comment part (an error, not a second part), a Word 2007 comment (`ErrOldComment`), empty lists of comments, attributes quoted another way, and text ranges outside the text; `limits_test.go` covers the read budget.
- Each format's `limits_test.go` reads parts made to be slow or large and checks the time and memory (`officecommentstest.Cheap`), and has a fuzz target, `FuzzComments`, that puts its input in a comment part and lists, adds, replies and resolves (`officecommentstest.Fuzzed`).
- `pptx` checks the context hash against the browser's vectors.
