# EPUB Readeck généré par reader-hub, images allégées

Date : 2026-12-19 · Origine : [reader-xteink#60](https://github.com/Crocmagnon/reader-xteink/issues/60)

## Intention

Sur la liseuse X4 Pro (reader-xteink), certaines images d'articles Readeck mettent plusieurs secondes à s'afficher.
Cas de l'issue : un PNG RGBA de 1500×1560, 3,1 Mo, entièrement opaque et photographique. Au premier affichage, la
liseuse l'extrait du zip vers la SD et le décode en entier (~9,4 Mo RGBA décompressés). Le canal alpha la prive en
plus du chemin de décodage accéléré. Un JPEG se décode directement à 1/2, 1/4 ou 1/8, bien plus vite. La liseuse
choisit son décodeur d'après l'extension, donc un JPEG doit s'appeler `.jpg`. En JPEG q90, cette image pèse 485 Ko.

Aujourd'hui, `readeck.Client.File` transmet tel quel l'EPUB exporté par Readeck (`/article.epub`). Miniflux, lui,
construit son EPUB dans reader-hub (`internal/adapters/miniflux/book.go`), avec un générateur repris de Readeck
0.23.6.

Décision de Gabriel : corriger dans reader-hub, pas dans le firmware. reader-hub génère lui-même l'EPUB des
articles Readeck avec le générateur de Miniflux. Les articles ont ainsi un seul chemin, et les images sont traitées
au téléchargement.

## Objectifs

- Les articles Readeck ajoutés après le déploiement arrivent sur les liseuses avec leurs gros PNG opaques
  réencodés en JPEG `.jpg`, à la même taille en pixels : la qualité reste intacte sur Kobo.
- Un générateur EPUB d'articles commun à Miniflux et Readeck, avec un rendu proche de l'export Readeck actuel.
- Miniflux profite du même traitement des images.

## Non-objectifs

- Les livres BookOrbit : ce sont des livres d'éditeur, et réécrire leur fichier serait un post-traitement générique
  d'EPUB. À faire seulement si un livre lent se présente.
- Les articles Readeck déjà stockés. Le `FileTag` Readeck est vide, donc ces articles ne sont jamais retéléchargés.
- Les changements dans le firmware.
- Réduire la taille en pixels des images.
- Le WebP.

## Anti-objectifs

- Perdre du contenu d'un article qui s'affiche aujourd'hui : texte, images ou liens.
- Une image visiblement dégradée sur Kobo.
- Une dépendance tierce : seulement `image/png`, `image/jpeg` et `image` de la bibliothèque standard.

## Contraintes

- `CLAUDE.md` : les adapters ne s'importent pas entre eux. Le code commun sort donc de `internal/adapters/`.
- Les positions envoyées à Readeck ne dépendent pas du HTML : `read_anchor` est toujours vidé, seul le pourcentage
  part (`readeck/translate.go`). Changer la structure de l'EPUB ne casse donc pas la synchronisation.
- Constaté sur la stack locale avec Readeck 0.23.6 :
  - `GET /api/bookmarks/{id}/article`, avec le jeton, renvoie un fragment HTML (`<section><article>…`).
  - Ses images sont des URLs absolues `<schéma>://<hôte de la requête>/bm/<xx>/<id>/_resources/<nom>.<ext>`.
    L'hôte vient de l'en-tête `Host`, donc de l'URL que reader-hub appelle.
  - Ces URLs répondent 200 même sans jeton.
  - Readeck archive toutes les images d'un article : son contenu ne pointe sur aucun autre hôte.
  - `GET /api/bookmarks/{id}` donne `title`, `site_name`, `authors`, `lang`, `description`, `url`, `created`,
    `reading_time` (en minutes) et, quand il est connu, `published`.

## Approches envisagées

1. **Générer l'EPUB Readeck dans reader-hub avec un générateur commun** (retenue par Gabriel). Un seul chemin
   pour les articles, des images traitées au téléchargement, un rendu maîtrisé. Plus de code : déplacer le
   générateur, l'étoffer et brancher Readeck dessus.
2. **Réencoder les images dans l'EPUB exporté par Readeck.** Moins de code, et le rendu de Readeck reste à
   l'identique. En revanche, cela fait deux chemins pour les articles, et un post-traitement de zip à maintenir.
   Écartée : Gabriel préfère un seul chemin et juge le déplacement simple.
3. **Corriger dans le firmware** (pré-décoder l'image, décodage interruptible). Écartée pour l'instant : cela ne
   règle pas le poids du fichier, et la correction côté serveur sert aussi les autres liseuses.

## Conception

### Package commun `internal/lib/articlebook`

Ce n'est pas un adapter : il ne parle à aucun service extérieur, donc les deux adapters peuvent l'importer sans
enfreindre la règle de `CLAUDE.md`. On y déplace depuis `internal/adapters/miniflux` :

- le sous-package `epub`, qui devient `internal/lib/articlebook/epub` ;
- `xhtml.go` (`toXHTML`, `xmlChars`, etc.) ;
- `chapter.html.tmpl` et `stylesheet.css` ;
- le cœur de `buildEPUB`, qui devient `articlebook.Build` ; ses plafonds et son délai deviennent des paramètres
  (voir « Limites par source ») ;
- `imageExt`, complété de `image/svg+xml` → `svg`.

Les en-têtes de licence et de provenance (AGPL, Readeck 0.23.6) suivent les fichiers.

L'entrée commune est une structure, pas une interface :

```go
type Article struct {
    ID          string    // dc:identifier, déjà préfixé : "urn:reader-hub:<source>:<id>"
    Title, Site, URL, Lang, Description string
    Authors     []string
    Date        time.Time // zéro : pas de date affichée
    ReadingTime int       // minutes ; 0 : rien d'affiché
    HTML        string    // contenu, pas forcément du XML bien formé
}

// FetchImage télécharge une image de l'article et renvoie ses octets et son type MIME.
type FetchImage func(ctx context.Context, url string) (data []byte, mediaType string, err error)

// Limits borne les images d'un article ; une valeur nulle ne borne pas.
type Limits struct {
    ImageBytes int           // par image, après réencodage
    TotalBytes int           // pour l'article, après réencodage
    Timeout    time.Duration // pour télécharger toutes les images de l'article
}

func Build(ctx context.Context, a Article, fetch FetchImage, lim Limits) ([]byte, error)
```

Le type MIME que renvoie `fetch` décide de l'extension (`imageExt`) ; chaque fetcher filtre les types qu'il accepte.

Les noms exacts sont laissés au constructeur. Une image qu'on ne peut pas télécharger, ou qui dépasse un plafond,
est remplacée par son texte alternatif ; elle ne fait jamais échouer la construction (comportement actuel).

### Gabarit étoffé

Le gabarit garde sa structure actuelle et ajoute ce qu'affiche l'export Readeck :

- la description en `<p class="desc">` sous le titre, si elle n'est pas vide (retirée le 2026-12-31, #136 : elle
  répète souvent le début de l'article) ;
- les auteurs, joints par « , » et précédés de « By » ;
- le temps de lecture : « About 1 minute read », « About N minutes read ». Il est toujours en anglais, Gabriel ne
  tient pas à la langue.

Le CSS de Readeck (`stylesheet.css`) style déjà `.desc` et `.info`.

### Traitement des images, dans `Build`

Il s'applique à chaque image téléchargée, avant les plafonds :

- Une image `image/png` de plus de 256 Ko est examinée.
- Ses dimensions sont lues d'abord avec `image.DecodeConfig`. Au-delà de 40 mégapixels, elle n'est pas décodée et
  passe telle quelle, puis les plafonds s'appliquent comme aujourd'hui. Cela évite qu'une image piège n'épuise la
  mémoire.
- Si tous ses pixels sont opaques (alpha = 0xffff), elle est encodée en JPEG qualité 90, à la même taille en pixels.
- Le JPEG remplace le PNG si son poids est au plus la moitié de celui du PNG. Le fichier prend alors l'extension
  `.jpg` et le type `image/jpeg`.
- Sinon, ou en cas d'erreur de décodage, le PNG d'origine est gardé.

Un journal `slog.Info` par image réencodée donne l'article, le poids avant et après, et les dimensions. Il sert à
vérifier en production que le traitement se déclenche.

### Limites par source (choix de Gabriel, 2026-12-19)

Les plafonds de Miniflux feraient perdre à Readeck des images que son export montre aujourd'hui (huit JPEG de
800 Ko, un JPEG de 3 Mo, un SVG). Chaque source a donc ses limites :

- **Miniflux**, dont les images viennent d'Internet, garde les siennes : 2 Mo par image et 5 Mo par article,
  appliqués après le réencodage, 60 s pour toutes les images, et seulement JPEG, PNG, GIF et WebP.
- **Readeck** n'a ni plafond par image, ni budget par article, ni délai d'ensemble. Ses images sont déjà
  archivées chez lui et son export n'en a pas. Seul le délai par requête de son client HTTP s'applique.

Dans les deux fetchers, le téléchargement d'un fichier est limité à 16 Mo bruts (2 Mo aujourd'hui chez Miniflux),
comme garde-fou mémoire. Le plafond de 2 Mo de Miniflux s'applique après le réencodage : sinon, une image comme
celle de l'issue (3,1 Mo) serait refusée avant d'être allégée.

