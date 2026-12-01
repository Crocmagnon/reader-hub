# reader-hub: importing Adobe-protected books

## Intent

Gabriel used calibre with the DeDRM and ACSM Input plugins to turn the books he buys into
DRM-free files. calibre-web is gone: books now live in BookOrbit, which has no DRM removal, and
upstream would not take one. reader-hub is the natural home: it already has a web UI behind
Authelia, a connection to each user's BookOrbit, and runs on srv-1 where Nix can provide the tools.

The goal: a user hands reader-hub an Adobe `.acsm` (or an Adobe-protected EPUB/PDF) on a web page,
and the DRM-free book lands in a BookOrbit library of their choice. From there, the existing poll
brings it into reader-hub's libraries and onto the devices like any other book.

## Goals

- A web page « Importer un livre » that takes one file: `.acsm`, `.epub` or `.pdf`.
- `.acsm`: fetch the book from the vendor (what ACSM Input did), then remove the Adobe DRM (what
  DeDRM did for Adobe books). `.epub`/`.pdf`: remove the DRM only.
- Upload the DRM-free file to the user's BookOrbit, into a library picked on the form.
- Never lose a fulfilled book: an `.acsm` can only be fulfilled a limited number of times, so once
  the protected file is downloaded it is kept until the upload succeeds, and the user can retry.

## Non-goals

