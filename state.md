# EPUB Readeck généré par reader-hub, images allégées (reader-xteink issue 60)

Origine : [reader-xteink#60](https://github.com/Crocmagnon/reader-xteink/issues/60), « image display is sometimes
slow ». Worktree `../reader-hub-readeck-epub`, branche `readeck-epub` (depuis `origin/main` 937966b), rien de commité.
Transféré depuis une session reader-xteink le 2026-12-19. Sujet précédent (traduction de l'UI, #120) clos.

## Diagnostic (fait, 2026-12-19)

- EPUB de l'issue (export Readeck) : `dev/stack/.cache/issue60.epub` (ignoré par git). Image lente :
  `OEBPS/Images/L3gDnXDqUfrpxaNtRWGYWz.png`, 1500×1560 RGBA, 3,1 Mo, alpha entièrement opaque, photographique.
  En JPEG : q85 370 Ko, q90 485 Ko.
- Sur la liseuse X4 Pro, premier affichage : extraction de l'image du zip vers la SD, décodage PNG complet
  (~9,4 Mo RGBA décompressés), réduction + tramage, cache `.pxc`. Le RGBA coupe en plus le chemin accéléré.
  Le JPEG se décode directement à 1/2, 1/4, 1/8 (bien plus rapide). La liseuse choisit le décodeur par
  l'extension du fichier : un JPEG doit s'appeler `.jpg`.
- Aujourd'hui : Readeck `File` (`internal/adapters/readeck/client.go`) transmet `/article.epub` tel quel ;
  Miniflux construit son EPUB (`internal/adapters/miniflux/book.go`, générateur `miniflux/epub` adapté de Readeck
  0.23.6, images via `images.go`, plafond 2 Mo par image, budget total par entrée).
- Le `FileTag` Readeck est vide : un article déjà stocké n'est jamais retéléchargé, le changement ne touche que les
  nouveaux articles. Les positions poussées à Readeck n'utilisent pas le HTML (`read_anchor` toujours vidé,
  pourcentage seul, `readeck/translate.go`).

## Decisions (Gabriel, 2026-12-19)

- Confirmé après le constat sur le post-traitement : on garde la génération. Le rendu EPUB sort de `miniflux` dans
  un package commun `internal/lib/articlebook`, étoffé (description, auteurs, temps de lecture en anglais),
  branché sur Miniflux et Readeck avec une entrée commune.

- Corriger côté reader-hub, pas dans le firmware pour l'instant.
- reader-hub génère lui-même l'EPUB Readeck avec le générateur déjà utilisé pour Miniflux : un seul chemin pour les
  articles, traitement des images à leur téléchargement.
- BookOrbit exclu (livres d'éditeur, réécrire leur fichier serait un post-traitement générique d'EPUB ; à faire
  seulement si un livre lent se présente).
- Critère proposé (à confirmer dans la spec) : réencoder en JPEG q90 un PNG de plus de 256 Ko, entièrement opaque,
  dont le JPEG fait au plus la moitié ; même taille en pixels (qualité Kobo préservée), fichier renommé `.jpg`.
  Bibliothèque standard Go seulement (`image/png`, `image/jpeg`). Le plafond de 2 Mo s'applique après réencodage.

## Vérifié sur la stack locale (Readeck 0.23.6, 2026-12-19)

- `GET /api/bookmarks/{id}/article` (jeton) : fragment HTML (`<section><article>…`), images en URLs absolues
  `<hôte de la requête>/bm/<xx>/<id>/_resources/<nom>.<ext>` ; l'hôte suit l'en-tête `Host` (donc l'URL configurée
  dans reader-hub). Ces URLs répondent 200 sans jeton. Readeck archive toutes les images : seul son hôte sert.
- L'export Readeck a en plus du gabarit Miniflux : description (`p.desc`), « By <auteurs> », temps de lecture
  localisé (`About 1 minute read`), `<main class="content">`. Même CSS (celui de reader-hub = celui de Readeck +
  en-tête de licence). L'API donne `description`, `authors`, `lang`, `word_count`, `reading_time`.
- Règle du dépôt : les adapters ne s'importent pas ; le générateur (`miniflux/epub`, `xhtml.go`, gabarit, CSS) doit
  sortir de `miniflux` pour servir aussi à `readeck`.
- Constat : réencoder les images dans l'EPUB exporté par Readeck (post-traitement du zip) serait bien plus court
  et garderait son rendu à l'identique ; question posée à Gabriel (voir ci-dessous).

## Next step

Spec écrite : `docs/plans/2026-12-19-readeck-epub-design.md` (non commitée). Builder check fait ; réponse de Gabriel sur les limites, puis mise à jour de la spec (dont : images Readeck =
tout chemin `/bm/` téléchargé depuis l'URL configurée, quel que soit l'hôte, mon choix), artefact `reader-hub: docs/plans/2026-12-19-readeck-epub-design.md` pour Gabriel, puis plan
(`superpowers:writing-plans`).

## Plus tard

- EPUB déposés sur la SD hors reader-hub : pré-décodage firmware des images de la page suivante, ou décodage
  interruptible par un changement de page (reader-xteink).
- WebP non traité. BookOrbit (voir Decisions).

## Coordination

- Session « Issue 62 » (reader-xteink, popup de notes) : ne touche pas reader-hub ; prévenue que l'issue 60 ne
  touche plus reader-xteink. Le worktree reader-xteink `../reader-xteink-60` (branche `fix/60-slow-image-render`,
  sans commit) n'a servi qu'au diagnostic : à supprimer.

## Pour l'utilisateur, non lu

- Question (2026-12-19) : limites d'images pour Readeck. Les plafonds Miniflux (2 Mo/image, 5 Mo/article, 60 s,
  jpeg/png/gif/webp) feraient perdre des images que l'export Readeck montre aujourd'hui. Options : (a) limites par
  source, Readeck sans budget, garde-fou 16 Mo/fichier, types servis par Readeck dont SVG (recommandé) ; (b) relever
  les limites communes ; (c) accepter la perte.


- Reporté du sujet précédent : `docs/plans/ecosystem.md` (« Ce qui tourne ») indique encore reader-hub `819dd1e`
  en prod, à mettre à jour (37ce901, nixos-config #108) ; la branche `docs/ecosystem-is-vision` le réécrit
  peut-être déjà.
