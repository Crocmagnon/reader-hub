# EPUB Readeck généré par reader-hub, images allégées (reader-xteink issue 60)

Origine : [reader-xteink#60](https://github.com/Crocmagnon/reader-xteink/issues/60), « image display is sometimes
slow ». Worktree `../reader-hub-readeck-epub`, branche `readeck-epub`, PR brouillon
[#123](https://github.com/Crocmagnon/reader-hub/pull/123). Spec `docs/plans/2026-12-19-readeck-epub-design.md`
(artefact https://claude.ai/artifact/MmWK45u6ddThTaFGT3rf9R), plan `docs/plans/2026-12-19-readeck-epub-plan.md`
(ses cases ; artefact https://claude.ai/artifact/V73xDU3zt5NMryk7WYQREX).

## Next step

Tâche 3 (réencodage PNG → JPEG), correction 1/5 : attendre l'implémenteur repris (voir « En cours »), puis
re-relecture ciblée, puis cocher la tâche 3 dans le plan et lancer la tâche 4 (Readeck construit son EPUB), puis la
tâche 5 (essai réel sur la stack locale), puis relecture finale de toute la branche (`references/final-review.md`
du skill subagent-driven-development), CI verte, merge selon `CLAUDE.md`, issue `à tester` pour la X4 Pro.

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
- [ ] Tâche 3, réencodage : a0a9c4e (BASE 1402a4a), relecture « Needs fixes », correction 1/5 en cours.
- [ ] Tâche 4, Readeck. Vérifier que son fetcher lit au plus 16 Mo bruts (⚠️ de la relecture 3).
- [ ] Tâche 5, essai réel.

Mineurs reportés (à montrer à la relecture finale) :
- Tâche 1 : helpers de test `unzip`/`keys` dupliqués entre `miniflux` et `articlebook` (tolérable).
- Tâche 3 : réencodage insensible au contexte (ajouté au « Plus tard » de la spec).

Rulings :
- Une seule PR pour tout le plan (les tâches ne sont pas des phases livrables séparément) — coût si faux : PR plus
  grosse à relire.
- Tâche 3 : images de test photographiques synthétiques avec préconditions de taille vérifiées (le bruit pur ne
  passe pas sous 2 Mo en JPEG).
- Mineurs des relectures 1 et 2 confiés à la tâche suivante (journal `url`, commentaire du gabarit, `unzip`,
  auteurs vides) : faits.

## Decisions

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

- Implémenteur de la tâche 3 (Sonnet, agent `a2211037d5cf7aeaf`), repris pour la correction 1/5 : rendre
  `TestReencode_HugeDimensionsNotDecoded` capable d'échouer sans le garde 40 Mpx (IDAT valide + mesure d'allocation,
  ou fonction de vérification testée directement), renvoyer les dimensions depuis `reencode` (supprimer le
  redécodage et l'import `image/jpeg` dans `Build`), ajouter `url` au journal « image reencoded ». Il ajoute un
  rapport de correction à `task-3-report.md`. À son retour : vérifier que le rapport contient tests, commande,
  sortie ; `review-package` a0a9c4e..HEAD ; re-relecture ciblée Opus avec `re-review-prompt.md` du skill, la liste
  des trois constats, le brief, le rapport et le paquet. S'il n'est plus listé (`ListAgents`) sans avoir rendu,
  relancer un implémenteur neuf avec le brief `task-3-brief.md`, le rapport et ces constats.

## Diagnostic (fait, 2026-12-19)

- EPUB de l'issue : `dev/stack/.cache/issue60.epub` (ignoré par git). Image lente 1500×1560 RGBA, 3,1 Mo, opaque,
  photographique ; JPEG q90 485 Ko. La X4 Pro décode un PNG en entier (~9,4 Mo RGBA), un JPEG directement à 1/2,
  1/4, 1/8 ; elle choisit le décodeur par l'extension (`.jpg`).
- `FileTag` Readeck vide : seuls les nouveaux articles sont concernés. Positions vers Readeck en pourcentage seul.
- Stack locale (Readeck 0.23.6) : `/api/bookmarks/{id}/article` donne le HTML, images `/bm/…/_resources/…` sur
  l'hôte de la requête, accessibles sans jeton ; l'export Readeck ajoute description, « By », temps de lecture.

## Plus tard

- EPUB déposés sur la SD hors reader-hub : pré-décodage firmware ou décodage interruptible (reader-xteink).
- WebP, BookOrbit. Voir aussi le « Plus tard » de la spec.

## Coordination

- Session « Issue 62 » (reader-xteink) : ne touche pas reader-hub. Le worktree reader-xteink `../reader-xteink-60`
  (branche `fix/60-slow-image-render`, sans commit) n'a servi qu'au diagnostic : à supprimer.

## Pour l'utilisateur, non lu

- Dernière réponse : la relecture de la tâche 3 a trouvé que le test du garde-fou 40 Mpx passait même sans le
  garde ; correction renvoyée à l'implémenteur, avec deux retouches mineures ; le réencodage insensible au délai
  est noté dans le « Plus tard » de la spec.
- Reporté du sujet précédent : `docs/plans/ecosystem.md` (« Ce qui tourne ») indique encore reader-hub `819dd1e`
  en prod, à mettre à jour (37ce901, nixos-config #108) ; la branche `docs/ecosystem-is-vision` le réécrit
  peut-être déjà.
