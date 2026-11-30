# Status checkboxes and random sort — short design and plan

> **For agentic workers:** subagent-driven, one PR per task merged into main before the next.

**Goal (Gabriel, 30/11):** (1) a collection can keep any combination of reading statuses, so an
« En cours » view is a collection with only « En cours » checked; (2) a « Aléatoire » sort for
« recommandation »-style collections, drawn again at every sync.

**Decisions (Gabriel):**
- Status is three checkboxes: « Non lus », « En cours », « Lus ». **No box checked is invalid**
  (validation error on the form, same mechanism as other field errors). A new collection's form
  starts with « Non lus » and « En cours » checked (his most common case); same default for a new
  group's template.
- Random is truly random at every manifest build (every sync), no seed, nothing stored. Documents
  being read stay beyond the maximum as today (existing `Members` rule).
- Existing data keeps its meaning: « Toutes » → all three; « Pas encore lues » → unread + reading.
- The Kobo client needs no change: `status` is an opaque string there, order comes from ranks.

**Global constraints:** CLAUDE.md layout rules; production DB at schema v6 with live data;
migrations append-only (v7); device protocol additive/compatible; web pages work without JS; live
preview (htmx) keeps working; current CSS.

## Task 1: Status as a set of statuses

**Domain** (`internal/domain/hub/library.go`, `validate.go`):
- `StatusFilter` becomes a bit set: `const ( Unread StatusFilter = 1 << iota; Reading; Read )`,
  `AllStatuses = Unread|Reading|Read`, `NotRead = Unread|Reading` (keep the name, now a value of the
  set). Remove `Any`. `func (f StatusFilter) Has(s reading.Status) bool`.
- `Members`: keep a document iff `lib.Status.Has(states[d.ID].Status())` (a document without state
  counts as unread, as today). The "being read stays beyond the maximum" rule is unchanged.
- Validation: `Status == 0` or any bit outside `AllStatuses` → field error `status` with problem
  « choisissez au moins un statut » (wire it into the existing problem messages).
- Templates of groups (`Repeat.Template.Status`) follow the same rules.

**Storage** (`internal/adapters/sqlite`): migration v7 converts stored values — `libraries.status`
and the `Status` field inside `library_groups.template` JSON — old `Any`(0) → 7, old `NotRead`(1) → 3.
Check first how status is stored today (integer or text column, JSON number) and convert exactly
that representation; a test migrates a v6 database holding one « Toutes », one « Pas encore lues »
collection and one group template of each, and checks the decoded `StatusFilter`s.

**Config** (`internal/adapters/config`): `"any"`/`""` → `AllStatuses`, `"not_read"` → `NotRead`;
also accept a list form only if trivial — otherwise not (YAGNI, collections live in the DB).

**Wire** (`internal/adapters/httpapi/wire.go`): `status` stays a string: `AllStatuses` → `"any"`,
`NotRead` → `"not_read"`, other sets → the checked names joined by `,` in the order
`unread,reading,read` (e.g. `"reading"`). Test the three cases.

**Web** (`internal/adapters/web`, `layout.html` `filters`, previews, home): the radio becomes three
checkboxes `status=unread|reading|read` (multi-value), parsed into the set; new collection/group
forms default to Unread+Reading; edit forms check the stored ones; summary text: « toutes » for all
three, « pas encore lues » for unread+reading, otherwise the checked labels joined (« en cours »).
Live preview uses the same parser. Tests: create with only « En cours » → stored `Reading`, preview
lists only documents being read; none checked → 422 with the message, nothing stored; defaults on
the new form; summary texts.

Commit: `feat: filter collections by any set of reading statuses`.

## Task 2: Random sort

- `SortRandom SortField = "random"`, accepted by validation. In `Members`, when the **first** sort
  key is random, shuffle the kept documents (`math/rand/v2`, `rand.Shuffle`) instead of sorting
  (later keys ignored); a random key in second position is rejected by validation (simplest) —
  field error on sort with « Aléatoire ne peut être qu'en clé principale ». Apply the maximum and
  the being-read rule exactly as today (on the shuffled order).
- Tests: with a random first key, members are a permutation of the filtered set and the maximum
  holds (do not assert a specific order); two builds over 20 documents are not always identical
  (loop a few times, tolerate equality once); random in second position rejected.
- Web: option « Aléatoire » in the sort select (both keys' select may show it; validation rejects it
  second); preview pages and the live preview show under the list « Tirage aléatoire : la liseuse
  recevra un autre tirage à chaque synchronisation. » when the first key is random. Sort summary
  shows « Aléatoire ».
- Wire: the sort key string `random` is sent as is (the Kobo ignores sort keys).

Commit: `feat: random sort for recommendation collections`.

## Task 3: Deploy on srv-1

Same procedure as the groups slice (sqlite `.backup` to `reader-hub.db.slice-status` before, schema
6 → 7, nixos-config PR merged by the controller, `mise run srv-1`). Verify: schema 7; existing
collections keep their members (compare a Kobo sync before/after with ~/reader-hub-kobo.token: same
documents and ranks for non-random collections); `status` strings unchanged (`any`/`not_read`) for
existing collections; polls OK. Rollback: stop units, revert the v7 conversion
(`UPDATE … 7→0, 3→1`, other values → 0), `schema_version = 6`, revert the nixos-config commit,
deploy.
