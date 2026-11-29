# reader-hub: first web UI (stage C)

## Intent

reader-hub's libraries (called **collections** in the UI) live in `/etc/reader-hub.json`, generated
by nixos-config: changing a filter means a commit and a deployment. Devices are paired with a CLI
command run through `systemd-run` on srv-1, and cannot be listed or revoked at all.

Gabriel's request: "a web interface, at least minimalist, to authorize/revoke e-readers and manage
the collections, so we end the static config file. Domain + adapters as usual. Authelia."

The server design (`2026-11-28-reader-hub-design.md`, binding) announced this as **stage C**: "a
small web page for managing libraries, behind OIDC", with a device authorization flow, and kept the
slots for it (users' OIDC column, libraries imported into tables with stable IDs). This document
designs that page, and nothing of stage B.

## Goals

- Log in through Authelia (OIDC), as a user declared in reader-hub's configuration.
- Devices: list them (name, client type, added, last sync), add one (its token shown once), revoke
  one (its token is refused at once).
- Collections: list them (with how many documents each holds right now), create, edit and delete
  them, with the same rules as today's configuration.
- The configuration file stops being the source of truth for collections: they are imported once
  into the database, then managed only through the web UI.

## Non-goals

- **No device pairing flow (short code shown on the device, approved on the web) in this slice**
  *(controller's ruling, after the evaluation in "Next slice: device pairing flow")*. The Kobo client
  reads its token from `Settings.toml` today and keeps doing so: adding a device on the web and
  copying its token covers the need. The flow is sketched below as the next slice; it calls the same
  "add device" service and changes nothing designed here.
- No source credentials (Readeck, Miniflux tokens) in the web UI or the database: they stay agenix
  secrets referenced by the configuration (designer's call, as the controller asked).
- No user management: users stay declared in the configuration (see "Users").
- No reordering of collections: a new one is appended after the others *(designer's call)*. The
  order is the one devices display; changing it is a later improvement (a "position" field or
  up/down buttons).
- No document browsing, reading state editing, or anything of stage B.
- No audit log beyond the service's log lines.
- No device rename and no label suggestions in the collection form *(controller's ruling, cuts
  after review)*: revoking and re-adding covers a wrong name.

## Anti-goals

- The web UI must never weaken the device API: no new way in for a device token, no change to
  `/api/v1/*`, and the public vhost keeps serving the device API only.
- No route under `/web/` may act without a valid session, and no handler may take the user from
  anything but the session.
- One user must never see or change another user's devices or collections (server design
  anti-goal); another user's ID answers like a missing one.
- A device token is never stored or logged in clear, and never shown again after the page that
  creates it.
- No authentication bypass in the shipped binary, not even a "dev mode" flag.

## Constraints

- Go layout rules from `CLAUDE.md`: the domain declares ports and never imports an adapter, adapters
  never import each other, `cmd/` wires them; domain types strongly typed.
- **Dependency policy** (`CLAUDE.md`): `modernc.org/sqlite` was the only third-party dependency.
  This slice adds **`github.com/coreos/go-oidc/v3` and `golang.org/x/oauth2`** (with go-oidc's own
  `github.com/go-jose/go-jose/v4`) as an explicit, documented exception *(Gabriel's decision)*: login
  security is a place for mature, widely reviewed code, not a reimplementation. `CLAUDE.md` says so;
  no other dependency comes with this slice, and `vendorHash` in `flake.nix` changes once, for them.
- **Simple frontend** *(Gabriel's decision)*: server-rendered HTML with `html/template` and CSS, no
  Node or any other frontend build stack, no JavaScript framework. htmx and/or a pinch of vanilla
  JavaScript are allowed where they add real value (a confirmation before revoking, an inline
  update), never as a requirement: **every page works without JavaScript**. Every asset (CSS, and any
  JS or vendored htmx file) is embedded in the Go binary with `embed`; no CDN, no build step. French
  UI strings, accessible forms.
- The database is at schema version 2 on srv-1: every change is a numbered migration
  (`internal/adapters/sqlite/store.go`, `migrations`), `schema.sql` stays the v1 baseline.
- Deployment through nixos-config: Authelia client registration in `authelia.nix`, client secret as
  an agenix secret (created by the controller), Caddy vhost.
- reader-kobo is unaffected: same API, and a revoked token gets the 401 it already maps to
  `HubError::Unauthorized` (`crates/core/src/reader_hub/adapters/wire.rs`).

## Approaches considered

### Authentication

- **(a) Caddy `forward_auth` to Authelia**, the app trusting `Remote-User` on the web routes. This is
  how calibre-web and the *arr apps are protected (`import sso` in `authelia.nix`). Shortest to
  build: no OIDC code, no session, no client secret. But reader-hub would trust a header on a port
  (`127.0.0.1:8020`) every local process on srv-1 can reach, so making it safe needs a separate
  listener for the web routes, or a unix socket readable by Caddy only, or a shared secret header
  set by Caddy; and Authelia's portal cookie is scoped to `srv-1.augendre.info`, which ties the UI to
  a tailnet-only vhost forever.
- **(b) OIDC client in reader-hub (picked; Gabriel's preference)**, like Miniflux, Readeck and
  Paperless. reader-hub trusts nothing from the reverse proxy: it verifies the login itself and
  keeps its own session. It costs an OIDC client (two libraries, see below), a session table and one
  agenix secret. No strong reason against it was found: forward_auth would be shorter, but its header trust is the weaker design, and OIDC keeps the option of a public
  UI open with a Caddy change only. The server design already planned "behind OIDC".

### OIDC client: dependencies

- Standard library only: discovery, PKCE and the token request are short, and so is JWKS
  verification with `crypto/rsa` / `crypto/ecdsa`, about 200 lines in all. It kept the dependency
  policy intact, but it is security code reader-hub would own and get right alone (algorithm
  confusion, key rotation, claim checks). Rejected *(Gabriel's decision)*.
- **`golang.org/x/oauth2` + `github.com/coreos/go-oidc/v3` (picked; Gabriel's decision)**: the
  standard pair in Go. `x/oauth2` does the code flow and PKCE (`GenerateVerifier`,
  `S256ChallengeOption`, `VerifierOption`); go-oidc does discovery, **the ID token's signature against
  the issuer's JWKS** (key cache, refetch on an unknown `kid`, so Authelia's key rotation needs no
  restart), and the `iss`, `aud` and `exp` checks. reader-hub checks the nonce itself, as go-oidc
  documents. The exception is written into `CLAUDE.md`.

### Mapping the logged-in identity to a reader-hub user

- **By OIDC subject (`sub`)**, the slot the server design kept. Authelia's `sub` is an opaque UUID it
  generates per username and stores in its own database: Gabriel cannot know it in advance, so it
  would have to be bound on first login (match the username, then store the `sub`), and it changes
  if Authelia's database is ever lost, locking the user out until an unbind command exists.
- **By username (picked)** *(designer's call)*: each configured user declares its Authelia username
  (`login`), matched against `preferred_username`. Authelia's usernames live in an agenix file only
  the admin edits, so they are as trustworthy as the configuration itself. The mapping is **not
  stored**: `cmd/` hands the domain the configured login → user map, like the configured sources
  *(review)*, so a user removed or renamed in the configuration loses web access at the next start.
  The `users.oidc_subject` column stays as it is, unused.

### CSRF protection

- **Hidden token per form**: the classic, but a token to generate, store with the session, and thread
  through every template.
- **`http.CrossOriginProtection` (Go 1.25+, picked)** *(designer's call)*, wrapping every `/web/`
  route: it rejects non-safe requests whose `Sec-Fetch-Site` is not `same-origin` (or, without that
  header, whose `Origin` does not match the `Host`), which every browser in use sends. **This is the
  effective layer** *(corrected after review)*: the `SameSite=Lax` session cookie does nothing
  against a page on a sibling subdomain of `augendre.info` (same site, so the cookie is sent), and
  only covers truly cross-site requests. `CrossOriginProtection` rejects both same-site and
  cross-site origins, which the tests check. The controller's brief said "SameSite + token"; this
  replaces the token with the standard library's protection.

### Where the web UI is served

- Separate port: needed only to fence a trusted header, which OIDC does not have. Rejected.
- **Same listener, path prefix `/web/` (picked)** *(designer's call)*. Only Caddy decides which
  hostname exposes what (see "Deployment").

## Design

### Users

- Users stay declared in the configuration *(designer's call)*: they carry their source connections,
  whose credentials stay agenix secrets, so a user created on first login would have nothing to read.
  Each configured user gains an optional **`login`** (Authelia username). A user without one cannot
  use the web UI; two users with the same login are a configuration error.
- At each start, the configured users are upserted as today (`PutUser`, unchanged).
- `cmd/` hands `ManageService` the configured **login → user** map. A login that is not in it gets a
  403 page ("Ce compte Authelia n'a pas d'accès à reader-hub."), and no session. Authelia's own
  authorization policy (`admins_et_famille`) is the first fence; reader-hub's user list is the
  second.

### Login flow (OIDC authorization code + PKCE)

Configuration, new optional `web` section; absent, the web routes are not mounted (dev stack, tests,
and any deployment that does not want the UI):

```json
"web": {
  "url": "https://reader-hub.srv-1.augendre.info",
  "device_url": "https://reader-hub.srv-1-pub.augendre.info",
  "oidc": {
    "issuer": "https://auth.srv-1.augendre.info",
    "client_id": "reader-hub",
    "client_secret_file": "oidc-client-secret"
  }
}
```

`url` is the UI's public origin: the redirect URI is built from it (`<url>/web/auth/callback`),
never from the request's `Host`. `device_url` is the device API's public origin, shown in the lines a
new device pastes into its settings. Both must be **origins only**: scheme `https`, a non-empty
host, an empty path (a trailing `/` is rejected), no query and no fragment *(review)*.
`client_secret_file` follows the `token_file` rule: an absolute path is kept, a relative one is
joined to `$CREDENTIALS_DIRECTORY`. Only `serve` reads it, at start; `config.Load` never opens or
stats it, so `poll` and `device-add` do not need the credential (the serve process is long-running;
a rotated secret needs a restart, which nixos-config's `restartTriggers` gives). The web adapter's
constructor takes the secret's **value** and an `*http.Client` (with a timeout), used both for
`oidc.ClientContext` and as the `x/oauth2` context's client; tests pass the TLS fake issuer's
`Client()`.

1. A `GET` on a `/web/` page without a valid session redirects to `GET /web/login`. A `POST`
   without one answers 401 with a page linking to `/web/login` (never a redirect to Authelia: the
   form's data would be lost silently anyway).
2. `/web/login` builds the go-oidc provider (`oidc.NewProvider`, discovery) on first use and keeps
   it, under a mutex. It is built with `oidc.ClientContext(context.Background(), client)` (the
   constructor's `*http.Client`), never the request's context (go-oidc keeps that context for its later JWKS fetches). Lazily,
   so that Authelia being down never stops reader-hub from starting; a failed discovery is retried on
   the next login. It generates `state` and `nonce` (32 random bytes, base64url) and a PKCE verifier
   (`oauth2.GenerateVerifier`), stores them in a short-lived cookie `__Host-reader-hub-login`
   (HttpOnly, Secure, SameSite=Lax, Path=/, Max-Age 10 minutes), and redirects to
   `AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))` with scopes
   `openid profile`.
3. `GET /web/auth/callback?code=…&state=…`: the `state` must equal the cookie's (constant-time
   comparison), else 400. `Exchange(code, oauth2.VerifierOption(verifier))` posts to the token
   endpoint with `client_secret_basic`. The ID token is verified by go-oidc's `IDTokenVerifier`
   (signature against the JWKS, `iss`, `aud` = client ID, `exp`), with `SupportedSigningAlgs` limited
   to RS256 and ES256 (what Authelia signs with, depending on its issuer key); then reader-hub checks
   `nonce` equals the cookie's.
4. `preferred_username` comes from **`Provider.UserInfo`** with the access token *(controller's
   ruling: as Miniflux does, no claims policy change in Authelia; Authelia 4.39, srv-1 runs 4.39.20,
   leaves it out of the ID token by default)*, whose `sub` must equal the ID token's.
5. reader-hub looks the login up in the configured map and creates a session; a session cookie the
   browser already had is deleted first. The callback always answers `303` to `/web/`: no
   "return to" URL, so no open redirect to guard. The login cookie is cleared in every case. An
   `error` parameter from Authelia shows an error page with a link to retry; its
   `error_description` is rendered as escaped text. The code, ID token and access token are never
   logged.

### Sessions

- Server-side, in SQLite *(designer's call)*: a random 32-byte token in the cookie
  `__Host-reader-hub-session` (HttpOnly, Secure, SameSite=Lax, Path=/), stored as its sha256 (the
  existing `hub.TokenHash`), with its user and expiry. Revocable and no signing key to manage, unlike
  a signed cookie.
- `SessionUser` accepts a session only if its user is a **value** of the configured login → user
  map; otherwise (user removed from the configuration, or kept but with its `login` removed or moved
  to another user) it deletes the session and refuses it.
- Fixed lifetime of 30 days, matching Authelia's `remember_me` of one month; expired sessions are
  deleted when a new one is created.
- `POST /web/logout` deletes the session and the cookie, then shows a "Déconnecté" page; without a
  valid session it still clears the cookie and shows the same page (it is the one `POST` that does
  not answer 401). The
  Authelia session stays (logging in again is then silent); Authelia has no RP-initiated logout to
  call, and none is needed.
- Browsers accept `Secure` cookies on `http://localhost`; Go's `cookiejar` does not, hence TLS test
  servers (see "Testing").

### Devices

- **List**: name, client type (`kobo`, `crosspoint`), date added, last sync ("jamais" when none).
  Devices paired before this slice show "—" as date added.
- **Last sync is tracked** *(designer's call)*: it is what tells an old device from a current one
  before revoking it. It is written once per `POST /api/v1/sync`, inside the sync's transaction
  *(controller's ruling)*; file downloads do not touch it. Server time, never the device's.
- **Add**: a form with a name and a client type. The answer is a page showing the token once, in a
  read-only field, with the `[reader-hub]` lines to paste into the Kobo's `Settings.toml` (server
  URL from `web.device_url`, and the token), sent with `Cache-Control: no-store` and not behind a
  redirect, so the token is never in a URL. That page is **not reload-safe**, an accepted cost: a
  reload resubmits the form (the browser asks first) and adds a second device with a new token; the
  extra one shows in the list with "jamais" as last sync and is revoked there. Only the token's hash is stored, as today. The `device-add` CLI command stays,
  as a fallback, and goes through the same domain service.
- **Revoke**: a confirmation page ("La liseuse ne pourra plus se synchroniser. Ses lectures déjà
  synchronisées sont conservées."), then the device row and its `applied_updates` rows are deleted
  in one transaction *(designer's call: deleting rather than marking revoked; nothing needs the row
  afterwards, and the writer IDs left in reading states are informational)*. Token lookup already
  hits the database on every request, so the next `/api/v1/sync` or `/api/v1/files/…` gets 401;
  a request already in flight finishes. Re-pairing the same device means adding a new one.

### Collections

- The domain's `Library` keeps its fields (`ID`, `Name`, `Sources`, `Labels`, `Status`, `Sort`,
  `Max`). Stored as today in `libraries`, ordered by `position`.
- **Validation moves into the domain** *(designer's call)*, over **a user's whole list**:
  `ValidateLibraries(libs []Library, configuredSources) error` *(review)*, used by both the
  configuration's seed (once per user) and the web UI, so they cannot drift. Rules: today's
  (`status` known, `max_count` ≥ 0, every source configured for that user, sort fields known, IDs
  unique), plus:
  - IDs matching `[a-z0-9_-]+` *(review: they appear in `/web/libraries/{id}`)*; `readeck`, `flux`
    and the 16-hex IDs of new collections pass;
  - a non-empty name and at least one source *(designer's call: srv-1's configuration satisfies
    both)*;
  - names **unique per user**, and never containing `/` or control characters, nor equal to `.` or
    `..` *(review: reader-kobo turns collection names into virtual directory paths)*;
  - **at most two sort keys** *(review: two sort fields exist, so a third key never changes an
    order)*.
  `CreateLibrary`, `UpdateLibrary` and `DeleteLibrary` read the list, apply the change, validate
  the resulting list and only then call `PutLibraries`, all in one transaction. The configured
  sources per user are a plain value handed to the domain by `cmd/`.
- `Library` stays a plain struct rather than a struct with unexported fields *(designer's call)*: the
  store and the wire format build it too, and the management service is the only write path and
  always validates.
- **IDs**: a new collection gets a random ID (16 hex characters, like device IDs). Seeded
  collections keep their configured IDs (`readeck`, `flux`…), so devices see no change. Editing
  never changes an ID.
- **Form**: name (text, required); sources (checkboxes of the user's configured sources); labels
  (one text field, comma-separated, trimmed, empties dropped); status (radios: "Toutes", "Pas encore
  lues (en cours comprises)"); sort (a primary key and an optional secondary key, each a field
  "Date d'ajout" / "Titre" and a direction: two fields exist, so two keys cover every useful order);
  maximum (number, ≥ 0, 0 = "sans limite", with the note that documents being read stay beyond it).
- **List**: each collection with its sources, filters and **current number of documents**, computed
  with the same function as the manifest (`buildManifest` / `Members`). A typo in a label shows up as
  "0 document" before any device syncs.
- **Effect on devices**: none until each device's next sync, since the manifest is built from the
  database on every sync. The new manifest has the new definitions and ranks. Documents that no
  longer belong to any collection are not listed, so the device deletes them, except the document
  open on screen, which the client deletes once closed (server design). Reading states are kept on
  the server; a document that comes back into a collection comes back with its state.
- **Delete**: a confirmation page that says so: "Les documents qui ne sont dans aucune autre
  collection seront retirés des liseuses à leur prochaine synchronisation. L'état de lecture est
  conservé."
- A collection naming a source later removed from the configuration still loads (it simply holds no
  document from it) and the edit form flags the source; saving requires fixing it.

### Leaving the static configuration

- Schema v3 adds `users.libraries_seeded` (0 by default) and **sets it to 1 for every existing
  user** *(review)*: their database libraries already mirror the configuration, since today's
  `open()` replaces them on every start. The seed therefore only ever serves users created later.
- At start, inside the transaction that upserts users, each configured user whose flag is 0 gets
  its configured `libraries` validated (`ValidateLibraries`) and written (as `PutLibraries` does
  today), and its flag set to 1. Both `serve` and `poll` run this; the flag is read and set in the
  same immediate transaction, so they never seed twice. An invalid seed fails the start: it only
  concerns a user being added, and failing loudly is the only feedback the configuration has.
- **Configured libraries are validated only at seed time** *(controller's ruling)*: `config.Load`
  decodes them without checking them (unknown status or sort strings included), so a stale or
  invalid key on an already-seeded user never stops the service.
- From then on, configured libraries are **ignored** *(designer's call)*; `serve` alone logs a
  warning ("libraries in the configuration are ignored: managed in the web UI"), and only for users
  whose flag was **already 1 before this start** *(controller's ruling)*: a user seeded at this start
  gets none, and `poll` does not repeat it every minute. Ignoring rather than refusing: the key stays
  useful as the seed of a new user, and a stale key must not stop the service.
- On srv-1, removing `libraries` from the configuration **in the same deployment** as this release
  is therefore safe by construction: the migration marks the existing user as seeded before any
  seed could run, and the collections already in the database stay.
- Source credentials, users and their logins stay in the configuration.

### Web stack

- Package `internal/adapters/web`: handlers, `html/template` templates and one CSS file, embedded
  with `embed`. **This slice uses no JavaScript** *(designer's call)*: each destructive action has
  its own confirmation page, which works without JS and needs no `confirm()`, and no page gains
  from inline updates at this size. htmx stays available under the constraint above if a later
  page needs it (`script-src 'self'` already allows an embedded file). Plain semantic HTML (`<main>`, `<nav>`, `<table>` with `<th scope>`,
  `<label for>`, `<fieldset>`/`<legend>` for checkbox and radio groups), validation errors next to
  their field with `aria-invalid` and `aria-describedby`.
  Minimal CSS (a readable column, system font, visible focus), light and dark through
  `prefers-color-scheme`. `lang="fr"`, French strings.
- Forms post to their own URL; on success, `303 See Other` to the list (post/redirect/get), except
  the new device's token page. On a validation error, the form is shown again with what was typed,
  status 422.
- Headers on `/web/`: `Content-Security-Policy: default-src 'self'; frame-ancestors 'none';
  form-action 'self'`, `Cache-Control: no-store` on pages (they show private data).
- `http.CrossOriginProtection` wraps every `/web/` route (see "CSRF protection").

Routes (all under `/web/`, all but the first three need a session):

| Method and path | What |
| --- | --- |
| `GET /web/login` | start the OIDC flow |
| `GET /web/auth/callback` | finish it, create the session |
| `GET /web/static/style.css` | the stylesheet |
| `POST /web/logout` | end the session |
| `GET /web/` | home: devices and collections, with links |
| `GET /web/devices/new`, `POST /web/devices` | add a device; the answer shows its token |
| `GET /web/devices/{id}/revoke`, `POST /web/devices/{id}/revoke` | confirm, revoke |
| `GET /web/libraries/new`, `POST /web/libraries` | create a collection |
| `GET /web/libraries/{id}`, `POST /web/libraries/{id}` | edit |
| `GET /web/libraries/{id}/delete`, `POST /web/libraries/{id}/delete` | confirm, delete |

`GET /web` and, when the UI is enabled, `GET /` redirect to `/web/` (the public vhost never forwards
`/`). An unknown or foreign ID is a 404 page.

### Domain and adapters

- **Domain (`internal/domain/hub`)**: one `ManageService` *(designer's call: one service for what the
  web UI does, like `SyncService` for the devices)*, built with a transaction function and the
  configured sources per user and the configured login → user map. Every method but `Login` takes
  the session's user:
  - `Login(login, previous session token) (session token, user)`, `SessionUser(token) (user)`,
    `Logout(token)`;
  - `Devices(user)`, `AddDevice(user, name, client) (token, device)`, `RevokeDevice`; the token
    generation moves here from `cmd/reader-hub` (`addDevice`);
  - `Libraries(user)` (with member counts), `CreateLibrary`, `UpdateLibrary`, `DeleteLibrary`, implemented as read, change, validate and
    `PutLibraries` in one transaction, reusing the existing port;
  - `ValidateLibraries(libs, configuredSources) error`, also called by the seed in `open()`.
- New domain types: `ClientType` (named, `Kobo`, `CrossPoint`, parsed by a constructor) and
  `DeviceInfo` (ID, name, client type, added, last sync; zero times for unknown).
- **Ports** (existing `Devices` and `Users` grow; a new `Sessions`), all scoped by user:
  - `Devices`: `UserDevices(user)`, `DeleteDevice(user, id)`
    (`ErrNotFound` for another user's), `TouchDevice(device, time)`; `PutDevice` records the time
    added on insert.
  - `Users`: `SeedLibraries(user, libs)` (writes them and sets the flag only if the flag is 0);
    `PutUser` unchanged.
  - `Sessions`: `PutSession(tokenHash, user, expires)`, `SessionUser(tokenHash, now)`,
    `DeleteSession(tokenHash)`, `DeleteExpiredSessions(now)`.
  - `SyncService.Sync` calls `TouchDevice` inside its transaction.
- **Adapters**:
  - `internal/adapters/sqlite`: the new port methods and migration **v3**: add
    `users.libraries_seeded` (then `UPDATE users SET libraries_seeded = 1`), `devices.created_at` and `devices.last_seen_at` (nullable), create `web_sessions (token_hash
    PRIMARY KEY, user_id REFERENCES users, expires_at)`.
  - `internal/adapters/config`: `login` per user (unique), the `web` section (the secret file's
    resolved path only), libraries decoded but not validated (see "Leaving the static
    configuration").
  - `internal/adapters/web`: handlers, templates, and the OIDC client (`oidc.go`, on go-oidc and
    `x/oauth2`); its constructor takes the client secret's value and an `*http.Client`. It talks to
    Authelia only for this adapter's login, so it lives inside it rather than in a separate adapter
    the web adapter would have to import.
- **`cmd/reader-hub`**: builds `ManageService` and, when `web` is configured, mounts the web handler
  next to the device API on the same `http.Server` (one mux: `/api/v1/`, `/healthz`, `/web/`).
  `open()` seeds instead of replacing libraries. `serve` reads the client secret file and passes its
  value to the web adapter. `device-add` calls `ManageService.AddDevice`.

### Security summary

- Authorization: the user comes from the session only; every store query filters on it; foreign IDs
  are 404.
- Tokens: device and session tokens are 32 random bytes, stored as sha256; the device token is
  shown on one `no-store` page and never logged.
- Revocation: immediate for new requests (lookup per request).
- CSRF: `CrossOriginProtection` (rejects same-site and cross-site origins; `SameSite=Lax` adds
  nothing against sibling subdomains); clickjacking: `frame-ancestors 'none'`.
- OIDC: PKCE S256, `state` and `nonce` checked, ID token verified by go-oidc (JWKS signature,
  RS256/ES256 only, `iss`, `aud`, `exp`).
- No rate limiting: the UI is on the tailnet and Authelia regulates login attempts.
- No audit log: the service logs one line per login, device added or revoked, and collection
  created, changed or deleted, with the user and the ID. Never a device or session token, an OIDC
  code, an ID token or an access token.

### Deployment (nixos-config)

- **Authelia** (`authelia.nix`): a client `reader-hub`, as Miniflux's, with `client_secret` the
  pbkdf2 hash of a new secret (created by the controller), `authorization_policy =
  "admins_et_famille"`, `consent_mode = "implicit"`, `redirect_uris = [
  "https://reader-hub.srv-1.augendre.info/web/auth/callback" ]`, scopes `openid` and `profile`,
  `require_pkce = true`, `pkce_challenge_method = "S256"`, `token_endpoint_auth_method =
  "client_secret_basic"`. No claims policy: `preferred_username` comes from userinfo.
- **Secret**: `reader-hub-oidc-client-secret.age` (plain secret) in agenix, given to
  `reader-hub.service` through a **new** `LoadCredential = "oidc-client-secret:…"` (the service has
  none today; only `reader-hub-poll` reads source tokens), with a `restartTriggers` on its `.age`
  hash as `caddy.nix` does. `poll` does not get it.
- **reader-hub.nix**: `login = "gaugendre"` on the user, the `web` section (`device_url =
  "https://reader-hub.srv-1-pub.augendre.info"`), and `libraries` removed, all in the same
  deployment (safe, see "Leaving the static configuration"). The `device-add` comment points at the
  web UI first.
- **Rollback**, written into `reader-hub.nix` like slice 2's: before deploying, take a copy with
  `sqlite3 /var/lib/private/reader-hub/reader-hub.db ".backup reader-hub.db.slice2"` (into the same
  directory). Rolling back: stop `reader-hub-poll.timer`, `reader-hub-poll.service` and
  `reader-hub.service`; put `reader-hub.db.slice2` back as `reader-hub.db`, deleting
  `reader-hub.db-wal` and `reader-hub.db-shm`; revert the whole nixos-config commit, so binary and
  configuration (with its `libraries`) come back together; deploy. The slice 2 binary refuses the v3
  database ("newer than this binary"), hence the copy. This loses what happened since the deploy:
  devices added on the web (their tokens stop working), collection edits, and the devices' reading
  progress synced in between.
- **Caddy**: a tailnet-only vhost for the UI, declared in `reader-hub.nix` next to the public one
  *(controller's ruling, confirming the designer's proposal: the UI is used a few times a month, from
  home; going public later is a Caddy change, since authentication is in the app)*:

  ```
  "reader-hub.srv-1.augendre.info".extraConfig = ''
    import common_headers
    import internal
    @not_web not path / /web /web/*
    respond @not_web 404
    reverse_proxy 127.0.0.1:${toString port}
  '';
  ```

  No `redir` in Caddy *(review)*: `order respond after header` makes `respond` run before `redir`,
  so the app redirects `/` to `/web/` itself.

  The public `reader-hub.srv-1-pub.augendre.info` vhost is unchanged: it still answers 404 outside
  `/api/v1/*` and `/healthz`.

### Testing

- **Domain**: `ManageService` against the existing fake store (`fake_store_test.go`): validation
  rules (each one rejected, IDs outside `[a-z0-9_-]+`, duplicate names and IDs across the list),
  create/update/delete validating the resulting list and leaving it untouched on error, keep other
  collections and their order, foreign IDs give `ErrNotFound`, member counts match `Members`,
  revoke removes the device, session expiry, login of an unknown username, a session refused and
  deleted when its user is no longer configured **and** when the user is kept but its login was
  removed or moved to another user, a new login deleting the previous session, logout without a
  session.
- **SQLite**: `TestStore_MigratesV2` (a v2 database with a user, a library and a device: rows
  survive, the user is marked seeded, version 3, second open is a no-op), seed flag set once, sessions, device listing and
  deletion scoped by user, `TouchDevice`.
- **Configuration**: `login` read and unique; `web` section validated (`url` and `device_url` as https
  origins, with a trailing `/`, a path, a query or `http` each rejected; issuer, client ID and
  secret file required together; relative `client_secret_file` joined to `$CREDENTIALS_DIRECTORY`,
  absolute kept, the file never opened); an invalid `libraries` entry does not fail `Load`.
- **Seed** (`cmd/reader-hub`): an invalid seed for an unseeded user fails the start; the same entry on
  a seeded user is ignored; the warning is logged by `serve` only, and not for a user seeded at this
  start.
- **Web adapter**: the UI under `httptest.NewTLSServer` (the `__Host-` cookies are `Secure`, which
  Go's `cookiejar` only sends over https) and a fake OIDC issuer, also over TLS (go-oidc and the
  issuer URL are https in production), serving discovery, a JWKS, userinfo and a token endpoint that
  returns an ID token signed with a key generated in the test. Login succeeds; wrong `state`, wrong
  `nonce`, wrong `aud`/`iss`, expired token, bad signature, `alg: none`, a userinfo `sub` that
  differs from the ID token's, and an unknown username all fail without a session. These test
  reader-hub's use of go-oidc (configuration, nonce, the user mapping), not go-oidc itself. Every
  authenticated `GET` redirects to `/web/login` and every `POST` answers 401 without a session; a
  POST with `Sec-Fetch-Site: same-site` and one with `cross-site` are both refused; another user's
  device or collection is 404; the token page has `no-store` and shows `device_url`; forms
  re-render with errors and 422; `error_description` is escaped.
- **End to end** (`cmd/reader-hub/e2e_test.go`, with the fake OIDC provider and the client secret in
  an absolute temp file): log in, create a
  collection, a device syncs and sees it with its ranks; delete it, the next manifest no longer lists
  its documents; add a device on the web, its token syncs; revoke it, its next sync gets 401.
- **Dev stack**: unchanged (no `web` section); running the UI by hand against a real provider is
  left to the builder.
- reader-kobo: no change, no test.

## Next slice: device pairing flow

Evaluated for this slice and deferred *(controller's ruling)*: the server side is bounded, but it is
useless until reader-kobo (and later the CrossPoint fork) implements its half, so server and client
are built and tested together, as their own slice.

**What Authelia offers.** srv-1 runs Authelia **4.39.20**, which implements the RFC 8628 device
authorization grant (verified in its source: grant type `urn:ietf:params:oauth:grant-type:device_code`
accepted for clients, a device authorization endpoint, a device-code consent page, `device_code`
lifespan 10 minutes by default).

**Option A, Authelia's device grant.** A second, public OIDC client (`reader-hub-device`, no secret,
`grant_types` device code only). The Kobo posts `client_id` and `scope=openid profile` to Authelia's
device authorization endpoint, shows `user_code` and `verification_uri` (or a QR code of
`verification_uri_complete`), and polls Authelia's token endpoint (honouring `interval` and
`slow_down`) until the user approves on Authelia. It then sends the ID token to a new reader-hub
route, `POST /api/v1/devices` with its name and client type; reader-hub verifies the token with
go-oidc (audience `reader-hub-device`), maps `preferred_username` to a user as the web login does,
and answers with a device token from `ManageService.AddDevice`. The device then forgets the ID
token. Cost: the device talks to a second server (the public `auth.srv-1.augendre.info`), parses
OIDC discovery and token responses, and the approval page is Authelia's (it cannot show the device's
name or client type, only the client's).

**Option B, the same flow served by reader-hub** (RFC 8628's shape, reader-hub as the authorization
server). The Kobo posts its name and client type to `POST /api/v1/pairings` and gets `device_code`,
`user_code` (8 characters from an unambiguous alphabet), `verification_uri`
(`https://reader-hub.srv-1.augendre.info/web/pair`), `expires_in` (10 minutes) and `interval`. The
user opens `/web/pair` (logged in through this slice's OIDC login), types the code, sees the device's
name and client type, and approves. The Kobo polls `POST /api/v1/pairings/token` with the
`device_code` and gets `authorization_pending` until then, then its device token, once. Server cost:
one table (`pairings`: hashed device code, user code, name, client type, user once approved, expiry),
two public API routes, one web page and a little domain logic around `AddDevice`. Client cost: two
JSON calls to the server it already talks to.

**Recommendation for that slice: B** *(designer's call, for Gabriel to confirm)*. The device only
ever talks to reader-hub, needs no OIDC code, and the approval page can show what is being paired;
the user still authenticates through Authelia, via the web login. A gives Authelia's audit of the
approval, which nothing here needs. In both, the user code is short-lived, single-use and
rate-limited per device code, and `/api/v1/pairings` needs a per-IP rate limit since it is public.

**Kobo client work (either option)**: a "Pair with reader-hub" action in the settings, a screen with
the code and URL, a background poll that stops on success, expiry or cancel, and the token written to
`Settings.toml` (or the client's own state) in place of the hand-copied one.

## Left to the builder

- Template layout, CSS, exact French wording (beyond the messages quoted above).
- Whether migration v3 runs as one multi-statement string or several entries (one version either way).
- HTTP timeouts towards Authelia (the `http.Client` handed to go-oidc and `x/oauth2` through the
  context).
- How the dev stack could run the UI (a tiny fake provider in `stack.py`, or none).
- The plan: slice into tasks (schema and store, domain service, configuration and seeding, OIDC and
  sessions, device pages, collection pages, e2e, nixos-config), on the model of the existing plans.
