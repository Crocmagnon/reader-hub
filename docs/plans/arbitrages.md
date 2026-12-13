# Arbitrages pris à la place de Gabriel

Décisions prises par Claude sans attendre Gabriel, pour sa relecture. Chaque ligne : la décision, la
raison, et ce que ça coûte si elle est fausse. Les nouvelles vont à la fin de « À lire ». Une fois lues
par Gabriel, les entrées quittent « À lire » et se résument dans « Déjà lu ». État transverse :
[`ecosystem.md`](ecosystem.md).

## Déjà lu (jusqu'au 2/12/2026)

En bref, ce que Gabriel a relu et accepté (décisions de Claude, et quelques consignes de Gabriel
rappelées au passage). Les défauts encore ouverts sont suivis dans [`ecosystem.md`](ecosystem.md).

- **Client Kobo** : effet net des gestes comparé à chaque déclencheur (pas d'interception un par un),
  positions envoyées `approximate`, fichiers à plat dans `/mnt/onboard/.reader-hub/`, bibliothèques
  reader-hub en dossiers virtuels, documents non téléchargés masqués, découpage domaine / adaptateurs
  gardé malgré la relecture finale ; étiquettes `.` / `..` renommées.
- **Pile locale** dans `reader-hub/dev/stack`, versions épinglées ; poll toutes les 2 s par la pile
  plutôt qu'un réglage serveur ; vrais articles Readeck jamais commités (contenu de tiers).
- **Miniflux** : garde-fou de suppression limité aux non lus / en cours, date d'ajout = `created_at`,
  `public_url` pour les images, catégorie = label, premier import des seuls non lus.
- **UI web** : OIDC (go-oidc + oauth2), tailnet seulement, frontend embarqué (htmx 4.0.2, pages
  utilisables sans JS), collections de la config validées à l'import seulement, identifiant `new` à
  réserver plus tard.
- **BookOrbit** : entrée flake dédiée, PostgreSQL local, « reading » avant une progression, plafond à
  97 %, EPUB principal, calibre-web éteint ; section « Sources » avec une petite écriture par poll.
- **Groupes et statuts** : tris sans accents (sauf par titre), validations des collections et des
  groupes séparées, numéro de série en texte (« 2.10 » = « 2.1 »), « Aléatoire » en clé principale
  seulement.
- **Client X4** : budget de 60 s pour la synchro de veille, racines ISRG embarquées, livre en cours
  protégé à la veille, groupes en dossiers, état corrompu mis de côté et départ à vide, attente SNTP
  jusqu'à 5 s, appui perdu au réveil pendant la synchro de veille, « Marquer lu » seulement depuis
  l'écran de fin, pas de raccourci à l'ouverture.
- **OTA** : pas de seuil de batterie, cache firmware hors restic, endpoints ouverts à tout jeton de
  liseuse, pas de repli sur une version plus ancienne, simplifications reader-hub laissées, fenêtre de
  faux retour arrière laissée ; outil TLS de test en RSA seule.
- **Exécution** : petits correctifs vérifiés au diff plutôt qu'en nouvelle relecture (dont reader-kobo
  #27, #28 et reader-xteink #17), fusions nixos-config sans attendre la GitHub Action quand le build
  local passe, fusions d'upstream de reader-xteink en avance rapide. Écart reconnu : l'essai réel
  « Ajouter à Readeck » sauté au déploiement du menu des liens.
- **Rangement du 2/12** : suivi du home remplacé par `ecosystem.md` et ce fichier, journal pas à pas
  non repris.

## À lire

- **Fusion du firmware X4 avant l'arrivée de l'appareil** (consigne de Gabriel, 3/12) : une PR
  firmware reader-xteink se fusionne après revue indépendante et essais automatiques concluants au
  simulateur ou à l'émulateur, tant que la X4 Pro n'est pas arrivée. Pourquoi : ne pas bloquer le
  chantier Wi-Fi/synchro sur un appareil absent. Coût si c'est faux : un défaut propre au matériel
  (heap réel, Wi-Fi, tactile) n'apparaît qu'à l'arrivée de la X4 Pro, avec plusieurs PR à reprendre.
  reader-kobo garde l'essai sur la vraie liseuse avant fusion. **Caduque depuis le 9/12** : la X4
  Pro est arrivée et les PR de firmware attendent de nouveau l'essai de Gabriel sur l'appareil
  (`reader-xteink/docs/reader-xteink/AGENTS.md`). Le code des PR #37 à #40, fusionnées sous cette règle,
  tourne sur la X4 Pro et a été en partie essayé les 9 et 11/12 ; ce qui ne l'a pas été est listé à
  la suite 1 de `ecosystem.md`.