### Miniflux

`miniflux.buildEPUB` est remplacé par la conversion `entry` → `articlebook.Article` :

- `ID` vaut `"urn:reader-hub:miniflux:" + entryUID(...)` ;
- `Site` vaut le titre du flux ;
- `Authors` contient l'auteur seul s'il n'est pas vide ;
- `Date` vaut `created_at` ;
- `ReadingTime` vaut le `reading_time` de l'entrée Miniflux ;
- `Description` reste vide ;
- `Limits` : `{ImageBytes: 2 Mo, TotalBytes: 5 Mo, Timeout: 60 s}`.

Le fetcher d'images (`images.go`, sa protection contre les adresses locales et `rewriteImageURL`) reste dans
`miniflux`. Seule sa limite brute passe à 16 Mo.

### Readeck

`File` ne télécharge plus `/article.epub`. Il fait les étapes suivantes :

1. `GET /api/bookmarks/{id}` pour les métadonnées.
2. `GET /api/bookmarks/{id}/article` pour le HTML.
3. `articlebook.Build` avec :
   - `ID` : `"urn:reader-hub:readeck:" + id` ;
   - `Site` : `site_name` ;
   - `Date` : `published` s'il est présent, sinon rien ;
   - `ReadingTime` : `reading_time`.

`Limits` est vide : aucune borne, voir « Limites par source ».

