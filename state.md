# EPUB Readeck généré par reader-hub, images allégées (reader-xteink issue 60)

Origine : [reader-xteink#60](https://github.com/Crocmagnon/reader-xteink/issues/60), « image display is sometimes
slow ». Worktree `../reader-hub-readeck-epub`, branche `readeck-epub`, PR brouillon
[#123](https://github.com/Crocmagnon/reader-hub/pull/123). Spec `docs/plans/2026-12-19-readeck-epub-design.md`
(artefact https://claude.ai/artifact/MmWK45u6ddThTaFGT3rf9R), plan `docs/plans/2026-12-19-readeck-epub-plan.md`
(ses cases ; artefact https://claude.ai/artifact/V73xDU3zt5NMryk7WYQREX).

## Next step

PR reader-hub #123 mergée (d718cf3, 2026-12-19). Déploiement : PR nixos-config #109 (bump 37ce901 → d718cf3, système
srv-1 construit en local, worktree `../nixos-config-readeck-epub`) attend son merge (`gh pr merge 109 --repo
Crocmagnon/nixos-config --squash --admin`, refusé par l'auto-mode, à valider par Gabriel), avant 04:00 ; puis dans
le clone nixos-config sur `main` à jour : `mise run srv-1`, vérifier la version dans les journaux de reader-hub sur
srv-1 et un nouvel article Readeck (`image reencoded`). Puis issue `à tester` (X4 Pro, Kobo), mettre à jour
« Ce qui tourne » de `docs/plans/ecosystem.md`, et une fois les tests faits clore reader-xteink#60. Nettoyage :
worktrees `../reader-hub-readeck-epub` et `../nixos-config-readeck-epub`, `.superpowers/sdd/`, artefacts spec et plan.

Exécution subagent-driven (skill `superpowers:subagent-driven-development`), implémenteurs Sonnet, relecteurs Opus.
Briefs, rapports, paquets de relecture : `.superpowers/sdd/2026-12-19-readeck-epub-plan/` (ignoré par git), avec
`reviewer-instructions.md` (gabarit du relecteur de tâche) et `constraints.md` (contraintes globales) réutilisés à
chaque relecture. Brief d'une tâche : `bash <skill>/scripts/task-brief <plan> N` ; paquet :
`bash <skill>/scripts/review-package <plan> BASE HEAD` (skill dans
`~/.claude/plugins/cache/claude-plugins-official/superpowers/7.0.2/skills/subagent-driven-development`). Les
implémenteurs ne stagent que leurs fichiers ; je commite `state.md` et le plan moi-même avant chaque envoi.

Avancement :
- [x] Tâche 1, déplacement vers `internal/lib/articlebook` : e2ed2c0..7bc1ee6, relecture propre (2026-12-19).
- [x] Tâche 2, en-tête étoffé : 5529c75..d700f8d, relecture propre (2026-12-19).
- [x] Tâche 3, réencodage : a0a9c4e..d16f23a, deux corrections, re-relecture propre (2026-12-19).
- [x] Tâche 4, Readeck : e34f3f3..6b823a8, une correction (garde `/bm/` contournable par `..`), re-relecture propre (2026-12-19).
- [x] Tâche 5, essai réel sur la stack locale (2026-12-19, tête 6b823a8) : PNG de l'issue 3 116 684 o → JPEG
  485 855 o 1500×1560 (`img-1.jpg`), SVG gardé, titre, description, « By Ada Lovelace », « About 5 minutes read »
  (Readeck omet `reading_time` sous une minute : en-tête sans durée), journal `image reencoded` avec `src` ;
  article Miniflux toujours avec `sky.png`. Non vérifié : affichage sur X4 Pro et Kobo (issue `à tester`).

Mineurs reportés (à montrer à la relecture finale) :
- Tâche 1 : helpers de test `unzip`/`keys` dupliqués entre `miniflux` et `articlebook` (tolérable).
- Tâche 3 : réencodage insensible au contexte (ajouté au « Plus tard » de la spec).
- Tâche 3 : `shorten` coupe `src` à l'octet 64, peut trancher un caractère UTF-8 (cosmétique, le journal l'échappe).
- Tâche 3 : `src` loggué sans `Redacted()` ; accepté, une URL d'image d'article avec `user:pass@` est exotique et
  déjà publique dans l'article.
- Tâche 4 : sous-chemin Readeck et 404 non traduit, ajoutés au « Plus tard » de la spec. SVG : Miniflux le refuse toujours
  en pratique (`http.DetectContentType` ne donne jamais `image/svg+xml`).

Rulings :
- Une seule PR pour tout le plan (les tâches ne sont pas des phases livrables séparément) — coût si faux : PR plus
  grosse à relire.
- Tâche 3 : images de test photographiques synthétiques avec préconditions de taille vérifiées (le bruit pur ne
  passe pas sous 2 Mo en JPEG).
- Mineurs des relectures 1 et 2 confiés à la tâche suivante (journal `url`, commentaire du gabarit, `unzip`,
  auteurs vides) : faits.

## Decisions

- Gabriel, 2026-12-19 : clore reader-xteink#60 une fois les tests (X4 Pro) faits.
- Gabriel, 2026-12-19 : « tu mettras en prod aussi une fois mergé ». Donné avant tout `/clear` éventuel : une
  session reprise redemande en une ligne avant de déployer.

- Gabriel, 2026-12-19 : corriger dans reader-hub, pas dans le firmware ; reader-hub génère l'EPUB Readeck avec le
  générateur de Miniflux (confirmé après mon constat qu'un post-traitement du zip Readeck serait plus court),
  déplacé dans `internal/lib/articlebook` (son choix de nom), interface commune `Article` ; temps de lecture
  gardé, langue indifférente (anglais) ; limites d'images par source (Miniflux garde les siennes, Readeck sans
  plafond ni budget, garde-fou 16 Mo) ; BookOrbit exclu ; spec et plan approuvés, exécution par sous-agents.
- Mes choix, écrits dans la spec : images Readeck = tout chemin `/bm/` téléchargé depuis l'URL configurée, quel que
  soit l'hôte ; seuil 256 Ko / opaque / q90 / ≤ moitié ; garde 40 Mpx ; ID `urn:reader-hub:readeck:<id>` ; date =
  `published` si connue.
- Merge : `CLAUDE.md` autorise la session principale à merger ses PR après relecture indépendante, CI verte et
  essai réel concluant.

## En cours

- Rien.

## Diagnostic (fait, 2026-12-19)

- EPUB de l'issue : `dev/stack/.cache/issue60.epub` (ignoré par git). Image lente 1500×1560 RGBA, 3,1 Mo, opaque,
  photographique ; JPEG q90 485 Ko. La X4 Pro décode un PNG en entier (~9,4 Mo RGBA), un JPEG directement à 1/2,
  1/4, 1/8 ; elle choisit le décodeur par l'extension (`.jpg`).
- `FileTag` Readeck vide : seuls les nouveaux articles sont concernés. Positions vers Readeck en pourcentage seul.
- Stack locale (Readeck 0.23.6) : `/api/bookmarks/{id}/article` donne le HTML, images `/bm/…/_resources/…` sur
  l'hôte de la requête, accessibles sans jeton ; l'export Readeck ajoute description, « By », temps de lecture.

## Plus tard

- EPUB Readeck (relecture finale) : surlignages et notes (`<rd-annotation>` → `<mark>` + notes), note du signet,
  image principale des signets photo/vidéo, que l'export Readeck montrait ; quasi absents à la première détection,
  seul moment où le fichier est téléchargé.
- Mémoire du réencodage : un PNG 16 bits de 40 Mpx sous 16 Mo se décode en ~320 Mo (non mesuré).
- Doublons : limite 16 Mo nommée `maxImageBytes`/`maxFetchBytes` ; structure des métadonnées Readeck redéclarée
  entre `Item` et `File`.

- EPUB déposés sur la SD hors reader-hub : pré-décodage firmware ou décodage interruptible (reader-xteink).
- WebP, BookOrbit. Voir aussi le « Plus tard » de la spec.

## Coordination

- Session « Issue 62 » (reader-xteink) : ne touche pas reader-hub. Le worktree reader-xteink `../reader-xteink-60`
  (branche `fix/60-slow-image-render`, sans commit) n'a servi qu'au diagnostic : à supprimer.

## Pour l'utilisateur, non lu

- PR #123 mergée après relecture finale propre. Reportés au « Plus tard » : surlignages, notes et image principale
  des signets que l'export Readeck montrait ; mémoire du réencodage d'un PNG 16 bits. Merge de nixos-config #109
  refusé par l'auto-mode : à valider.
- Reporté du sujet précédent : `docs/plans/ecosystem.md` (« Ce qui tourne ») indique encore reader-hub `819dd1e`
  en prod, à mettre à jour (37ce901, nixos-config #108) ; la branche `docs/ecosystem-is-vision` le réécrit
  peut-être déjà.
