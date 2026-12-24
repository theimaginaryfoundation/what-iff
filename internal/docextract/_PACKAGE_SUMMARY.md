# Package: `internal/docextract`

## Role

Reads the text out of documents that are not text files, so a model can read them and search can index them (what-iff#493, #296).

## Responsibilities

- **Word (`docx.go`, `docx_lists.go`):** headings as Markdown headings, list items with the numbers Word shows, tables as tab-separated rows, footnotes and endnotes.
  Left out: deleted and hidden text, headers and footers, comments (the comment tools read those) and pictures.
- **Excel (`xlsx.go`, `xlsx_numbers.go`):** each sheet under a heading, one line per row with tabs between cells, dates in ISO form.
  Only saved values are used: a formula is never worked out, and one saved without a result is written as the formula.
- **PowerPoint (`pptx.go`):** each slide under a heading with its title, its text and tables, and its speaker notes.
- **Jupyter notebooks (`ipynb.go`):** cells in order, with the text outputs.
- It does not write documents, and what it returns must never be written back over one.

## Key types and entry points

- `KindOf(name, contentType)` — whether a file is a document this package reads.
- `Extract(ctx, contentType, name, data)` — its text, and whether there was more than was read (`Text.Truncated`).
- `Reason(err)` — why a file could not be read, safe to show to a person or a model.
- `docextracttest.DOCX` — builds a small Word file for other packages' tests.

## Dependencies

- **Inbound:** `internal/agent/filechunker` (search index), `internal/agent` (files attached to a message), `internal/agent/tools` (`agent_file_read`, `find_context`), `internal/filesave`.
- **Outbound:** standard library only.

## Non-obvious decisions

- **Files are untrusted (`limits`).**
  The size of the file, the number of zip entries, what each and all of them inflate to, one XML token, XML nesting, text kept in memory, the output and the time are all capped.
  Sizes are counted while inflating, whatever the zip's headers claim.
- **Memory is bounded where a file can stand for more than it holds.**
  Styles, lists, cell formats, relationships, sheets and slides are capped by number (`limits.kept`), since a short tag can take much more memory than its text.
  A sheet's row is measured before it is put together, because its cells can all refer to one long shared text; a table is read `maxColumns` wide; and one paragraph or cell is kept up to the output limit.
- **A notebook is decoded cell by cell and output by output (`eachItem`),** since a small JSON value takes many times its size in memory once decoded.
- **What a file may name.**
  A part with a DTD is refused, and relationships are followed only to parts whose names match a known pattern.
- **Over a limit with text already read, the result is that text with `Truncated` set;** with none, an error.
  The same goes for running out of time.
- **At most `maxConcurrent` files are read at once,** which bounds memory; others wait until their context ends, so a request should set a deadline.
- **The last few results are kept in memory by the file's hash (`cache.go`),** so paging through a document does not read it again, and only a caller that has the file can get its text.
- **Lines are at most `maxLineBytes` long,** because the tools that page through a file do so by whole lines.
- **Each sheet gets an equal share of the output that is left,** so a long first sheet does not hide the others.

## Testing

- `docextract_test.go` — each format against files built in `fixtures_test.go`, refusals, every limit, a zip bomb, cancellation and timeouts, and two fuzz targets (`FuzzExtract`, `FuzzXMLParts`) that also check time, memory and output size.
- `ipynb_test.go` — notebooks with very many cells, outputs or lines, and damaged cells.
- `limits_test.go` — how much memory files take that repeat, define or join a lot.

## Related

- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md) — file attachments and retrieval tools.
- `internal/officecomments` edits comments inside Office files; it keeps offsets into the XML to write back, so the two share no reader.
