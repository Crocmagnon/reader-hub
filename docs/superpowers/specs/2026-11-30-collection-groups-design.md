# reader-hub: collection groups, and books by author and series

## Intent

Gabriel's collections are flat: every collection is one entry in the Kobo's top bar. As soon as he
wants "one collection per Readeck label" (17 labels) or "one per author" (35 authors among his 81
books), the bar fills up and the collections have to be created and kept up to date by hand.

He wants **groups**: a group is one entry in the top bar; opening it shows its collections. Some
groups are filled by hand, others are generated: "Readeck and Miniflux, one collection per label,
this sort, this limit", which gains a collection by itself when a new label appears. The definition
stays on the server; the devices only display what they receive.

Alongside, the collection model learns about books: filter and sort by author, series and number in
the series. Gabriel noted that this is an evolution of the collections spec, independent of groups;
it is in this document because "one collection per series" needs the series data.

## Goals

- A **group** has a name. A collection belongs to at most one group (Gabriel: "au pire on en crée
  deux"). A collection without a group shows alone in the top bar, as today.
- A group may **repeat**: it then carries the same definition as a collection (sources, labels and
  excluded labels, status, authors, series, sort, maximum) plus a **repeat by**: label, author or
  series. reader-hub generates one collection per value found among the documents that pass the
  group's filter. Gabriel's rule: *"le tri et la limite s'entendent par collection générée, le reste
  est un filtre global"*.
- Every value gets its collection, even with one document (Gabriel chose this over a minimum count:
  less code, more natural). A generated collection with no member is not sent (it is not shown).
- Generated collections are **computed, never stored** (Gabriel agreed): one function turns groups
  plus documents into ordinary collections, called wherever collections are listed (device manifest,
  web home page and counts). Nothing to keep in sync between the poller, the web UI and device syncs.
- A group may also hold hand-made collections (a collection's "group" field), repeating or not.
- **Collections** (and repeating groups) gain: filter by authors (any of), filter by series (any
  of), sort by author and by series (series name, then number in the series).
- **Documents** gain a series and a number in the series, read from BookOrbit (`seriesName`,
  `seriesIndex` on the catalogue card). Readeck and Miniflux documents have none.
- **Kobo**: the top bar shows groups and lone collections; tapping a group opens a second row with
  its collections (Plato already draws this: verified in the emulator on 30/11, two levels, the row
  wraps and pages with an arrow beyond four lines). Plato's own book metadata gets the series and
  number, so its own sort and display by series work too.
- **Web UI**: groups can be created, edited, deleted; the collection form gains "Groupe", the new
  filters and sort keys; the home page shows groups with their collections.

## Non-goals

- Nested groups (one level only).
- Per-generated-collection settings (hiding one label, renaming one author). Generated IDs are
  stable (below), so a small override table keyed by them can come later.
- A minimum document count per generated collection (option B, set aside by Gabriel).
- Series for articles (Readeck, Miniflux).
- Any change to how the X4 client (not written yet) will display groups: the protocol carries the
  group; each client decides.

## Anti-goals

- The device computing collections from labels or authors: definitions live on the server only.
- Generated collections drifting out of date (a new label not showing up until something is
  re-saved): computing them at use time rules this out.
- Breaking today's flat collections: a collection without a group, a device that ignores the new
  field, behave exactly as now.

## Constraints

- Production database: schema v5 (slice 3 + "Sources"), live data. Migrations are append-only; take
  a `.backup` before deploying, as for every slice.
- Go layout rules (CLAUDE.md): the domain declares ports and never imports adapters; strongly typed
  domain types (`LibraryID`, `GroupID`).
- Web UI: server-rendered HTML embedded in the binary, every page works without JS, current CSS.
- Kobo client: reader-kobo (Rust, Plato fork). Changes stay in `crates/core/src/reader_hub/` and the
  smallest possible hooks into Plato (`library.rs` virtual directories, the navigation bar sort).

## Approaches considered

- **Where generated collections are computed.**
  - *Device side*, from the documents' labels and authors: rejected, contradicts "the server defines,
    the device displays" and would be redone by every client.
  - *Stored rows*, regenerated on change: generated collections would be ordinary rows for the rest
    of the code, but they would have to be refreshed at three moments run by two processes: the poll
    (a label appears), a template edit in the web UI, and a device sync (with "not read yet", reading
    the last document of a collection empties it, and empty generated collections are hidden).
    Rejected.
  - **Computed at use time (picked, agreed with Gabriel).** One pure domain function
    `Expand(libs, groups, docs, states) []Library`: everything downstream only sees ordinary
    collections.
- **Collection per value: every value, or a minimum count.** Every value (picked by Gabriel); a
  minimum is the same thing with a threshold and can come later.
- **How the device shows a group.** Plato's navigation bar already shows a second row for the
  children of the selected directory (emulator check, 30/11): groups become virtual directories with
  the group's collections as sub-directories, no new widget.

## Design

### Model (domain)

```
type GroupID string   // like LibraryID: [a-z0-9-], unique per user, not "new"

type Group struct {
	ID     GroupID
	Name   string
	Repeat *Repeat // nil: a plain group, filled by hand only
}

type Repeat struct {
	By       RepeatKey // "label" | "author" | "series"
	Template Library   // its ID, Name and Group are ignored
}
```

`Library` gains:

- `Group GroupID` (empty: no group);
- `Authors []string` (any of; empty = all) and `Series []string` (any of; empty = all), exact match
  like `Labels`;
- sort fields `author` (first author, case-insensitive) and `series` (series name case-insensitive,
  then number ascending; documents without a series last), next to `added` and `title`.

`Document` gains `Series string` and `SeriesIndex float64` (BookOrbit's index can be fractional, e.g.
2.5; 0 when absent).

### Expansion

`Expand` returns the user's hand-made collections followed by the generated ones, each a plain
`Library`:

1. Take the documents a repeating group's template keeps **ignoring its sort and maximum** (the
   global filter: sources, labels, excluded labels, status, authors, series).
2. Collect the distinct values of the repeat key among them: every label of each document (a
   document with three labels is in three collections), every author, its series. Documents without
   any value (no series, no author) are in no generated collection. An **excluded label never
   becomes a collection**. **When the template filters on the repeat key itself, only the listed
   values are generated** (Gabriel, 30/11, option A): a group "by label" filtered on
   `go, securite, reseau` generates exactly those three, never "ingenierie" carried by an article
   also labelled `go`. Same for "by author" with an authors filter and "by series" with a series
   filter. Without such a filter, every value found is generated.
3. For each value: a collection with `ID = <group id>:<value as written>`, `Name = <value>`,
   `Group = <group id>`, the template's filter plus "has this value", the template's sort and
   maximum. Members are computed by the existing `Members` function.
4. Drop generated collections with no member.

The `:` makes generated IDs disjoint from hand-made ones (hand-made IDs are `[a-z0-9-]`). Values are
used as they are: the wire carries the ID as a JSON string; the device names the directory from the
collection's `Name` (see the Kobo section for the `/` rule).

Order: hand-made collections in their stored order, then groups in their stored order, generated
collections inside a group sorted by name case-insensitively. (Plato re-sorts directories by name
anyway; the order matters for the web UI.)

### Storage (sqlite, migration v6)

- `groups (user_id, id, position, name, repeat_by, template)`: `repeat_by` NULL for a plain group,
  `template` the JSON of the template collection's filter/sort/max (same encoding as the library
  columns use today, or columns — builder's call, simplest wins).
- `libraries` gains `group_id TEXT NOT NULL DEFAULT ''`, `authors`, `series` (JSON, `'[]'`).
- `documents` gains `series TEXT NOT NULL DEFAULT ''`, `series_index REAL NOT NULL DEFAULT 0`.
- Deleting a group: its hand-made collections lose their group (they become lone collections); the
  web UI's confirmation page says so.

### BookOrbit

The catalogue card already carries `seriesName` and `seriesIndex` (checked on srv-1, 30/11: 7 series,
"Arsène Lupin" has 24 books). The adapter fills `Item.Series` / `Item.SeriesIndex`; the poller copies
them into the document. A change of series alone updates the document (no new file version).

### Device protocol

`library` gains `"group": "<group id>"` (empty for none) and the manifest gains
`"groups": [{"id", "name"}]`, so a device can name a group's directory. Generated collections are
ordinary entries of `libraries`. Documents gain `"series"` and `"series_index"`. Old devices ignore
the new fields and keep showing every collection flat (no regression, just a long bar).

### Kobo (reader-kobo)

- `virtual_dirs`: a collection with a group goes under `home/<group name>/<collection name>`; lone
  collections stay at `home/<collection name>`. A `/` in a name is replaced by `∕` (U+2215).
- `home/<group name>` lists the union of its collections (every document once, first collection
  then rank, like `home` today); Plato's sort setting applies as elsewhere.
- Directory names in the navigation bar sort case-insensitively (today "ARTICLE 19" sorts before
  "Adam"); accents: compare with a simple fold (lowercase) — builder's call if Plato already has a
  collation helper.
- `info_from_manifest_document` fills Plato's `series` and `number` from the document.
- A group or collection name equal to a lone collection's name, or a hand-made collection named like
  a generated one in the same group: the device suffixes " (2)" — must not crash.
- A group with no collection to show (a plain group still empty, or a repeating group whose generated
  collections are all empty) is not sent in `groups` (my call, approved by Gabriel: "empty = hidden",
  no empty directory in the bar).

### Web UI

- Home: a "Groupes" section (or groups shown inline in the collections table with their collections
  indented — builder's visual call, current CSS). Each repeating group shows its repeat key and how
  many collections it generates now.
- Group form: name; "Répéter par : aucun / étiquette / auteur / série"; when repeating, the same
  fields as the collection form (filters, sort, maximum), the help text saying the sort and the
  maximum apply to each generated collection. Without JS, the template fields are always shown and
  ignored for a plain group.
- Collection form: "Groupe" (select: none + the user's groups), "Auteurs", "Séries" (comma-separated,
  like labels), sort keys gain "Auteur" and "Série".
- Validation (domain `ValidateLibraries` / a `ValidateGroups`): group IDs unique and not `new`, a
  collection's group exists, the repeat key valid. Hand-made collection names stay unique across the
  user's collections, groups or not (my call, approved by Gabriel).

### Testing

- Domain: `Expand` table tests (labels with a document in several, an excluded label never generated,
  a value whose members are all read under "not read yet" disappears, max per generated collection,
  documents without series), sort by author / series and the new filters.
- sqlite: migration v5 → v6 on a v5 database with data, round-trips.
- Web: create a plain group, a repeating group, assign a collection, delete a group.
- E2E (cmd/reader-hub): a repeating group by label reaches the device as one collection per label
  with `group` set; a new label on the source shows up after one poll and one sync.
- reader-kobo: `virtual_dirs` with groups (unit test next to the existing ones), emulator check of a
  group row.

## Left to the builder

- Template storage (JSON column vs columns), the exact home-page layout, the case-insensitive
  collation detail on the device, the duplicate-name suffix.
- Slicing into tasks (server model + expansion, BookOrbit series, protocol + Kobo, web UI, deploy).
