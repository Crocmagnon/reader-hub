# reader-hub: display order of collections and groups

## Intent

The Kobo's top bar lists groups and lone collections alphabetically, and so does a group's content:
Gabriel put manual collections in his Readeck group and they show mixed, alphabetically, with the
generated ones. He wants to choose the order. His words: manual collections show before the
generated ones in a group, and he does not want to order the generated ones.

## Goals

- **Top level**: groups and collections without a group form one list, in an order Gabriel sets.
- **In a group**: the group's manual collections first, in an order Gabriel sets; then the
  generated collections, alphabetically (as `hub.Expand` already orders them). Generated
  collections are not orderable.
- A new collection or group goes last among its siblings (top level, or its group's manual
  collections). A collection moved into another group (or out of one) goes last there.
- A **separate web page**, `/web/order` ("Ordre d'affichage"), linked from the home page: the tree
  above, with ↑ ↓ buttons on every orderable item; a click swaps the item with its neighbour, with
  htmx (no full reload; without JS the buttons still work as plain POST + redirect). The first item
  has no ↑, the last no ↓. Generated collections are listed under their group, greyed, without
  buttons. The home page's layout does not change.
- The **Kobo** shows directories in the server's order when the library is fed by reader-hub
  (virtual directories). Elsewhere (plain Plato libraries) the alphabetical sort stays.

## Non-goals

- Ordering generated collections, drag and drop, ordering devices or sources.
- Any change to the document sorts (Gabriel is fine with "Série" = series name then number).

## Constraints

- The protocol does not change shape: the manifest's `libraries` array is sent **in display
  order** (top-level items in order; a group's place is that of its first library; inside a group,
  manual collections in order then generated ones). The Kobo derives the order of the directories
  from the first appearance of each directory in that array. A client built before this change
  keeps working (it sorts alphabetically, as today).
- The domain keeps reading and writing whole lists (`changeLibraries` / `changeGroups`); the order
  is stored in the existing `position` columns of `libraries` and `library_groups`, which are
  today written as the slice index of each list separately.

## Approaches

1. **Shared position numbering (chosen).** Libraries and groups carry an explicit position. Top-level
   items (groups and ungrouped collections) share one numbering; a grouped collection's position is
   its rank among its group's manual collections. The domain renumbers (0..n) after every change, so
   a new or moved item given a "last" position lands last. No schema change: the columns exist.
   Existing data has overlapping 0..n numberings for groups and collections; the first read
   interleaves them deterministically (ties: collections before groups, then the current order),
   and the first move renumbers.
2. A per-user stored "home order" list of item IDs (new column, schema v8). Rejected: a second
   source of truth to keep in sync with every create, delete and regroup.
3. Ordering on the Kobo. Rejected: the order would not follow to other devices and the web page.

## Decided

- Page `/web/order`, ↑ ↓ with htmx, accueil inchangé (Gabriel).
- Manual before generated, generated alphabetical and not orderable (Gabriel).
- Kobo: virtual directories keep the server's order; the Plato alphabetical sort is kept elsewhere.

## Left to the builder

- Names of the domain operation (e.g. `MoveLibrary` / `MoveGroup` with a direction) and of the
  routes, as long as the moves are POSTs protected like the other forms.
- Whether position is a field on `Library`/`Group` or kept implicit in the slices' order plus a
  top-level index for groups, as long as the behaviour above holds and the whole-list writes stay.
- Ordering of the web page's preview of a group (manual first, then generated) follows the same rule
  if it is cheap; not required.
