# Traduction de l'UI web (issue #120)

Plan : `docs/plans/2026-12-19-i18n-plan.md` (ses cases) · spec : `docs/plans/2026-12-19-i18n-design.md`
· ADR : `docs/decisions/2026-12-19-i18n-x-text.md`.
Branche `feat/i18n`, worktree `../reader-hub-i18n`.

**Next step** : Gabriel relit la spec et le plan (artefacts), choisit le mode d'exécution
(je recommande subagent-driven), puis tâche 1 (catalogues et choix de la langue).

**Decisions** (Gabriel, 19/12) : anglais par défaut ; langue tirée d'`Accept-Language` seulement,
pas de sélecteur ; `golang.org/x/text/language` + catalogue maison, pas go-i18n ; captures du
README refaites en anglais et README qui documente la traduction.

**Blocked** : rien.

## Pour l'utilisateur, non lu

- Spec à relire : https://claude.ai/artifact/1zqhZKqeDjktSBhNuNJ1ZX ; plan à relire :
  https://claude.ai/artifact/LMjf1GVNgusS5TbM3NJYHy. Puis choisir le mode d'exécution.
- Sujet précédent (README, PR #119) : le worktree `../reader-hub-readme` reste à retirer ; le clone
  principal garde un `dev/stack/run/` d'une ancienne session (`down.sh` avant `up.sh`).
