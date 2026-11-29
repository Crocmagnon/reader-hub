# reader-hub: first web UI (stage C)

## Intent

reader-hub's libraries (called **collections** in the UI) live in `/etc/reader-hub.json`, generated
by nixos-config: changing a filter means a commit and a deployment. Devices are paired with a CLI
command run through `systemd-run` on srv-1, and cannot be listed, renamed or revoked at all.

Gabriel's request: "a web interface, at least minimalist, to authorize/revoke e-readers and manage
the collections, so we end the static config file. Domain + adapters as usual. Authelia."

The server design (`2026-11-28-reader-hub-design.md`, binding) announced this as **stage C**: "a
small web page for managing libraries, behind OIDC", with a device authorization flow, and kept the
slots for it (users' OIDC column, libraries imported into tables with stable IDs). This document
designs that page, and nothing of stage B.

## Goals

- Log in through Authelia (OIDC), as a user declared in reader-hub's configuration.
- Devices: list them (name, client type, added, last sync), add one (its token shown once), rename
  one, revoke one (its token is refused at once).
- Collections: list them (with how many documents each holds right now), create, edit and delete
  them, with the same rules as today's configuration.
- The configuration file stops being the source of truth for collections: they are imported once
  into the database, then managed only through the web UI.

## Non-goals

- **No device authorization flow (short code shown on the device, approved on the web) in this
  slice** *(designer's call)*. It needs work in two clients (reader-kobo, the future CrossPoint
  fork) for a pairing that happens a few times a year; the Kobo client reads its token from
  `Settings.toml` today and keeps doing so. Adding a device on the web and copying its token covers
  the need. The flow can come later without changing anything designed here: it would be one more
  way to call the same "add device" service.
- No source credentials (Readeck, Miniflux tokens) in the web UI or the database: they stay agenix
  secrets referenced by the configuration (designer's call, as the controller asked).
- No user management: users stay declared in the configuration (see "Users").
- No reordering of collections: a new one is appended after the others *(designer's call)*. The
  order is the one devices display; changing it is a later improvement (a "position" field or
  up/down buttons).
- No document browsing, reading state editing, or anything of stage B.
- No audit log beyond the service's log lines.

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
- **Dependency policy** (`CLAUDE.md`): `modernc.org/sqlite` is the only third-party dependency. This
  slice keeps it that way (see "OIDC client: dependencies"); `vendorHash` in `flake.nix` must not
  change.
- Server-rendered HTML (`html/template`), no JavaScript framework; French UI strings, accessible
  forms.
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
  keeps its own session. It costs an OIDC code flow (about 150 lines with the standard library, see
  below), a session table and one agenix secret. No strong reason against it was found: forward_auth
  would be shorter, but its header trust is the weaker design, and OIDC keeps the option of a public
  UI open with a Caddy change only. The server design already planned "behind OIDC".

### OIDC client: dependencies

- **`golang.org/x/oauth2` + `github.com/coreos/go-oidc/v3`**: the standard pair; go-oidc brings
  `go-jose/v4`. Three new modules against a policy of one dependency, for a flow reader-hub uses
  once a month.
- **Standard library only (picked)** *(designer's call)*. What the flow needs is small: one discovery
  request, an authorization URL with PKCE (S256: `crypto/sha256`, `crypto/rand`), one token request
  (`net/http`, `client_secret_basic`), and checks on the ID token's claims (`encoding/base64`,
  `encoding/json`). **The ID token's signature is not verified**, as OpenID Connect Core 1.0 §3.1.3.7
  (item 6) allows: it comes straight from the token endpoint, over TLS, in answer to a request
  authenticated with the client secret, so TLS server validation stands for the issuer's signature.
  Its claims are still checked (`iss`, `aud`, `exp`, `nonce`). Upgrade path, if an ID token ever
  arrives through the browser (implicit or hybrid flow, which reader-hub does not use): verify it
  against the JWKS with `crypto/rsa` / `crypto/ecdsa`, still without a dependency.

### Mapping the logged-in identity to a reader-hub user

- **By OIDC subject (`sub`)**, the slot the server design kept. Authelia's `sub` is an opaque UUID it
  generates per username and stores in its own database: Gabriel cannot know it in advance, so it
  would have to be bound on first login (match the username, then store the `sub`), and it changes
  if Authelia's database is ever lost, locking the user out until an unbind command exists.
- **By username (picked)** *(designer's call)*: each configured user declares its Authelia username
  (`login`), matched against the ID token's `preferred_username`. Authelia's usernames live in an
  agenix file only the admin edits, so they are as trustworthy as the configuration itself. The
  existing `users.oidc_subject` column is renamed `login` (it has only ever held empty values).

### CSRF protection

- **Hidden token per form**: the classic, but a token to generate, store with the session, and thread
  through every template.
- **`http.CrossOriginProtection` (Go 1.25+, picked)** *(designer's call)*, wrapping every `/web/`
  route: it rejects non-safe cross-origin requests from `Sec-Fetch-Site` and `Origin`, which every
  browser in use sends. Together with a `SameSite=Lax` session cookie, which a cross-site POST does
  not carry, this is two independent layers without any token. The controller's brief said "SameSite
  + token"; this replaces the token with the standard library's protection.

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
- At each start, the configured users are upserted with their login, as today (`PutUser`).
- A login that matches no configured user gets a 403 page ("Ce compte Authelia n'a pas d'accès à
  reader-hub."), and no session. Authelia's own authorization policy (`admins_et_famille`) is the
  first fence; reader-hub's user list is the second.

### Login flow (OIDC authorization code + PKCE)

Configuration, new optional `web` section; absent, the web routes are not mounted (dev stack, tests,
and any deployment that does not want the UI):

```json
"web": {
  "url": "https://reader-hub.srv-1.augendre.info",
  "oidc": {
    "issuer": "https://auth.srv-1.augendre.info",
    "client_id": "reader-hub",
    "client_secret_file": "oidc-client-secret"
  }
}
```

`url` is the UI's public origin: the redirect URI is built from it (`<url>/web/auth/callback`),
never from the request's `Host`. `client_secret_file` resolves against `$CREDENTIALS_DIRECTORY` like
the source tokens, and is read at start (the serve process is long-running; a rotated secret needs a
restart, which nixos-config's `restartTriggers` gives).

1. Any `/web/` page without a valid session redirects to `GET /web/login`.
2. `/web/login` fetches the issuer's discovery document (`/.well-known/openid-configuration`, cached
   in memory after the first success; fetched lazily so that Authelia being down never stops
   reader-hub from starting), generates `state`, `nonce` and a PKCE verifier (32 random bytes each,
   base64url), stores them in a short-lived cookie `__Host-reader-hub-login` (HttpOnly, Secure,
   SameSite=Lax, Path=/, Max-Age 10 minutes), and redirects to the authorization endpoint with
   `response_type=code`, `scope=openid profile`, `code_challenge_method=S256`.
3. `GET /web/auth/callback?code=…&state=…`: the `state` must equal the cookie's (constant-time
   comparison), else 400. reader-hub posts the code and verifier to the token endpoint with
   `client_secret_basic`, then checks the ID token: `iss` equals the configured issuer, `aud`
   contains the client ID, `exp` in the future (a minute of leeway), `nonce` equals the cookie's.
   It reads `preferred_username`, looks up the user by login, and creates a session. The login
   cookie is cleared in every case. An `error` parameter from Authelia shows an error page with a
   link to retry.
4. Authelia 4.39+ puts only the required claims in the ID token unless the client has a
   **claims policy**: nixos-config gives the `reader-hub` client one that adds `preferred_username`
   (see "Deployment"). If the builder finds Authelia's version does not support it, the fallback is
   one userinfo request with the access token, checking that its `sub` equals the ID token's.

### Sessions

- Server-side, in SQLite *(designer's call)*: a random 32-byte token in the cookie
  `__Host-reader-hub-session` (HttpOnly, Secure, SameSite=Lax, Path=/), stored as its sha256 (the
  existing `hub.TokenHash`), with its user and expiry. Revocable and no signing key to manage, unlike
  a signed cookie.
- Fixed lifetime of 30 days, matching Authelia's `remember_me` of one month; expired sessions are
  deleted when a new one is created.
- `POST /web/logout` deletes the session and the cookie, then shows a "Déconnecté" page. The
  Authelia session stays (logging in again is then silent); Authelia has no RP-initiated logout to
  call, and none is needed.
- Browsers accept `Secure` cookies on `http://localhost`, so the dev stack works over plain HTTP; the
  builder confirms with the browsers in use.

### Devices

- **List**: name, client type (`kobo`, `crosspoint`), date added, last sync ("jamais" when none).
  Devices paired before this slice show "—" as date added.
- **Last sync is tracked** *(designer's call)*: it is what tells an old device from a current one
  before revoking it. It is written once per `POST /api/v1/sync`, at its start, in its own
  transaction (a sync already writes; file downloads do not touch it). Server time, never the
  device's.
- **Add**: a form with a name and a client type. The answer is a page showing the token once, in a
  read-only field, with the `[reader-hub]` lines to paste into the Kobo's `Settings.toml`, sent with
  `Cache-Control: no-store` and not behind a redirect (so reloading does not re-show it, and it is
  never in a URL). Only the token's hash is stored, as today. The `device-add` CLI command stays,
  as a fallback, and goes through the same domain service.
- **Rename**: name only. The client type does not change (pair a new device instead).
- **Revoke**: a confirmation page ("La liseuse ne pourra plus se synchroniser. Ses lectures déjà
  synchronisées sont conservées."), then the device row and its `applied_updates` rows are deleted
  in one transaction *(designer's call: deleting rather than marking revoked; nothing needs the row
  afterwards, and the writer IDs left in reading states are informational)*. Token lookup already
  hits the database on every request, so the next `/api/v1/sync` or `/api/v1/files/…` gets 401;
  a request already in flight finishes. Re-pairing the same device means adding a new one.

### Collections

- The domain's `Library` keeps its fields (`ID`, `Name`, `Sources`, `Labels`, `Status`, `Sort`,
  `Max`). Stored as today in `libraries`, ordered by `position`.
- **Validation moves into the domain** *(designer's call)*: one function used by both the
  configuration's seed and the web UI, so they cannot drift. Rules: today's (`status` known,
  `max_count` ≥ 0, every source configured for that user, sort fields known, IDs unique), plus a
  non-empty name and at least one source *(designer's call: a library without a name or source is
  a mistake, and srv-1's configuration already satisfies both)*. The configured sources per user are
  a plain value handed to the domain by `cmd/`.
- `Library` stays a plain struct rather than a struct with unexported fields *(designer's call)*: the
  store and the wire format build it too, and the management service is the only write path and
  always validates.
- **IDs**: a new collection gets a random ID (16 hex characters, like device IDs). Seeded
  collections keep their configured IDs (`readeck`, `flux`…), so devices see no change. Editing
  never changes an ID.
- **Form**: name (text, required); sources (checkboxes of the user's configured sources); labels
  (one text field, comma-separated, trimmed, empties dropped, with a native `<datalist>` of the
  labels the user's documents carry, which catches typos); status (radios: "Toutes", "Pas encore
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

- Schema v3 adds `users.libraries_seeded` (0 by default). At start, inside the transaction that
  upserts users, each configured user whose flag is 0 gets its configured `libraries` written (as
  `PutLibraries` does today) and its flag set to 1. From then on, configured libraries are
  **ignored**, with a warning at start for each user who still has some ("libraries in the
  configuration are ignored: managed in the web UI") *(designer's call)*. Ignoring rather than
  refusing: the key stays useful as the seed of a new user, and a stale key must not stop the
  service.
- On srv-1 this means: the first start of this release copies the current collections
  (already in the database, identical); then nixos-config drops `libraries`
  from the generated configuration.
- Both `serve` and `poll` run that start-up code; the flag is read and set in the same immediate
  transaction, so they never seed twice.
- Source credentials, users and their logins stay in the configuration.

### Web stack

- Package `internal/adapters/web`: handlers, `html/template` templates and one CSS file, embedded
  with `embed`. No JavaScript. Plain semantic HTML (`<main>`, `<nav>`, `<table>` with `<th scope>`,
  `<label for>`, `<fieldset>`/`<legend>` for checkbox and radio groups), validation errors next to
  their field with `aria-invalid` and `aria-describedby`, and an error summary at the top of the form.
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
| `GET /web/devices/{id}`, `POST /web/devices/{id}` | rename |
| `GET /web/devices/{id}/revoke`, `POST /web/devices/{id}/revoke` | confirm, revoke |
| `GET /web/libraries/new`, `POST /web/libraries` | create a collection |
| `GET /web/libraries/{id}`, `POST /web/libraries/{id}` | edit |
| `GET /web/libraries/{id}/delete`, `POST /web/libraries/{id}/delete` | confirm, delete |

`GET /web` redirects to `/web/`. An unknown or foreign ID is a 404 page.

### Domain and adapters

- **Domain (`internal/domain/hub`)**: one `ManageService` *(designer's call: one service for what the
  web UI does, like `SyncService` for the devices)*, built with a transaction function and the
  configured sources per user. Every method but `Login` takes the session's user:
  - `Login(login) (session token, user)`, `SessionUser(token) (user)`, `Logout(token)`;
  - `Devices(user)`, `AddDevice(user, name, client) (token, device)`, `RenameDevice`,
    `RevokeDevice`; the token generation moves here from `cmd/reader-hub` (`addDevice`);
  - `Libraries(user)` (with member counts), `Labels(user)` (for the datalist),
    `CreateLibrary`, `UpdateLibrary`, `DeleteLibrary`, implemented as read, change, validate and
    `PutLibraries` in one transaction, reusing the existing port;
  - `ValidateLibrary(lib, configuredSources) error`, also called by the configuration adapter.
- New domain types: `ClientType` (named, `Kobo`, `CrossPoint`, parsed by a constructor) and
  `DeviceInfo` (ID, name, client type, added, last sync; zero times for unknown).
- **Ports** (existing `Devices` and `Users` grow; a new `Sessions`), all scoped by user:
  - `Devices`: `UserDevices(user)`, `RenameDevice(user, id, name)`, `DeleteDevice(user, id)`
    (`ErrNotFound` for another user's), `TouchDevice(device, time)`; `PutDevice` records the time
    added on insert.
  - `Users`: `PutUser(user, login)` (renamed parameter), `UserByLogin(login)`,
    `SeedLibraries(user, libs)` (writes them and sets the flag only if the flag is 0).
  - `Sessions`: `PutSession(tokenHash, user, expires)`, `SessionUser(tokenHash, now)`,
    `DeleteSession(tokenHash)`, `DeleteExpiredSessions(now)`.
  - `SyncService.Sync` calls `TouchDevice` first.
- **Adapters**:
  - `internal/adapters/sqlite`: the new port methods and migration **v3**: rename
    `users.oidc_subject` to `login` with a unique index, add `users.libraries_seeded`,
    `devices.created_at` and `devices.last_seen_at` (nullable), create `web_sessions (token_hash
    PRIMARY KEY, user_id REFERENCES users, expires_at)`.
  - `internal/adapters/config`: `login` per user, the `web` section, libraries validated through
    `hub.ValidateLibrary`.
  - `internal/adapters/web`: handlers, templates, and the OIDC client (`oidc.go`): it talks to
    Authelia only for this adapter's login, so it lives inside it rather than in a separate adapter
    the web adapter would have to import.
- **`cmd/reader-hub`**: builds `ManageService` and, when `web` is configured, mounts the web handler
  next to the device API on the same `http.Server` (one mux: `/api/v1/`, `/healthz`, `/web/`).
  `open()` seeds instead of replacing libraries. `device-add` calls `ManageService.AddDevice`.

### Security summary

- Authorization: the user comes from the session only; every store query filters on it; foreign IDs
  are 404.
- Tokens: device and session tokens are 32 random bytes, stored as sha256; the device token is
  shown on one `no-store` page and never logged.
- Revocation: immediate for new requests (lookup per request).
- CSRF: `CrossOriginProtection` plus `SameSite=Lax`; clickjacking: `frame-ancestors 'none'`.
- OIDC: PKCE S256, `state` and `nonce` checked, ID token claims checked, signature delegated to TLS
  on the token endpoint (OIDC Core §3.1.3.7).
- No rate limiting: the UI is on the tailnet and Authelia regulates login attempts.
- No audit log: the service logs one line per login, device added, renamed or revoked, and
  collection created, changed or deleted, with the user and the ID (never a token).

### Deployment (nixos-config)

- **Authelia** (`authelia.nix`): a client `reader-hub`, as Miniflux's, with `client_secret` the
  pbkdf2 hash of a new secret (created by the controller), `authorization_policy =
  "admins_et_famille"`, `consent_mode = "implicit"`, `redirect_uris = [
  "https://reader-hub.srv-1.augendre.info/web/auth/callback" ]`, scopes `openid` and `profile`,
  `require_pkce = true`, `pkce_challenge_method = "S256"`, `token_endpoint_auth_method =
  "client_secret_basic"`, and a `claims_policy` whose `id_token` claims include
  `preferred_username`.
- **Secret**: `reader-hub-oidc-client-secret.age` (plain secret) in agenix, given to
  `reader-hub.service` through `LoadCredential = "oidc-client-secret:…"`, with a `restartTriggers`
  on its `.age` hash as `caddy.nix` does.
- **reader-hub.nix**: `login = "gaugendre"` on the user, the `web` section, and `libraries` removed
  once the first start of this release has seeded them (two deployments, or one if the builder
  checks the seed on the dev stack; the seed is idempotent either way). The `device-add` comment
  points at the web UI first.
- **Caddy**: a tailnet-only vhost for the UI *(designer's call: the UI is used a few times a month,
  from home; going public later is a Caddy change, since authentication is in the app)*:

  ```
  "reader-hub.srv-1.augendre.info".extraConfig = ''
    import common_headers
    import internal
    redir / /web/
    @not_web not path /web /web/*
    respond @not_web 404
    reverse_proxy 127.0.0.1:8020
  '';
  ```

  The public `reader-hub.srv-1-pub.augendre.info` vhost is unchanged: it still answers 404 outside
  `/api/v1/*` and `/healthz`.

### Testing

- **Domain**: `ManageService` against the existing fake store (`fake_store_test.go`): validation
  rules (each one rejected, the seed rules equal to the web rules), create/update/delete keep other
  collections and their order, foreign IDs give `ErrNotFound`, member counts match `Members`,
  revoke removes the device, session expiry, login of an unknown username.
- **SQLite**: `TestStore_MigratesV2` (a v2 database with a user, a library and a device: rows
  survive, version 3, second open is a no-op), seed flag set once, sessions, device listing and
  deletion scoped by user, `TouchDevice`.
- **Configuration**: `login` read and unique, `web` section validated (absolute https `url`, issuer,
  client ID and secret file required together), libraries rejected by the same rules.
- **Web adapter**, with `httptest`: a fake OIDC provider (`httptest.Server` serving discovery and a
  token endpoint that returns an unsigned ID token with chosen claims). Login succeeds; wrong `state`,
  wrong `nonce`, wrong `aud`/`iss`, expired token and unknown username all fail without a session.
  Every authenticated route redirects or refuses without a session; a cross-origin POST
  (`Sec-Fetch-Site: cross-site`) is refused; another user's device or collection is 404; the token
  page has `no-store`; forms re-render with errors and 422.
- **End to end** (`cmd/reader-hub/e2e_test.go`, with the fake OIDC provider): log in, create a
  collection, a device syncs and sees it with its ranks; delete it, the next manifest no longer lists
  its documents; add a device on the web, its token syncs; revoke it, its next sync gets 401.
- **Dev stack**: unchanged (no `web` section); running the UI by hand against a real provider is
  left to the builder.
- reader-kobo: no change, no test.

## Left to the builder

- Template layout, CSS, exact French wording (beyond the messages quoted above).
- Whether migration v3 runs as one multi-statement string or several entries (one version either way).
- Exact claims-policy syntax for the Authelia version on srv-1, or the userinfo fallback if claims
  policies are not available.
- Discovery caching details and HTTP timeouts towards Authelia.
- How the dev stack could run the UI (a tiny fake provider in `stack.py`, or none).
- The plan: slice into tasks (schema and store, domain service, configuration and seeding, OIDC and
  sessions, device pages, collection pages, e2e, nixos-config), on the model of the existing plans.
