# Sync cases shared by the two clients

Date: 2027-01-01 · Status: accepted

## Context

reader-kobo and reader-xteink each implement the reading-state rules of the spec, with their own
tests. The rule after a server restore was fixed in one and stayed wrong in the other
([issue 145](https://github.com/Crocmagnon/reader-hub/issues/145)).

## Decision

- `dev/sync-cases/cases.json` holds the cases, and each client has one test that plays them.
- A case is a list of events (sync, page read, mark, lost answer) and what must then be true,
  not a state before and a state after: the two clients store their state differently, and events
  only need what both offer.
- The clients read the file from a checkout of reader-hub, in the end-to-end workflow that already
  has one. Without a checkout, the test is skipped.

## Rejected options

- A copy of the file in each client: it would drift, which is the defect to avoid.
- Playing them in the clients' unit test workflows: reader-hub's pull requests do not run those.
- Fractions computed from a text: the two engines do not count text the same way.

## Consequences

- A case that a client fails turns its end-to-end workflow red: fix the client before merging the
  case here.
- Not covered for now: a page read while a sync is in flight, the document open during a sync, a
  client that restarts between two steps. Each client keeps its own tests for them.
