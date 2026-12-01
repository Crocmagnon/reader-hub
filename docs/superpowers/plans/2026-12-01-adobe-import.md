# Adobe import Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A web page « Importer un livre » that turns an Adobe `.acsm` or Adobe-protected EPUB/PDF into a DRM-free book uploaded to the user's BookOrbit.

**Architecture:** A new domain package `internal/domain/importing` runs the flow (fulfill → strip → upload) behind three ports: DRM tools, a BookOrbit shelf and a pending-import store. Adapters: `libgourou` (subprocesses), `bookorbit` (two new calls), `files` (pending imports on disk), `web` (the page). `cmd/reader-hub` wires them like `readeckSaver`.

**Tech Stack:** Go (stdlib only, per `CLAUDE.md`), libgourou CLIs (`acsmdownloader`, `adept_remove`), html/template + htmx already in the web UI, NixOS module in `Crocmagnon/nixos-config`.

**Spec:** `docs/superpowers/specs/2026-12-01-adobe-import-design.md`

## Global Constraints

- No new Go dependency. Layout rules of `CLAUDE.md`: domain never imports adapters; ports take/return domain types or plain values.
- libgourou is always called with explicit `-d <dir>/device.xml -a <dir>/activation.xml -k <dir>/devicesalt`, `<dir>` being the working copy `<state_dir>/adobe/`.
- Accepted extensions, case-insensitive: `.acsm`, `.epub`, `.pdf`. Upload cap: 200 MB.
- Imports are serialized instance-wide (one at a time).
- The page exists only when the `adobe` config section is present **and** the user has BookOrbit; otherwise 404 and no link.
- A pending import is never fulfilled again: retry restarts at DRM removal.
- On success the import's directory is deleted. On failure before the protected file exists, too. Otherwise it is kept.
- UI copy in French, like the rest of the web UI.
- Review fixes land as separate commits (user's workflow rule).

## Review Focus

1. A file named `Livre.EPUB` or `x.epub.acsm`: kind comes from the last extension, case-insensitive → Task 1 test.
2. `acsmdownloader` names its output after the book title (spaces, accents, `/`-free but arbitrary): Fulfill must find the one file it produced, not guess the name → Task 2 test.
3. Two imports at once: the second waits, both succeed → Task 4 test.
4. Upload to BookOrbit fails after DRM removal: the import is pending, and Retry does not call Fulfill → Task 4 test.
5. A user posting another user's pending id to retry/delete gets 404, nothing changes → Task 5 test (files store scopes by user) and Task 6 test.

---

### Task 1: Domain types and ports

**Files:**
- Create: `internal/domain/importing/importing.go`
- Test: `internal/domain/importing/importing_test.go`

**Interfaces:**
- Produces:
  ```go
  type Kind int // ACSM, EPUB, PDF
  func KindOf(filename string) (Kind, error)     // ErrUnsupported otherwise
  type LibraryID int64
  type Library struct { ID LibraryID; Name string }
  type PendingID string
  type Pending struct { ID PendingID; Name string; Library LibraryID; File string; Err string; Created time.Time }
  // File: path of the protected file inside the pending directory.
  var ErrUnsupported, ErrNotFound error
  // hub.ErrNotConfigured is reused for "user has no BookOrbit".

  type DRM interface {
      Fulfill(ctx context.Context, acsm, outDir string) (book string, err error)
      // Strip writes a DRM-free copy to out. stripped false: in has no Adobe DRM, out not written.
      Strip(ctx context.Context, in, out string) (stripped bool, err error)
  }
  type Shelf interface {
      Libraries(ctx context.Context, user reading.UserID) ([]Library, error)
      Upload(ctx context.Context, user reading.UserID, lib LibraryID, name, path string) error
  }
  type Store interface {
      // Create makes a fresh directory for an import and returns it with its id.
      Create(user reading.UserID) (PendingID, string, error)
      Save(user reading.UserID, p Pending) error // writes the metadata
      List(user reading.UserID) ([]Pending, error) // only saved ones, newest first
      Get(user reading.UserID, id PendingID) (Pending, string, error) // ErrNotFound
      Delete(user reading.UserID, id PendingID) error // ErrNotFound
  }
  ```

- [ ] **Step 1: Write the failing test** `TestKindOf`: table `{"a.acsm",ACSM}`, `{"Livre.EPUB",EPUB}`, `{"x.pdf",PDF}`, `{"x.epub.acsm",ACSM}`, `{"x.mobi",ErrUnsupported}`, `{"epub",ErrUnsupported}`, `{"",ErrUnsupported}`.
- [ ] **Step 2: Run** `go test ./internal/domain/importing/` → FAIL (undefined).
- [ ] **Step 3: Implement** the types above; `KindOf` uses `strings.ToLower(filepath.Ext(name))`.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(importing): domain types and ports`.

### Task 2: libgourou adapter

**Files:**
- Create: `internal/adapters/libgourou/libgourou.go`
- Test: `internal/adapters/libgourou/libgourou_test.go` (+ fake executables written by the test into `t.TempDir()`)

**Interfaces:**
- Consumes: `importing.DRM`.
- Produces:
  ```go
  type Tools struct {
      Dir        string        // the working copy: device.xml, activation.xml, devicesalt
      Downloader string        // default "acsmdownloader"
      Remover    string        // default "adept_remove"
      Timeout    time.Duration // per call; default 3 * time.Minute
  }
  func (t Tools) Fulfill(ctx context.Context, acsm, outDir string) (string, error)
  func (t Tools) Strip(ctx context.Context, in, out string) (bool, error)
  // Prepare copies device/activation/key into dir if dir does not exist (0700, files 0600).
  // If dir exists and a source differs from its copy, it returns warn true (caller logs once).
  func Prepare(dir, device, activation, key string) (warn bool, err error)
  ```

- Fulfill runs `Downloader -d … -a … -k … -O outDir acsm` in an empty `outDir`, then returns the single `.epub`/`.pdf` file found there; zero or several → error. Non-zero exit → error carrying the trimmed stderr (last 500 bytes).
- Strip detects Adobe DRM itself, without running a tool: EPUB is protected iff its zip has `META-INF/rights.xml`; PDF iff its bytes contain `EBX_HANDLER`. Unprotected → `false, nil`. Protected → runs `Remover -d … -a … -k … -o out in`.

- [ ] **Step 1: Write failing tests**
  - `TestFulfill_FindsTitledOutput`: fake downloader writes `"$O/Le Comte de Monte‑Cristo.epub"` (reads `-O`) and checks it got `-d $Dir/device.xml -a $Dir/activation.xml -k $Dir/devicesalt`; Fulfill returns that path.
  - `TestFulfill_Failure`: fake exits 1 with stderr `E_GOOGLE_DEVICE_LIMIT_REACHED`; error contains it.
  - `TestFulfill_NoOutput`: fake exits 0 writing nothing → error.
  - `TestStrip_UnprotectedEPUB`: zip without `rights.xml`; Remover set to a fake that fails the test if run → `false, nil`.
  - `TestStrip_ProtectedEPUB`: zip with `META-INF/rights.xml`; fake remover copies `in` to `-o` path → `true`, out exists.
  - `TestStrip_PDF`: bytes with/without `EBX_HANDLER`.
  - `TestPrepare`: fresh dir → copies, `warn` false; second call same sources → `false`; changed `activation` source → `true`, copy unchanged.
- [ ] **Step 2: Run** `go test ./internal/adapters/libgourou/` → FAIL.
- [ ] **Step 3: Implement** with `os/exec.CommandContext` and `archive/zip`.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(libgourou): fulfill and strip with libgourou CLIs`.

### Task 3: BookOrbit libraries and upload

**Files:**
- Modify: `internal/adapters/bookorbit/client.go`
- Test: `internal/adapters/bookorbit/client_test.go` (extend `fakeBO`)

**Interfaces:**
- Produces:
  ```go
  func (c *Client) Libraries(ctx context.Context) ([]importing.Library, error) // GET /libraries → [{id,name,…}]
  func (c *Client) Upload(ctx context.Context, lib importing.LibraryID, name string, r io.Reader) error
  // POST /libraries/{id}/upload, multipart field "file" with filename name; 2xx = success.
  ```
- Upload streams the body through `io.Pipe` + `mime/multipart` (books can be large); errors go through `send`'s existing status handling (non-2xx → error with the body's first 200 bytes; 401 → `errUnauthorized`).

