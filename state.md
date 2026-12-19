# Traduction de l'UI web (issue #120)

Plan : `docs/plans/2026-12-19-i18n-plan.md` (ses cases) · spec : `docs/plans/2026-12-19-i18n-design.md`
· ADR : `docs/decisions/2026-12-19-i18n-x-text.md`.
Branche `feat/i18n`, worktree `../reader-hub-i18n`. PR brouillon :
https://github.com/Crocmagnon/reader-hub/pull/122. Artefacts : spec
https://claude.ai/artifact/1zqhZKqeDjktSBhNuNJ1ZX, plan https://claude.ai/artifact/LMjf1GVNgusS5TbM3NJYHy
(à republier avec md2page `--depuis` si Gabriel doit relire les amendements, sinon à proposer à la
suppression une fois la PR fusionnée).
Espace SDD (briefs, rapports, paquets de relecture, ignoré par git) :
`.superpowers/sdd/2026-12-19-i18n-plan/` (briefs des tâches 1 à 5 déjà extraits).

Exécution subagent-driven (choix de Gabriel, 19/12) : implémenteurs Sonnet, relecteur Opus par
tâche, re-relectures ciblées Sonnet, relecture finale Opus de toute la branche, une seule PR. Chaque
implémenteur reçoit : le chemin de son brief, les interfaces des tâches précédentes, « ne touche ni
state.md ni docs/, pas de `git commit -a` », correctifs en commits séparés, cocher sa tâche dans le
corps de la PR, vendorHash de flake.nix à refaire si go.mod change.

- [x] Tâche 1 : catalogues et choix de la langue (19/12, 2d61630..f589a58, relecture OK)
- [x] Tâche 2 : rendu par langue et layout (19/12, f4ccabe + mineurs dans 1cc5f28, relecture OK)
- [x] Tâche 3 : pages collections, groupes, ordre (19/12, 1cc5f28..ace337f, relecture OK)
- [ ] Tâche 4 : pages configuration, appareils, import (2ca17e6, relecture OK sur 2ca17e6 ; deux
  mineurs corrigés dans 617d7b7, re-relecture en cours)
- [ ] Tâche 5 : README et captures anglaises (test réel sur la stack locale)
- [ ] Relecture finale de la branche (Opus, skill `relecture`, verdict avec SHA), CI verte, PR prête,
  fusion selon `CLAUDE.md` (squash, `--match-head-commit`)

**Next step** : récupérer la re-relecture ciblée de 617d7b7 ; si OK, cocher la tâche 4 et lancer la
tâche 5.

**Decisions** (Gabriel, 19/12) : anglais par défaut ; `Accept-Language` seulement, pas de
sélecteur ; `x/text/language` + catalogue maison, pas go-i18n ; README et captures en anglais ;
rien de plus pour les variantes régionales (fr-CA, en-GB : possible plus tard, avec repli vers la
langue parente) ; fuseaux horaires reportés à l'issue #121 ; exécution subagent-driven.
Prises sans Gabriel : pluriels gérés par `golang.org/x/text/feature/plural` (formes one/other
seulement, même module) au lieu d'éviter les textes à compteur, car le français en avait déjà
(« 1 document » / « 2 documents ») ; spec et ADR amendés (ace337f). Pré-vol : plan corrigé (test de
`percent` : 0.29 donne 29 ; `stepNames` vérifié à la tâche 4). La règle de fusion du `CLAUDE.md` du
dépôt autorise la session principale à fusionner sa PR (relecture indépendante sur la tête, CI verte,
test réel concluant) : ce n'est pas une approbation à redemander.

**Blocked** : rien.

## En cours

- Re-relecteur Sonnet « Re-review task 4 fixes » de 617d7b7 (lib dans import.go, catalogues triés).
  S'il n'est plus listé sans rapport : relancer avec `git show 617d7b7` et ces deux objectifs.
- Tâche 5 : avant de démarrer la stack locale (ports fixes), vérifier `ListAgents` qu'aucune autre
  session ne l'utilise. Le `dev/stack/run/` resté dans le clone principal a disparu depuis.

**Différé à la relecture finale** : étape absente de `stepNames` affiche « : failed. » (déjà le cas
avant) ; l'e2e force `Accept-Language: fr`, aucun parcours e2e en anglais ; arguments passés à une valeur sans verbe donnent `%!(EXTRA …)`
(i18n.go, `t`) ; mise en minuscules après un préfixe (`statusText`, `lowerFirst`) fausse pour
l'allemand (noté dans « Later » de la spec) ; clés `.one` exigées même pour une langue sans forme one.

## Pour l'utilisateur, non lu

(vide : tout a été relayé le 19/12 après le `/clear`)
