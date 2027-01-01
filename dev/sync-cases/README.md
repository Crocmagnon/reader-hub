# Shared sync cases

`cases.json`: what a client must do with its reading state, whatever its own data model. The tests
of reader-kobo and reader-xteink both play it. The rules are in the
[spec](../../docs/superpowers/specs/2026-11-28-reader-hub-design.md), "Reading state and
reconciliation".

Each client plays the file of this repository's `main` in its end-to-end workflow, and
`client-scenarios.yml` plays the one of a branch here. So a new case is tried on both clients in
the pull request that adds it; if it shows a defect, fix the client first.

## Format

A list of cases, each with a `name` and `steps`, played in order on a new client that knows one
document. A client fails on a step or a field it does not know. Positions are fractions of spine
document 0.

| Step | What happens |
|---|---|
| `{"sync": STATE, "tokens": {…}}` | The whole queue is sent, and the server answers with STATE. The file it names is downloaded, then the document is opened where the client puts it and closed, no page turned (unless it is unread: it is not opened). `tokens` (optional): token → cycle number. |
| `{"lost": true}` | The whole queue is sent and the answer never comes. |
| `{"read": 0.3, "as": "w1"}` | The document is opened, read to that fraction and closed. `as` names the update it queues. |
| `{"mark": "unread", "as": "u", "token": "t"}` | The document is marked unread. `token` names the cycle token the client generates. |
| `{"mark": "read", "as": "r"}` | The document is marked read. |
| `{"expect": {…}}` | What must be true now, see below. |

STATE: `cycle`, `status`, `fraction`, `rev` (position revision), `write` (ID of the position's last
write: a name given by `as`, otherwise another writer's), `file` (version, `v1` when absent).

`expect`:

- `queue`: every update waiting, in order. Only the fields listed are compared: `kind`, `fraction`,
  `file`, `cycle`, `cycle_token`, `new_cycle_token`, `base_rev`, `prev_write` (a name, `""` for
  none), `as` (it is the update of that name). An update sent again under a new ID has no name;
- `position` (optional): where the document opens, `0` when the client knows no position;
- `status` (optional): `unread`, `reading` or `read`, as the client shows it.