- [ ] **Step 1: Write failing tests** `TestClient_Libraries` (fake returns two libraries with extra fields → `[{1,"Livres"},{2,"BD"}]`), `TestClient_Upload` (fake checks `Authorization`, path `/api/v1/libraries/2/upload`, part name `file`, filename `Dune.epub`, content bytes; answers 201), `TestClient_UploadForbidden` (403 `{"message":"Insufficient permissions"}` → error containing `403`).
- [ ] **Step 2: Run** `go test ./internal/adapters/bookorbit/` → FAIL.
- [ ] **Step 3: Implement**; extend `send` only as far as needed to pass a non-JSON body and content type.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(bookorbit): list libraries and upload a book`.

### Task 4: Import service

**Files:**
- Create: `internal/domain/importing/service.go`
- Test: `internal/domain/importing/service_test.go` (fakes for DRM, Shelf, Store in the test file)

**Interfaces:**
- Consumes: Task 1 ports.
- Produces:
  ```go
  func NewService(drm DRM, shelf Shelf, store Store) *Service
  type Step int // StepFulfill, StepStrip, StepUpload
  type StepError struct { Step Step; Kept bool; Err error } // Kept: a pending import remains
  func (s *Service) Libraries(ctx context.Context, user reading.UserID) ([]Library, error)
  func (s *Service) Import(ctx context.Context, user reading.UserID, name string, lib LibraryID, src io.Reader) error
  func (s *Service) Retry(ctx context.Context, user reading.UserID, id PendingID) error
  func (s *Service) Pending(user reading.UserID) ([]Pending, error)
  func (s *Service) Discard(user reading.UserID, id PendingID) error
  ```
- Import: `KindOf(name)` first (ErrUnsupported, nothing created); `store.Create`; write `src` into the dir; ACSM → `Fulfill` (failure: Delete the dir, `StepError{StepFulfill, false, err}`); then `Save` the Pending (File = protected file) **before** Strip; then the shared strip+upload path. The uploaded name is the protected file's base name (for an ACSM, the title-based name from Fulfill). Success → Delete. Failure → Save with `Err` set, `StepError{…, Kept: true}`.
- Retry: `Get`, then the shared strip+upload path. Never calls Fulfill.
- A `sync.Mutex` held for the whole of Import and Retry.

- [ ] **Step 1: Write failing tests**
  - `TestImport_ACSM`: fulfill → strip → upload called in order with the title name; store empty after.
  - `TestImport_EPUBUnprotected`: Strip returns false → the protected path itself is uploaded.
  - `TestImport_Unsupported`: `x.mobi` → ErrUnsupported, `store.Create` not called.
  - `TestImport_FulfillFails`: StepError{StepFulfill, Kept:false}; store empty.
  - `TestImport_UploadFailsThenRetry`: upload fails → StepError{StepUpload, Kept:true}, one pending with Err; Retry with upload fixed → Fulfill call count still 1, store empty.
  - `TestImport_Serialized`: first import's Upload blocks on a channel; second Import started in a goroutine has not reached Fulfill until the first is released; both succeed.
- [ ] **Step 2: Run** `go test ./internal/domain/importing/` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS (`go test -race`).
- [ ] **Step 5: Commit** `feat(importing): import service`.

### Task 5: Pending-import store on disk

**Files:**
- Create: `internal/adapters/files/imports.go`
- Test: `internal/adapters/files/imports_test.go`

**Interfaces:**
- Consumes: `importing.Store`.
- Produces: `func NewImports(root string) *Imports` — `root` is `<state_dir>/imports`; layout `<root>/<user>/<id>/` with `pending.json` (the Pending minus ID). ID: 16 random bytes, hex. `Get`/`Delete` validate the id is 32 hex chars before touching the disk (ErrNotFound otherwise). A directory without `pending.json` is not listed (an import in progress or interrupted before Save) — `List` skips it.

- [ ] **Step 1: Write failing tests** `TestImports_RoundTrip` (Create, Save, List, Get, Delete), `TestImports_OtherUser` (user B's Get/Delete of A's id → ErrNotFound, A's dir intact), `TestImports_BadID` (`../x` → ErrNotFound), `TestImports_UnsavedNotListed`.
- [ ] **Step 2: Run** `go test ./internal/adapters/files/` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(files): pending imports on disk`.

