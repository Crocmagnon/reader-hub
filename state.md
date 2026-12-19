# Traduction de l'UI web (issue #120)

Terminé. PR #122 fusionnée le 19/12 (e0dc037), issue #120 fermée. Plan
`docs/plans/2026-12-19-i18n-plan.md` (cases cochées), spec `docs/plans/2026-12-19-i18n-design.md`, ADR
`docs/decisions/2026-12-19-i18n-x-text.md`.

- [x] Ménage (19/12) : worktree `../reader-hub-i18n` retiré, artefacts spec et plan supprimés.
- [x] Prod (19/12, 10 h 11) : nixos-config #108 (7c898a0) épingle reader-hub 37ce901, déployé par
  `mise run srv-1`. Vérifié : service actif sur le nouveau binaire, page 404 de l'UI en français avec
  `Accept-Language: fr`, en anglais avec `en`. Pas de migration de base.

**Next step** : aucun, sujet clos.

**Points différés** (jugés non bloquants par la relecture finale) : la vérification des verbes ne
reconnaît ni un `%` isolé ni `%[1]s` ; `%!(EXTRA …)` si `t` reçoit des arguments sur une valeur sans
verbe ; mise en minuscules après un préfixe (`lowerFirst`) fausse pour l'allemand ; clés `.one`
exigées pour toute langue ; pas de parcours e2e en anglais.

## Pour l'utilisateur, non lu

- `docs/plans/ecosystem.md` (« Ce qui tourne ») indique encore reader-hub `819dd1e` en prod : à
  mettre à jour (37ce901, nixos-config #108) ; une branche `docs/ecosystem-is-vision` le réécrit
  peut-être déjà.
