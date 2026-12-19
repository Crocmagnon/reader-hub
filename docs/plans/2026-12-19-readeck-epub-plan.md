# EPUB Readeck généré par reader-hub — plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** reader-hub construit l'EPUB des articles Readeck avec le générateur de Miniflux, déplacé dans un package
commun, et réencode en JPEG `.jpg` les gros PNG opaques de tous les articles.

**Architecture:** le générateur (`epub`, conversion XHTML, gabarit, CSS) sort de `internal/adapters/miniflux` vers
`internal/lib/articlebook`, qui expose `Article`, `FetchImage`, `Limits` et `Build`. Le réencodage des PNG vit dans
`Build`. Chaque adapter remplit un `Article` et fournit son fetcher et ses limites.

**Tech Stack:** Go (version de `go.mod`), bibliothèque standard seulement (`image`, `image/png`, `image/jpeg`).

**Spec:** `docs/plans/2026-12-19-readeck-epub-design.md`

## Global Constraints

- Aucune dépendance tierce nouvelle.
- `internal/lib/articlebook` n'importe aucun adapter ni le domaine. Les adapters ne s'importent pas entre eux.
- Les en-têtes SPDX et de provenance (AGPL, Readeck 0.23.6) suivent les fichiers déplacés.
- Seuil de réencodage : PNG de plus de 256 Ko (`256 << 10`), sans décodage au-delà de 40 mégapixels
  (`40_000_000` pixels), tous pixels opaques (alpha `0xffff`), JPEG qualité 90, gardé si son poids ≤ la moitié de
  celui du PNG. Sinon, ou en cas d'erreur, le PNG d'origine est gardé.
