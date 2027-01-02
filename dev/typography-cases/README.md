# Shared typography cases

Small chapters, and how their paragraphs must be laid out. The tests of reader-kobo and
reader-xteink both play them. The rules are in the
[spec](../../docs/plans/2027-01-02-typographie-design.md) (in French).

Each client plays the files of this repository's `main` in its workflow. Try a new case on a branch
here with both clients before merging it. Lay out the chapter files as they are, byte for byte:
`measured-part` depends on the position of its paragraphs in the file.

`cases.json` is a list of cases. Each one is laid out alone, with the e-reader's setting on
"Automatic" and the reader's text justified:

- `name`: the chapter is `chapters/<name>.xhtml`;
- `why`: what the case is for;
- `kind`: `book` or `article`, given to the client as the manifest's source would;
- `blocks`: what is expected, by element `id`, in the order of the chapter.

A block lists only the fields to compare. A client fails on a field it does not know, and on an
`id` it does not find. Lengths are in em: 1 is the font size the reader chose, whatever the size of
the block. Compare them to within 0.06, which leaves room for rounding to the pixel.

| Field | Meaning |
|---|---|
| `size` | Font size of the block's text |
| `indent` | First-line indent, negative when it hangs |
| `gap` | White space between this block and the text block just above it, once margins are collapsed; line spacing is not part of it |
| `left`, `right` | Distance between the reader's margin and the block's lines, indent excluded; includes what the blocks around it add |
| `align` | `left`, `center`, `right`, or `reader` for the reader's setting |
| `bold` | Whether the text is bold |