- Kobo store DRM (calibre's Obok) and Kindle DRM. Gabriel's decision.
- Library loans (`adept_loan_mgt`: returning loaned books).
- Activating Adobe from the web UI. Activation is a one-time admin step (below).
- One activation per user. One activation serves the whole instance (Gabriel's decision): adding a
  user through Authelia must not need any Adobe setup.
- Batch import, a watched folder, metadata editing. BookOrbit does metadata after the upload.

## Anti-goals

- Burning an `.acsm` fulfillment on an error reader-hub could have recovered from.
- Leaving protected or DRM-free copies lying around in the state directory after a successful import.

## Change to the server spec

`2026-11-28-reader-hub-design.md` lists as a non-goal « No adding or editing books, articles or
feeds through reader-hub ». This feature is the one exception: reader-hub adds a book to BookOrbit
when the user imports a protected book. Update that line accordingly. Editing stays out.

## Approaches

1. **Web page in reader-hub (picked).** The user uploads from any browser on the tailnet (phone
   after a purchase, laptop) and sees the outcome at once, errors included. Reuses the OIDC login,
   the per-user BookOrbit connection and the forms' look.
2. Watched inbox folder in reader-hub: needs a file share to srv-1, and failures are silent.
3. A separate service: duplicates auth, configuration and deployment for one page.

Gabriel chose the web page in reader-hub.

## Tools

libgourou (nixpkgs `libgourou`, 0.8.9 at the time of writing), a reimplementation of Adobe's
RMSDK. Its CLIs are called as subprocesses, which keeps reader-hub's no-third-party-Go-dependency
rule:

- `acsmdownloader -d device.xml -a activation.xml -k devicesalt -o <out> <file.acsm>`: fulfills the
  `.acsm` and downloads the protected EPUB or PDF.
- `adept_remove -d … -a … -k … -o <out> <file.epub|pdf>`: writes a DRM-free copy.
- `adept_activate`: creates the three activation files (admin, once; not called by reader-hub).

Pass the three files explicitly with `-d -a -k`, never rely on libgourou's lookup through `$HOME`
or `$ADEPT_DIR`.

## Configuration

A new optional top-level section, instance-wide:

```json
"adobe": {
  "device_file": "adobe-device",
  "activation_file": "adobe-activation",
  "device_key_file": "adobe-devicesalt"
}
```

Each path resolves like `token_file` (relative → `$CREDENTIALS_DIRECTORY`). `Load` checks that all
three are set and never reads them.

### The working copy of the activation (decided by Claude, to check)

libgourou writes to `activation.xml` during a fulfillment: the first book from a vendor the
activation does not know yet adds that vendor's license service to the file (to be confirmed on the
first real run). Credentials are read-only and rewritten at every start, so reader-hub does not use
them directly:

- reader-hub keeps its working copy in `<state_dir>/adobe/`. At start, if that directory does not
  exist, it is created from the three configured files. The working copy is what the tools use from
  then on, and restic backs it up with the rest of the state.
- If the working copy exists and the configured files differ from it, the working copy wins and
  reader-hub logs a warning once at start. To switch to another activation, delete
  `<state_dir>/adobe/` (documented in the service comment).
- Imports are serialized (one at a time across the instance), since they share that file.

The import page exists for a user only when the `adobe` section is present **and** the user has a
BookOrbit connection. Otherwise there is no link to it and the route answers 404 like any unknown
page.

## The page

`GET /web/import` (route name is the builder's call), linked from the top navigation
(« Importer un livre », between Collections and Configuration). Behind `s.authed` like the other pages, with the same CSRF protection as the other forms.

```
Importer un livre
  Fichier       [ Choisir… ]   (.acsm, .epub, .pdf)
  Bibliothèque  [ Livres ▾ ]   (the user's BookOrbit libraries)
  [ Importer ]

Imports en attente
  Dune.epub — envoi à BookOrbit échoué (HTTP 502)   [ Réessayer ] [ Supprimer ]
```

- The library dropdown lists the libraries the user's BookOrbit token can see
  (`GET /api/v1/libraries`). If BookOrbit is unreachable, the page says so and the form is disabled
  (pending imports are still listed).
- Submitting runs the whole import within the request, then shows a message page: success with the
  book's file name and the library, or the step that failed and its error.

## Import flow

1. Check the extension (`.acsm`, `.epub`, `.pdf`, case-insensitive); anything else is refused
   before running any tool. Cap the upload size (builder's call, at least 200 MB).
2. Work in a fresh directory under `<state_dir>/imports/<user>/<id>/`.
3. `.acsm`: run `acsmdownloader`. Failure: show its error, delete the directory (nothing was
   fulfilled, or there is nothing to keep).
4. From here on, the protected file is in the directory: it is a **pending import**.
5. Run `adept_remove` on it. If the file carries no Adobe DRM, upload it unchanged (how to tell, from
   the exit status, the message, or `META-INF/encryption.xml`/`rights.xml`, is the builder's call
   after trying libgourou on a DRM-free EPUB).
6. Upload the DRM-free file to BookOrbit:
   `POST /api/v1/libraries/{id}/upload`, multipart, field `file`, with the book's file name, the
   user's BookOrbit token. Needs the BookOrbit permission « Upload books » on that token's user.
7. On success, delete the directory. On failure after step 4, keep it and show the error; the
   pending import appears on the page.

Each step has a timeout (builder's call; downloads can take a minute on a slow vendor). Tool output
(stderr) goes to the log and, trimmed, into the error shown to the user.

## Pending imports

A pending import is its directory: the protected file plus a small JSON file with the original
name, the target library id and the last error. No database table.

- **Réessayer** reruns steps 5 to 7 on the kept protected file. Never fulfills the `.acsm` again.
- **Supprimer** deletes the directory, after a confirmation like the other delete actions.
- Pending imports are per user: a user only sees and acts on their own.

## Domain and adapters

Follows the repo's layout rules (`CLAUDE.md`). Proposed split, the exact names are the builder's:

- `internal/domain/...`: the import flow above, with ports for « fulfill an ACSM », « remove DRM »,
  « list target libraries » and « upload a book », plus the pending-import store. Domain types for
  the input kind (acsm/epub/pdf) and the BookOrbit library id.
- `internal/adapters/libgourou`: runs the two CLIs. Its tests use small fake executables standing in
  for `acsmdownloader`/`adept_remove`; a real run needs an Adobe activation and stays a manual check.
- `internal/adapters/bookorbit`: gains `Libraries` and `Upload`.
- `internal/adapters/web`: the page, handlers and template.
- `cmd/reader-hub`: builds the libgourou adapter only when `adobe` is configured.

## Deployment (nixos-config, `hosts/srv-1/services/reader-hub.nix`)

- `libgourou` in `reader-hub.service`'s `path` (or the package wraps the binary with it: builder's
  call; the service unit is what matters).
- Three new agenix secrets for the activation files, given to `reader-hub.service` via
  `LoadCredential`, and the `adobe` section in the generated config.
- `reader-hub.service` today only gets the OIDC secret; the BookOrbit tokens go to the poll unit. The
  import runs in `serve`, so `reader-hub.service` also needs each user's BookOrbit token.
- BookOrbit narrows a key to the permissions it was given at creation (`narrowToApiKey`), and they
  cannot be changed afterwards. So each user gets a new BookOrbit API key, read-write with
  « Upload books » (`library_upload`), that **replaces** the current token's secret: the same agenix
  secret then serves the poll and `serve`, and the config does not change (decided by Claude, to
  check). The BookOrbit user behind it needs « Upload books » too.
- Restic already backs up `/var/lib/private`, which covers pending imports.

### One-time activation (admin)

Either reuse an existing activation (an ACSM Input account folder from calibre,
`…/calibre/plugins/DeACSM/account/`, has the same three files), or create one on any machine:

```sh
nix shell nixpkgs#libgourou -c adept_activate -u <adobe-id> -O ./adept   # or -a for anonymous
```

then encrypt `device.xml`, `activation.xml` and `devicesalt` with agenix. An anonymous activation
cannot be recreated: losing the files loses access to every book downloaded with it, so keep a copy
outside srv-1. That copy lacks the vendors added later, which is harmless: libgourou adds them again
on the next fulfillment. Document this in the service comment.

## Left to the builder

- Route names, template details, upload size cap, timeouts.
- How an unprotected EPUB/PDF is detected (step 5).
- The pending-import id and JSON layout.
- Whether the BookOrbit library list is cached for the page's lifetime or fetched per render.