- Limites Miniflux : `ImageBytes: 2 << 20`, `TotalBytes: 5 << 20`, `Timeout: 60 * time.Second`. Limites
  Readeck : `Limits{}` (rien n'est borné).
- Les deux fetchers lisent au plus 16 Mo bruts par fichier (`16 << 20`).
- Temps de lecture toujours en anglais : `About 1 minute read`, `About N minutes read`.
- Les commandes `mise run test` et `mise run lint` passent à la fin de chaque tâche.

## Review Focus

1. Un article Readeck dont le HTML écrit l'URL publique de Readeck (autre hôte, `https`) : ses images `/bm/…` sont
   quand même embarquées, téléchargées depuis l'URL configurée (test de la tâche 4).
2. Un PNG piège (dimensions énormes, petit fichier compressé) : il n'est pas décodé, aucune allocation géante
   (tâche 3, `TestReencode_HugeDimensionsNotDecoded`).
3. Un PNG corrompu ou un faux PNG (en-tête seul, comme les tests actuels) : gardé tel quel, la construction
   n'échoue pas (tâche 3).
4. Un même `src` présent deux fois après réencodage : un seul fichier `.jpg`, deux références (tâche 3).
5. Une erreur sur `/article` ou sur les métadonnées : `File` renvoie une erreur, comme aujourd'hui sur
   `/article.epub`, pour que le poller réessaie (tâche 4, e2e « retry »).

---

### Task 1: Déplacer le générateur dans `internal/lib/articlebook`

Déplacement sans changement de rendu : les tests existants, déplacés, passent sans changer leurs attentes.

**Files:**
- Move: `internal/adapters/miniflux/epub/` → `internal/lib/articlebook/epub/`
- Move: `internal/adapters/miniflux/xhtml.go`, `xhtml_test.go` → `internal/lib/articlebook/`
- Move: `internal/adapters/miniflux/chapter.html.tmpl`, `stylesheet.css` → `internal/lib/articlebook/`
- Create: `internal/lib/articlebook/book.go`, `book_test.go` (repris de `miniflux/book.go` et `book_test.go`)
- Modify: `internal/adapters/miniflux/book.go` (ne garde que `entry`, `feed`, `category`, `entryUID` et la conversion),
  `book_test.go` (ne garde que `TestEntryUID` et un test de la conversion)
- Modify: `internal/adapters/miniflux/images.go` (`imageExt` vient de `articlebook.ImageExt`)
- Modify: `CLAUDE.md` (Layout : une ligne pour `internal/lib/`)

**Interfaces:**
- Produces (package `articlebook`) :
  ```go
  type Article struct {
      ID          string // dc:identifier complet, ex. "urn:reader-hub:miniflux:<uid>"
      Title, Site, URL, Lang, Description string
      Authors     []string
      Date        time.Time
      ReadingTime int
      HTML        string
  }
  type FetchImage func(ctx context.Context, url string) (data []byte, mediaType string, err error)
  type Limits struct {
      ImageBytes int
      TotalBytes int
      Timeout    time.Duration
  }
  var ImageExt map[string]string // type MIME → extension ; jpeg, png, gif, webp
  func Build(ctx context.Context, a Article, fetch FetchImage, lim Limits) ([]byte, error)
  ```
  Une valeur nulle de `Limits` ne borne pas. Le chapitre reste `Text/entry.xhtml`, les images `Images/img-N.<ext>`.
- Produces (package `miniflux`) : `func (e entry) article() articlebook.Article` et
  `var limits = articlebook.Limits{ImageBytes: 2 << 20, TotalBytes: 5 << 20, Timeout: 60 * time.Second}`.

- [x] **Step 1: Déplacer les fichiers avec `git mv`**, puis adapter les noms de package et les imports.
  `toXHTML` et `xmlChars` restent non exportés dans `articlebook`.
- [x] **Step 2: Réécrire les tests `TestBuildEPUB_*` dans `articlebook/book_test.go`** contre `Build`, avec un
  `testArticle(html string) Article` équivalent à `testEntry` (ID `urn:reader-hub:miniflux:abc`, Site `The Blog`,
  Authors `[]string{"Jane Doe"}`) et les limites Miniflux. Attentes inchangées. Ajouter :
  ```go
  func TestBuild_ImageCapPerImage(t *testing.T) // ImageBytes: 100 ; image de 101 octets → alt texte, pas de fichier
  func TestBuild_ZeroLimitsBoundNothing(t *testing.T) // Limits{} ; trois images de 3 Mo → trois fichiers
  ```
- [x] **Step 3: Implémenter `Build`** à partir de `buildEPUB`. Le plafond par image se vérifie maintenant dans
  `Build` (`lim.ImageBytes > 0 && len(data) > lim.ImageBytes` → refusée). Le budget et le délai ne s'appliquent que
  s'ils sont non nuls. Le gabarit garde exactement son rendu actuel : `Site` → `{{.Site}}`, le premier auteur
  → `{{.Author}}`.
- [x] **Step 4: `miniflux.Client.File`** appelle `articlebook.Build(ctx, e.article(), c.fetch, limits)`.
  `article()` remplit : `ID` = `"urn:reader-hub:miniflux:" + entryUID(e.Feed.SiteURL, e.ID)`, `Site` = titre du
  flux, `Authors` = `[e.Author]` si non vide, `Date` = `CreatedAt`, `Lang` = `Language`.
  Test `TestEntry_Article` : ces champs sur `testEntry`.
- [x] **Step 5: Vérifier** — `mise run test` et `mise run lint` : PASS. `git grep -n "miniflux/epub"` ne renvoie
  rien.
- [x] **Step 6: Commit** — `refactor: move the article EPUB builder to internal/lib/articlebook`

### Task 2: Gabarit étoffé (description, auteurs, temps de lecture)

**Files:**
- Modify: `internal/lib/articlebook/chapter.html.tmpl`, `book.go`, `book_test.go`
- Modify: `internal/adapters/miniflux/book.go` (champ ``ReadingTime int `json:"reading_time"` `` dans `entry`, recopié
  dans `article()`), `book_test.go`

**Interfaces:**
- Consumes: `Article`, `Build` (tâche 1).

- [x] **Step 1: Tests**
  ```go
  func TestBuild_Header(t *testing.T)
  // Description "A short summary." → chapitre contient `<p class="desc">A short summary.</p>`, après le <h1>
  // Authors {"Ada", "Bob"} → `<li>By Ada, Bob</li>`
  // ReadingTime 1 → `<li>About 1 minute read</li>` ; 4 → `<li>About 4 minutes read</li>`
  func TestBuild_HeaderEmptyFields(t *testing.T)
  // Description "", Authors nil, ReadingTime 0 → ni `class="desc"`, ni "By ", ni "minute"
  ```
  Le chapitre doit rester du XML valide (`parseStrict`).
- [x] **Step 2: Vérifier qu'ils échouent** — `go test ./internal/lib/articlebook -run TestBuild_Header` : FAIL.
- [x] **Step 3: Implémenter** dans le gabarit : `<p class="desc">` entre le `<h1>` et `<ul class="info">` ; dans la
  liste, après le site et la date : `By <auteurs joints par ", ">`, puis le lien, puis le temps de lecture. Les
  textes passent par `xmlChars`. Le `{{.Author}}` de la tâche 1 disparaît au profit de la liste.
- [x] **Step 4: Miniflux** — `TestEntry_Article` vérifie `ReadingTime` recopié depuis `reading_time`.
- [x] **Step 5: Vérifier** — `mise run test` : PASS.
- [x] **Step 6: Commit** — `feat(articlebook): description, authors and reading time in the article header`

### Task 3: Réencodage des PNG opaques en JPEG

**Files:**
- Create: `internal/lib/articlebook/reencode.go`, `reencode_test.go`
- Modify: `internal/lib/articlebook/book.go` (appel avant les plafonds), `book_test.go`
- Modify: `internal/adapters/miniflux/images.go` (`maxImageBytes` → `16 << 20`, renommé `maxFetchBytes`),
  `images_test.go`

**Interfaces:**
- Consumes: `Build` (tâche 1).
- Produces: `func reencode(data []byte, mediaType string) ([]byte, string)` et
  `func smallerEnough(jpegLen, pngLen int) bool` (`2*jpegLen <= pngLen`) ; `reencode` qui renvoie les octets et le type à
  embarquer (`image/jpeg` si réencodé, sinon l'entrée inchangée).

- [x] **Step 1: Tests** — les images sont générées dans les tests : un bruit pseudo-aléatoire déterministe
  (`math/rand/v2` avec une graine fixe) donne un PNG photographique lourd.
  ```go
  func TestReencode_OpaqueLargePNG(t *testing.T)      // 800×800 opaque bruité (> 256 Ko) → "image/jpeg", len ≤ len(png)/2, mêmes dimensions (image.DecodeConfig)
  func TestReencode_TransparentPNGKept(t *testing.T)  // même image, un pixel alpha 0x7fff → octets et type inchangés
  func TestReencode_SmallPNGKept(t *testing.T)        // PNG < 256 Ko → inchangé, sans décodage
  func TestSmallerEnough(t *testing.T)               // smallerEnough(500, 1000) vrai ; smallerEnough(501, 1000) faux
  func TestReencode_HugeDimensionsNotDecoded(t *testing.T) // en-tête IHDR 10000×5000 (50 Mpx) dans un fichier > 256 Ko → inchangé
  func TestReencode_CorruptPNGKept(t *testing.T)      // pngHeader + 300 Ko de zéros → inchangé
  func TestReencode_NonPNGUntouched(t *testing.T)     // "image/jpeg" de 1 Mo → inchangé
  ```
  Le cas « JPEG pas assez léger » est couvert par `smallerEnough(jpegLen, pngLen int) bool`, testée directement :
  aucune image générée ne le donne de façon stable.
  ```go
  func TestBuild_ReencodedImage(t *testing.T)
  // fetch renvoie le PNG opaque lourd pour "u1", deux <img src="u1"> → fichier Images/img-1.jpg, manifeste
  // media-type="image/jpeg", deux src="../Images/img-1.jpg", aucun .png
  func TestBuild_CapAppliesAfterReencode(t *testing.T)
  // ImageBytes: 2 << 20 ; PNG opaque de plus de 2 Mo (1600×1600 bruité) → embarqué en .jpg
  ```
  Côté Miniflux : `TestFetchImage_SizeAndType` passe la limite à `16 << 20` (un fichier de 3 Mo est accepté, un de
  `16<<20 + 1` refusé).
- [x] **Step 2: Vérifier qu'ils échouent** — `go test ./internal/lib/articlebook ./internal/adapters/miniflux` :
  FAIL (`reencode` non défini).
- [x] **Step 3: Implémenter `reencode`** dans l'ordre : type `image/png` et `len > 256<<10`, sinon retour ;
  `image.DecodeConfig`, au-delà de 40 Mpx retour ; `png.Decode` ; opacité via `image.Image.At(...).RGBA()`
  (ou `Opaque()` si l'image l'implémente : `*image.NRGBA`, `*image.RGBA`, `*image.Gray`, `*image.Paletted`…) ;
  `jpeg.Encode` qualité 90 ; `smallerEnough`. Chaque image réencodée journalise
  `slog.Info("articlebook: image reencoded", "article", a.ID, "from", len(png), "to", len(jpg), "width", w, "height", h)`
  (l'appel de `slog` peut se faire dans `Build`, qui connaît l'article).
- [x] **Step 4: Brancher dans `Build`** juste après `fetch`, avant le plafond par image et le budget ; l'extension
  vient du type renvoyé.
- [x] **Step 5: Vérifier** — `mise run test` : PASS.
- [x] **Step 6: Commit** — `feat(articlebook): reencode large opaque PNGs as JPEG`

### Task 4: Readeck construit son EPUB

**Files:**
- Modify: `internal/adapters/readeck/client.go` (`File`), Create: `internal/adapters/readeck/images.go`
- Modify: `internal/adapters/readeck/client_test.go`, Create: `internal/adapters/readeck/images_test.go`
- Modify: `internal/lib/articlebook/book.go` (`ImageExt` : `"image/svg+xml": "svg"`)
- Modify: `cmd/reader-hub/fakereadeck_test.go`, `cmd/reader-hub/e2e_test.go`
- Modify: `README.md` ligne Readeck (« saved web articles, as Readeck's own EPUB » → « saved web articles,
  rendered as EPUB with their images »)

**Interfaces:**
- Consumes: `articlebook.Article`, `Build`, `ImageExt`, `Limits{}`.
- Produces: `func (c *Client) fetchImage(ctx context.Context, rawURL string) ([]byte, string, error)`.

- [x] **Step 1: Tests du fetcher** (`images_test.go`, serveur `httptest`) :
  ```go
  func TestFetchImage_BmPathAnyHost(t *testing.T)
  // "https://readeck.example.org/bm/ab/abc/_resources/x.png?v=1" → requête sur le serveur de test,
  // chemin "/bm/ab/abc/_resources/x.png", requête "v=1", en-tête "Authorization: Bearer tok"
  func TestFetchImage_OtherPathRefused(t *testing.T) // "https://cdn.example/x.png" et "/api/x.png" → erreur, aucune requête
  func TestFetchImage_TypeFromHeader(t *testing.T)   // Content-Type "image/svg+xml; charset=utf-8" → "image/svg+xml" ; "text/html" → erreur
  func TestFetchImage_RawCap(t *testing.T)           // corps de 16<<20 + 1 octets → erreur
  ```
- [x] **Step 2: Test de `File`** — remplacer `TestClient_File` :
  ```go
  func TestClient_FileBuildsEPUB(t *testing.T)
  // serveur : GET /api/bookmarks/x1 → {"id":"x1","title":"T","site_name":"S","authors":["A"],"lang":"en",
  //   "description":"D","url":"https://ex/a","reading_time":3,"published":"2026-12-01T00:00:00Z"} ;
  // GET /api/bookmarks/x1/article (Accept "text/html") → `<section><p>Body</p><img src="http://elsewhere/bm/x1/_resources/i.png" alt="pic"/></section>` ;
  // GET /bm/x1/_resources/i.png → petit PNG.
  // L'EPUB contient Images/img-1.png, dc:identifier "urn:reader-hub:readeck:x1", "Body", "By A",
  // "About 3 minutes read", `class="desc"`, la date "2026-12-01".
  func TestClient_FileArticleError(t *testing.T) // /article répond 500 → File renvoie une erreur
  ```
- [x] **Step 3: Vérifier qu'ils échouent** — `go test ./internal/adapters/readeck` : FAIL.
- [x] **Step 4: Implémenter.** `File` : `getJSON` des métadonnées (structure locale avec `title`, `site_name`,
  `authors`, `lang`, `description`, `url`, `reading_time`, `published *time.Time`), puis `c.do(GET, …/article,
  "text/html")` lu en entier, puis `articlebook.Build(ctx, a, c.fetchImage, articlebook.Limits{})`. `fetchImage` :
  `url.Parse`, refus si le chemin ne commence pas par `/bm/`, puis `c.do(GET, path+"?"+RawQuery si non vide, "image/*")`
  (réutilise jeton et client), `io.LimitReader(16<<20 + 1)`, type = `mime.ParseMediaType(Content-Type)`, accepté
  s'il figure dans `articlebook.ImageExt`. `c.do` reçoit un chemin : ajouter la requête au chemin.
- [x] **Step 5: e2e** — `fakeReadeck` sert `GET /api/bookmarks/{id}/article` (HTML `<p>` + le marqueur passé à
  `add`) à la place de `article.epub` ; `add(id, title, body string)`. Les comparaisons `bytes.Equal(body,
  epub("b1"))` deviennent `epubHas(t, body, "b1")` (le zip s'ouvre et son chapitre contient le marqueur). Les
  `setFail("GET /api/bookmarks/b2/article.epub")` visent `/article`. Le commentaire « five Readeck routes » est
  mis à jour.
- [x] **Step 6: Vérifier** — `mise run test` et `mise run lint` : PASS.
- [x] **Step 7: Commit** — `feat(readeck): build the article EPUB in reader-hub`

### Task 5: Essai réel sur la stack locale

**Files:**
- Modify (si besoin) : `dev/stack/articles/` — un article avec un PNG opaque lourd, généré par `stack.py` plutôt
  que commité s'il dépasse 1 Mo.

- [ ] **Step 1:** `dev/stack/up.sh`, ajouter à Readeck un article avec un gros PNG opaque (le cas de l'issue :
  ≥ 1500×1500 photographique) et un SVG, attendre le poll.
- [ ] **Step 2:** télécharger l'EPUB par l'API appareil (`READER_HUB_URL`, `READER_HUB_TOKEN`) ; vérifier
  `unzip -l` : une image `.jpg` à la place du PNG, le SVG présent, le chapitre avec titre, description, « By … »,
  temps de lecture ; les journaux de `serve`/`poll` contiennent `articlebook: image reencoded`.
- [ ] **Step 3:** un article Miniflux de la stack s'ouvre toujours avec son image (`sky.png`).
- [ ] **Step 4:** `dev/stack/down.sh`. Rapport : ce qui a été vérifié, ce qui ne l'a pas été.
- [ ] **Step 5:** après merge et déploiement, issue `à tester` sur reader-hub : ouvrir sur la X4 Pro un nouvel
  article Readeck avec une grande image ; elle s'affiche en moins d'une seconde environ, et reste nette sur Kobo.