Le fetcher d'images de Readeck accepte toute URL dont le chemin commence par `/bm/`, quel que soit son hôte. Il la
télécharge par `c.base + chemin + requête`, avec le client HTTP du client Readeck et son jeton. L'hôte et le schéma
écrits dans le HTML sont ignorés : en production, Readeck peut écrire son URL publique, ou `http` derrière un proxy,
alors que reader-hub l'appelle à une autre adresse. Toute autre URL est refusée, et l'image est remplacée par son
texte alternatif. Pas de protection contre les adresses locales : on n'appelle que Readeck, comme pour son API.

Le type de l'image vient de l'en-tête `Content-Type` de Readeck (et non de `http.DetectContentType`, qui ne
reconnaît pas le SVG). Il est accepté s'il figure dans `imageExt`, SVG compris.

`Item` ne change pas.

## Laissé au constructeur

- Les noms, la découpe en fichiers et la migration des tests existants de `miniflux` vers `articlebook`.
- Les noms des images dans l'EPUB (`Images/img-N.<ext>` aujourd'hui).
- Tests attendus :
  - réencodage : PNG opaque et gros → `.jpg` ; PNG avec transparence, petit PNG, PNG dont le JPEG n'est pas assez
    léger → inchangés ; PNG au-delà de 40 Mpx → non décodé ;
  - le plafond de 2 Mo appliqué après réencodage ; des `Limits` vides ne bornent rien ;
  - gabarit : description, auteurs et temps de lecture présents ou absents ;
  - `readeck.File` contre un faux serveur : métadonnées, HTML et une image `/bm/…` embarquée ; une image d'un
    autre chemin refusée ; une image `/bm/…` écrite avec un autre hôte téléchargée depuis l'URL configurée ; un
    SVG embarqué ; une image de plus de 2 Mo gardée.
- Essai réel sur la stack locale : un article Readeck avec un gros PNG opaque, puis vérifier l'EPUB servi
  (`.jpg` présent, rendu correct). Ensuite, essai sur la X4 Pro par Gabriel (label `à tester`).

## Plus tard

- Les EPUB déposés sur la SD hors reader-hub : pré-décodage firmware ou décodage interruptible (reader-xteink).
- WebP, BookOrbit.
- Réduire la taille en pixels des très grandes images, si le JPEG pleine taille reste lent.
- Les articles Readeck stockés avant le déploiement gardent l'export Readeck : pas de retéléchargement.
- Le réencodage d'une image (jusqu'à 40 Mpx) ignore le contexte : `Limits.Timeout` ne l'interrompt pas.
- Readeck servi sous un sous-chemin (`https://h/readeck`) : ses images sont en `/readeck/bm/…`, refusées par le
  fetcher, et disparaissent de l'EPUB.
- Un 404 de Readeck sur un article n'est pas traduit en `ErrNotFound` (comme avant ce changement).
