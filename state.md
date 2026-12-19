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
- [ ] Tâche 4 : pages configuration, appareils, import (2ca17e6, relecture en cours)
- [ ] Tâche 5 : README et captures anglaises (test réel sur la stack locale)
- [ ] Relecture finale de la branche (Opus, skill `relecture`, verdict avec SHA), CI verte, PR prête,
  fusion selon `CLAUDE.md` (squash, `--match-head-commit`)

**Next step** : récupérer la relecture de la tâche 4 ; correctifs (reprendre son implémenteur,
re-relecture ciblée) ou cocher la tâche 4 et lancer la tâche 5.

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

- Relecteur Opus de la tâche 4 (diff e0f4592..2ca17e6), lancé avant le `/clear`. Il survit :
  `ListAgents` le liste (description « Review Task 4 (spec + quality) ») ; son rapport final peut
  n'être que dans son transcript sous
  `~/.claude/projects/-home-gaugendre-Projects-github-com-Crocmagnon-reader-hub/<session>/subagents/`.
  S'il n'est plus listé et n'a rien rapporté : relancer une relecture Opus avec le brief
  `task-4-brief.md`, le rapport `task-4-report.md` et le paquet
  `.superpowers/sdd/2026-12-19-i18n-plan/review-e0f4592..2ca17e6.diff`, risques nommés : catalogues
  retriés sans valeur perdue, français inchangé hors entités, `stepNames` dans
  `TestCatalog_KeysUsed`, plus de français dans l'adaptateur web.
  L'implémenteur de la tâche 4 (« Implement Task 4: config/devices/import ») est réutilisable par
  `SendMessage` pour les correctifs. Il a signalé : test e2e `cmd/reader-hub/webui_e2e_test.go`
  envoie maintenant `Accept-Language: fr` ; catalogues retriés ; une phrase coupée autour de `<code>` ;
  la pastille « OK » reste littérale.
- Tâche 5 : avant de démarrer la stack locale (ports fixes), vérifier `ListAgents` qu'aucune autre
  session ne l'utilise. Le `dev/stack/run/` resté dans le clone principal a disparu depuis.

**Différé à la relecture finale** : arguments passés à une valeur sans verbe donnent `%!(EXTRA …)`
(i18n.go, `t`) ; mise en minuscules après un préfixe (`statusText`, `lowerFirst`) fausse pour
l'allemand (noté dans « Later » de la spec) ; clés `.one` exigées même pour une langue sans forme one.

## Pour l'utilisateur, non lu

- Avancement : tâches 1 à 3 faites et relues, tâche 4 en relecture, puis tâche 5 et relecture finale.
- Issue #121 ouverte pour les fuseaux horaires.
- Pluriels : décision prise sans toi (voir Decisions), spec et ADR amendés ; si tu préfères éviter
  les pluriels, il faudrait reformuler des textes français existants.
- Sujet précédent (README, PR #119) : le worktree `../reader-hub-readme` reste à retirer.
