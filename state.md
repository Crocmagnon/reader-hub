# Traduction de l'UI web (issue #120)

Plan : `docs/plans/2026-12-19-i18n-plan.md` (ses cases) · spec : `docs/plans/2026-12-19-i18n-design.md`
· ADR : `docs/decisions/2026-12-19-i18n-x-text.md`.
Branche `feat/i18n`, worktree `../reader-hub-i18n`. PR : ouverte en brouillon par l'implémenteur de
la tâche 1. Artefacts : spec https://claude.ai/artifact/1zqhZKqeDjktSBhNuNJ1ZX, plan
https://claude.ai/artifact/LMjf1GVNgusS5TbM3NJYHy.
Espace SDD (briefs, rapports, paquets de relecture, ignoré par git) :
`.superpowers/sdd/2026-12-19-i18n-plan/`.

Exécution subagent-driven (choix de Gabriel, 19/12) : implémenteurs Sonnet, relecteurs par tâche,
relecture finale Opus, une seule PR.

- [ ] Tâche 1 : catalogues et choix de la langue
- [ ] Tâche 2 : rendu par langue et layout
- [ ] Tâche 3 : pages collections, groupes, ordre
- [ ] Tâche 4 : pages configuration, appareils, import
- [ ] Tâche 5 : README et captures anglaises (test réel sur la stack locale)
- [ ] Relecture finale de la branche, CI verte, fusion

**Next step** : attendre l'implémenteur de la tâche 1, puis sa relecture.

**Decisions** (Gabriel, 19/12) : anglais par défaut ; `Accept-Language` seulement, pas de
sélecteur ; `x/text/language` + catalogue maison ; README et captures en anglais ; rien de plus
pour les variantes régionales (fr-CA, en-GB) ; fuseaux horaires reportés à l'issue #121.
Pré-vol : plan corrigé (test de `percent` : 0.29 donne 29 ; `stepNames` vérifié à la tâche 4, pas 3).

**Blocked** : rien.

## En cours

- Implémenteur Sonnet de la tâche 1 (base 5e2f93f), rapport attendu dans
  `.superpowers/sdd/2026-12-19-i18n-plan/task-1-report.md` ; il ouvre la PR brouillon. À son retour :
  paquet de relecture (`scripts/review-package` base 5e2f93f) et relecteur de tâche. Relance :
  `ListAgents` ; s'il n'est plus listé et n'a rien rapporté, relancer la tâche 1 depuis 5e2f93f.

## Pour l'utilisateur, non lu

- Issue #121 ouverte pour les fuseaux horaires.
- Sujet précédent (README, PR #119) : le worktree `../reader-hub-readme` reste à retirer ; le clone
  principal garde un `dev/stack/run/` d'une ancienne session (`down.sh` avant `up.sh`).