### Task 6: Config, wiring and web page

**Files:**
- Modify: `internal/adapters/config/config.go` (+ test): `Config.Adobe *Adobe{DeviceFile, ActivationFile, DeviceKeyFile string}`, JSON `adobe.device_file|activation_file|device_key_file`, each resolved with `credentialFile`; partial section → error `adobe: device_file, activation_file and device_key_file are required`.
- Modify: `cmd/reader-hub/main.go`: when `cfg.Adobe != nil`, `libgourou.Prepare(<state_dir>/adobe, …)` (log a warning when `warn`), build `importing.NewService(libgourou.Tools{Dir: …}, bookorbitShelf{…}, files.NewImports(<state_dir>/imports))` and pass it to `web.New`; nil otherwise. `bookorbitShelf` mirrors `readeckSaver` (per-user `config.Conn`, `hub.ErrNotConfigured` for a user without BookOrbit, token read per call) with its own `http.Client{Timeout: 5 * time.Minute}`.
- Modify: `internal/adapters/web/web.go` (routes, `New(cfg, manage, imp *importing.Service, log)`), Create `internal/adapters/web/import.go`, `templates/import.html`, `templates/import_delete.html`; Modify `templates/home.html` (link « Importer un livre » when available).
- Test: `internal/adapters/web/pages_test.go` (or a new `import_test.go`), with a fake-backed `importing.Service`.

