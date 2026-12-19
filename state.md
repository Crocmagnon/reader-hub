# Traduction de l'UI web (issue #120)

Plan : `docs/plans/2026-12-19-i18n-plan.md` (ses cases) · spec : `docs/plans/2026-12-19-i18n-design.md`
· ADR : `docs/decisions/2026-12-19-i18n-x-text.md`.
Branche `feat/i18n`, worktree `../reader-hub-i18n`. PR brouillon : https://github.com/Crocmagnon/reader-hub/pull/122. Artefacts : spec https://claude.ai/artifact/1zqhZKqeDjktSBhNuNJ1ZX, plan
https://claude.ai/artifact/LMjf1GVNgusS5TbM3NJYHy.
Espace SDD (briefs, rapports, paquets de relecture, ignoré par git) :
`.superpowers/sdd/2026-12-19-i18n-plan/`.

Exécution subagent-driven (choix de Gabriel, 19/12) : implémenteurs Sonnet, relecteurs par tâche,
relecture finale Opus, une seule PR.

- [x] Tâche 1 : catalogues et choix de la langue (19/12, 2d61630..f589a58, relecture OK)
- [x] Tâche 2 : rendu par langue et layout (19/12, f4ccabe, relecture OK)
- [ ] Tâche 3 : pages collections, groupes, ordre
- [ ] Tâche 4 : pages configuration, appareils, import
- [ ] Tâche 5 : README et captures anglaises (test réel sur la stack locale)
- [ ] Relecture finale de la branche, CI verte, fusion

**Next step** : attendre la re-relecture de la tâche 3, puis tâche 4.

**Decisions** (Gabriel, 19/12) : anglais par défaut ; `Accept-Language` seulement, pas de
sélecteur ; `x/text/language` + catalogue maison ; README et captures en anglais ; rien de plus
pour les variantes régionales (fr-CA, en-GB) ; fuseaux horaires reportés à l'issue #121.
Pendant l'exécution (décision prise sans Gabriel, à lui signaler) : pluriels gérés par
`golang.org/x/text/feature/plural` (formes one/other seulement) au lieu d'éviter les textes à
compteur, car le français en avait déjà ; spec et ADR amendés.
Pré-vol : plan corrigé (test de `percent` : 0.29 donne 29 ; `stepNames` vérifié à la tâche 4, pas 3).

**Blocked** : rien.

## En cours

- Re-relecture Sonnet du tour de correctifs 1 de la tâche 3 (ae9691e..ace337f : spec et ADR
  amendés pour les pluriels, commentaire neutre, clé `documents.labels`). Si OK : cocher la tâche 3
  et lancer la tâche 4 (brief extrait). Relance : paquet
  `.superpowers/sdd/2026-12-19-i18n-plan/review-ae9691e..ace337f.diff`.

**Différé à la relecture finale** : arguments passés à une valeur sans verbe donnent `%!(EXTRA …)`
(i18n.go:37). Si go.mod change encore, refaire le vendorHash de flake.nix.

## Pour l'utilisateur, non lu

- Issue #121 ouverte pour les fuseaux horaires.
- Pluriels : décision prise sans toi (voir Decisions), l'ADR est amendé.
- Sujet précédent (README, PR #119) : le worktree `../reader-hub-readme` reste à retirer ; le clone
  principal garde un `dev/stack/run/` d'une ancienne session (`down.sh` avant `up.sh`).
