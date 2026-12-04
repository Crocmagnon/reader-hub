# reader-hub: exclude series from a collection

## Intent

Gabriel (4/12): « je voudrais faire une collection qui exclut une série, l'interface ne le permet
pas ». Collections are rule-based (sources, labels, authors, series, status); only labels have an
exclusion ("Sauf les étiquettes"). The gap is in the model too: `Library` has no excluded series,
the database has no column for it, and no API offers it. The only workaround, listing every other
series in "Séries", drops the books without a series and misses series added later.

## Goals

- A collection (and a repeating group's template) gains **excluded series**: none of; empty =
  nothing excluded. It wins over the series filter, like excluded labels win over labels.
- It is a rule: a book added later to an excluded series is excluded with no action.
- A book without a series is never excluded.
- In a group repeated by series, an excluded series never becomes a collection (follows from the
  filter: kept books carry no excluded series).

## Non-goals

- "Sauf les auteurs" (Gabriel picked option A, without it).
- Excluding books one by one (option B, set aside).

## Approaches

- **A (picked by Gabriel, 4/12)**: a "Sauf les séries" field under "Séries", same shape as "Sauf
  les étiquettes" (comma-separated, completed from the known series).
- A+: A plus "Sauf les auteurs" by symmetry. Not asked for.
- B: a per-book exclusion list. Does not follow books added later to the series, heavier.

## Design

- Domain: `Library.ExcludedSeries []string`; `Members` drops a document whose `Series` is in it.
  An empty `Series` never matches (empty values are not accepted by the form's split).
- SQLite: migration v8 adds `libraries.excluded_series TEXT NOT NULL DEFAULT '[]'`, read and
  written like `excluded_labels`. Group templates are stored as the JSON of a `Library`: the new
  field is carried with no migration (absent = nil = nothing excluded).
- Web: the shared filter card gains "Sauf les séries" (`excluded_series`) under "Séries", with the
  series datalist. The collection form and the repeating group form both use that card.
- The home page's one-line summary of a collection adds "sauf les séries <list>" when some are
  excluded (review of #109).