Routes: `GET /web/import`, `POST /web/import`, `POST /web/import/{id}/retry`, `GET|POST /web/import/{id}/delete`, all `s.authed`. Unavailable (service nil, or `Libraries` → `hub.ErrNotConfigured`) → `s.notFound`. `POST /web/import` wraps the body in `http.MaxBytesReader(200<<20)`; too large → 413 message « Fichier trop gros (200 Mo maximum) ». Results via `s.message`: success « « Dune.epub » ajouté à « Livres ». », failure names the step (« Téléchargement depuis la librairie », « Retrait de la DRM », « Envoi à BookOrbit ») and the error, plus « Le fichier protégé est conservé : tu peux réessayer depuis la page d'import. » when Kept. BookOrbit unreachable on GET → page shows the error, form disabled, pending list still shown.

- [ ] **Step 1: Write failing tests**: config (full section resolved against `$CREDENTIALS_DIRECTORY`, partial → error, absent → nil); web: `TestImport_NotAvailable` (nil service → 404, home has no link), `TestImport_Success`, `TestImport_TooLarge` (413), `TestImport_StepFailureKept` (message mentions « Envoi à BookOrbit » and the retry hint), `TestImport_RetryOtherUsersID` (404).
- [ ] **Step 2: Run** `mise run test` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `mise run test && mise run lint` → PASS; `nix build` (after `git add`).
- [ ] **Step 5: Docs**: in `docs/superpowers/specs/2026-11-28-reader-hub-design.md`, the non-goal becomes « No adding or editing books, articles or feeds through reader-hub, except importing Adobe-protected books into BookOrbit (`2026-12-01-adobe-import-design.md`) »; add the spec and this plan to `CLAUDE.md`'s Design list; document the `adobe` section where the config format is documented.
- [ ] **Step 6: Commit** `feat(web): import Adobe-protected books`, then open the PR.

### Task 7: Deployment (Crocmagnon/nixos-config, separate PR, after Task 6 is merged)

**Files:**
- Modify: `hosts/srv-1/services/reader-hub.nix`, `hosts/srv-1/age/agenix-rules.nix`, the flake input bump for reader-hub.

- `path = [ pkgs.libgourou ];` on `reader-hub.service`.
- `LoadCredential` on `reader-hub.service`: `bookorbit-gaugendre` (same secret as the poll unit), `adobe-device`, `adobe-activation`, `adobe-devicesalt`.
- Config: `adobe = { device_file = "adobe-device"; activation_file = "adobe-activation"; device_key_file = "adobe-devicesalt"; };`.
- Header comment: the import page, the working copy in `/var/lib/private/reader-hub/adobe/` (wins over agenix; delete it to switch activation), how to activate (`nix shell nixpkgs#libgourou -c adept_activate …`), keep a copy of an anonymous activation outside srv-1, the BookOrbit key needs « Upload books ».
- **Blocked on Gabriel:** the three activation files (to encrypt with agenix), and the new BookOrbit key replacing `reader-hub-bookorbit-gaugendre` once tested. Prepare the PR as a draft without them; never invent secrets.

- [ ] **Step 1:** Edit, `nix build .#nixosConfigurations.srv-1.config.system.build.toplevel` (or the repo's documented check) → builds.
- [ ] **Step 2:** Commit, open a draft PR listing the missing secrets.
