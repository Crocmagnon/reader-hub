# Écosystème reader-hub : état et suivi

Suivi transverse de reader-hub, reader-kobo, reader-xteink et BookOrbit. État au 4 décembre 2026.
Les décisions prises à la place de Gabriel sont dans [`arbitrages.md`](arbitrages.md). La conception
de chaque morceau reste dans les specs et plans de chaque dépôt (`docs/superpowers/`), référencés
ci-dessous sans être recopiés.

## Dépôts

| Dépôt | Rôle | Conception |
|---|---|---|
| `Crocmagnon/reader-hub` | serveur Go : sources → collections → liseuses, UI web | `docs/superpowers/specs/2026-11-28-reader-hub-design.md` et les specs/plans listés dans `CLAUDE.md` |
| `Crocmagnon/reader-kobo` | client Kobo, fork de Plato (thataboy) | `docs/superpowers/specs/2026-11-29-reader-kobo-design.md`, `…/2026-12-01-sync-wifi-battery-design.md`, `docs/roadmap.md` |
| `Crocmagnon/reader-xteink` | client Xteink X4 Pro, fork de CrossPoint Reader | `docs/reader-xteink/AGENTS.md` (règles du fork), `docs/superpowers/specs/2026-11-30-vision-and-dev-env-design.md`, `…/2026-12-01-reader-hub-client-design.md`, `…/2026-12-01-ota-via-reader-hub-design.md`, `docs/reader-xteink/benchmarks.md` |
| `Crocmagnon/nixos-config` | déploiement srv-1 | `hosts/srv-1/services/reader-hub.nix` (dont la procédure de retour arrière), `bookorbit.nix` |

Clones sous `~/Projects/github.com/Crocmagnon/`. srv-1 : `ssh srv-1`, shell distant fish (scripts bash
par `ssh srv-1 bash -s < script`).

## Ce qui tourne

### srv-1 (prod)

- **reader-hub `819dd1e`** (nixos-config #89, déployée le 4/12 à 23 h 24, vérifiée : « Sauf les
  séries » de reader-hub #109 ; l'auto-upgrade nocturne applique `main` de nixos-config, où
  reader-hub est épinglé par le `flake.lock` : fusionner reader-hub ne déploie rien), schéma SQLite
  v8 (sauvegarde d'avant la migration : `reader-hub.db.excluded-series`).
  - API des liseuses, publique : `https://reader-hub.srv-1-pub.augendre.info`. Caddy y sert un
    certificat **RSA** (`key_type rsa2048`, nixos-config #81) : la X4 Pro ne fait pas d'ECDSA SHA-384
    à un coût acceptable (mesures dans `reader-xteink/docs/reader-xteink/benchmarks.md`). Chaîne
    vérifiée le 2/12 : certificat émis le 2/12 à 14:45, YR1 → Root YR → ISRG Root X1, tout en
    sha256WithRSA.
  - UI web, tailnet seulement : `https://reader-hub.srv-1.augendre.info`, connexion OIDC par Authelia.
    Configuration (liseuses, sources), collections et groupes, ordre d'affichage (`/web/order`),
    import de livres Adobe, bouton « Interroger maintenant » de la page Configuration (reader-hub #99).
  - Sources : Readeck, Miniflux (`https://reader.augendre.info`, `miniflux.public_url` pour les
    images), BookOrbit (`127.0.0.1:8030`). Clé BookOrbit de reader-hub (agenix
    `reader-hub-bookorbit-gaugendre.age`) : propriétaire `gaugendre`, accès `write`, permissions
    `library_download` et `library_upload` (ajoutée pour l'import Adobe), sans expiration, toutes les
    bibliothèques.
  - Firmware des liseuses : `/api/v1/firmware/latest?board=` sert de pont vers les releases GitHub,
    avec une source par board (cache en `CacheDirectory`, hors restic) :
    - `x4pro` : reader-xteink, propose `xteink-2026.12.1` ;
    - `kobo` : reader-kobo, tags `kobo-*`, paquets jusqu'à 64 Mio. Propose `kobo-2026.12.3`
      (constaté le 4/12 à 11 h 10 par la session plato-upstream, après la fusion de reader-kobo #67 :
      même sha256 que la release).

    Vérifié le 3/12 à 20 h 25 avec le jeton `x4pro.token`, en lecture seule : `x4pro` propose
    `2026.12.1` (sha256 `c49e8131…`, en cache d'avant le déploiement, donc servi sans 503),
    l'image se télécharge (Range 206), et `kobo` répondait 404 (pas encore de release).
  - Import Adobe : `.acsm` / EPUB-PDF Adobe → libgourou → BookOrbit. Activation ByteBooks dans agenix
    et Bitwarden, copie de travail `/var/lib/private/reader-hub/adobe/`.
  - Sauvegardes de la base avant chaque migration : `/var/lib/private/reader-hub/reader-hub.db.*`
    (`slice1` … `slice-adobe`). `files/` pesait 713 Mo le 30/11.
  - Un poll sans changement écrit ~144 Ko (3 commits d'une page × amplification btrfs) : analysé,
    ≈1 % des écritures de srv-1, rien à faire sauf demande.
- **BookOrbit 3.9.0** : `https://bookorbit.srv-1.augendre.info` (tailnet, OIDC Authelia validé par
  Gabriel ; réglages OIDC en base, pas dans nix : création automatique de compte désactivée, liaison
  au compte local `gaugendre` activée ; `DISABLE_LOCAL_AUTH` casserait le setup). Entrée flake dédiée `nixpkgs-bookorbit` (`TODO(26.11)` pour la retirer), PostgreSQL 17
  local avec pgvector (la base OVH n'a pas pgvector), dump PostgreSQL avant restic. Bibliothèque
  « Livres » (81 livres importés de calibre-web, statuts compris ; titres Arsène Lupin nettoyés).
  « Go Web Programming » n'existe qu'en PDF (jamais sur les liseuses) ; « The Clean Coder » a une
  spine illisible (pourcentages selon la règle des articles).
- **calibre-web** : retiré, données supprimées (restent dans les anciens snapshots restic).

### Liseuses

- **Kobo Libra H₂O** (`libra-h2o`, device `ca4dcb034fd643c3`) : reader-kobo `2026.12.3` (confirmé par
  Gabriel le 4/12 au soir). `.adds/reader-kobo` (version précédente dans
  `.adds/reader-kobo.prev`), lanceur `.adds/reader-kobo-launch.sh`, NickelMenu `.adds/nm/reader-hub`
  (KOReader et ses lignes NickelMenu à côté), `Settings.toml` avec `[reader-hub]`, `libraries = []`,
  `selected-library = 0`. La bibliothèque « Reader hub » n'est jamais écrite dans `Settings.toml` :
  retirer `[reader-hub]` rend le Plato de thataboy (retour arrière côté liseuse).
- **Xteink X4 Pro** : pas encore reçue. Release `xteink-2026.12.1` publiée et vérifiée (prod la
  propose, même sha256, Range OK, `emu-ota` OK sur la vraie image). Liseuse « x4pro » enregistrée en
  prod (device `ea520bb920e18d1a`).
- **Kobo Libra Colour** : reçue par Gabriel ; phase 1 de reader-kobo validée sur l'appareil le 2/12
  (voir les suites).
  - reader-kobo `2026.12.3` (confirmé par Gabriel le 4/12 au soir) ; version précédente dans
    `.adds/reader-kobo.prev`, lanceur `.adds/reader-kobo-launch.sh`.
  - Gabriel y a validé les écrans de veille, de partage USB et d'extinction (#52) et les images
    Miniflux (#53).
  - `Settings.toml` a `ignore-document-css = true` : la liseuse ignore la mise en page fournie par
    le livre.

### Poste de Gabriel

- Stack locale `dev/stack` arrêtée le 2/12 (accord de Gabriel). Le clone principal de reader-hub est
  à `f915739` (3/12).
- Jetons, hors dépôts (dossiers 0700, fichiers 0600) :
  - `~/.config/reader-hub/x4pro.token` : jeton de prod de la X4 Pro, à mettre dans
    `/.reader-hub/config.json` de la carte SD ;
  - `~/.config/reader-hub/libra-colour.token` : jeton de prod de la Kobo Libra Colour ;
  - `~/.config/reader-hub/kobo-emu.token` : jeton de l'appareil `kobo-emu` (utilisateur `dev`) de la
    stack locale. **Caduc** : `down.sh` a supprimé `dev/stack/run/`, base comprise ; recréer un
    appareil (`stack.py`, `device-add`) au prochain `up.sh` ;
  - `~/.config/miniflux/token` : clé d'API Miniflux de Gabriel, accès complet (source du secret agenix
    `reader-hub-miniflux-gaugendre.age`).
- **Disparus du home** (ménage de Gabriel) : `~/reader-hub-kobo.token` (jeton de la Libra H₂O, qui
  l'a toujours dans son `Settings.toml`), `~/bookorbit-reader-hub.key`, `~/bookorbit-admin.txt`. Les
  services n'en dépendent pas (agenix a les copies utiles, l'admin BookOrbit passe par OIDC). Si une
  tâche en a besoin : nouveau jeton de liseuse depuis l'UI web ; nouvelle clé d'API dans BookOrbit
  avec les droits listés plus haut, sans quoi l'import Adobe casse.

## Permissions accordées par Gabriel

Valables pour la suite du travail sur l'écosystème :

- La session principale (jamais un sous-agent) fusionne les PR qu'elle a ouvertes dans reader-hub,
  reader-kobo et reader-xteink, sans demander, après relecture indépendante passée sur la tête et,
  sauf PR de doc ou de plans seule : reader-hub, CI verte et essai réel (stack locale ou prod) ;
  reader-kobo, essai sur la liseuse ; reader-xteink, CI verte et, pour le firmware ou l'outillage de
  l'appareil, essai de Gabriel sur la X4 Pro. Claude pousse de force sur ses propres branches
  (`--force-with-lease`).
- Déployer reader-hub et BookOrbit sur srv-1. nixos-config : toujours une PR, build local de srv-1,
  puis `gh pr merge N --repo Crocmagnon/nixos-config --squash --admin` sans attendre la GitHub Action
  (squash seulement), puis `mise run srv-1`. Fusionner avant 04:00 : l'auto-upgrade nocturne
  applique `main` de nixos-config (sans `--update-input`). Un sous-agent ne peut pas fusionner `--admin` (refus du classificateur) : c'est la
  session principale qui fusionne.
- `sudo` sans mot de passe sur srv-1, sans rien casser. Créer des jetons reader-hub et des clés d'API.
- agenix : créer de nouveaux secrets ou écraser ceux de reader-hub ; **jamais** lire ceux des autres
  services. Sans terminal, depuis `nixos-config/hosts/srv-1/age/` : `RULES=./agenix-rules.nix nix run --inputs-from ../../.. agenix -- -i
  ~/.config/agenix/identity.txt -e X.age < fichier`, puis vérifier la longueur (`-d … | wc -c`).
- Sauvegarde restic manuelle autorisée même si elle arrête Paperless. **Interdit** de toucher à
  Paperless (service, données, config).
- Specs : 1 à 3 tours de relecture indépendante.
- reader-xteink : les fusions d'upstream passent sur `main` en avance rapide (procédure dans
  `AGENTS.md`), puisque le dépôt n'autorise que le squash.
- reader-kobo : une fusion de thataboy/plato se fait en merge commit, jamais en squash, sinon la
  suivante reconflicte sur tous les commits.
- Noter chaque décision prise à sa place à la fin de « À lire » dans [`arbitrages.md`](arbitrages.md).

Pratique retenue (demande ponctuelle de Gabriel le 1/12, pas une règle confirmée) : un seul
déploiement reader-hub en prod à la fois ; avant de déployer, regarder les autres sessions
(`ListAgents`) et se coordonner.

## Décisions encore valables

- **UI web** : vrai client OIDC dans reader-hub (go-oidc + oauth2), tailnet seulement, pas
  d'appairage par code (jeton copié dans la liseuse). Frontend embarqué (html/template, htmx), chaque
  page marche sans JS.
- **BookOrbit** remplace calibre-web, sans OPDS. reader-hub envoie « reading » avant une progression,
  plafonne la progression à 97 % (BookOrbit marque « lu » à 98), prend l'EPUB comme fichier principal.
  Import KOSync : fait et **clos** (18 livres à 100 %, Auberge, 4 livres > 5 % ; le reste jamais).
- **Groupes** : le serveur calcule, la liseuse affiche (groupe = dossier, collections = sous-dossiers).
  Collections générées calculées à l'usage, une par valeur, par étiquette, auteur ou série, filtre en
  liste blanche ; une collection appartient à un seul groupe ; un groupe vide est masqué.
- **Statuts** en cases à cocher (aucune = invalide, défaut Non lus + En cours) ; tri aléatoire tiré à
  chaque synchro. **Ordre d'affichage** sur `/web/order`, suivi par les deux liseuses.
- **Liens** (Kobo) : menu QR code + « Ajouter à Readeck », dédoublonnage côté liseuse seulement.
- **Miniflux** : chaque changement est daté du début du listing (en-tête `Date`), pas de son
  `changed_at`.
- **reader-kobo** : rien à faire côté fork Plato ; lenteurs attribuées au cœur unique, rien à faire
  côté logiciel.
- **Fork de Plato** : suivre thataboy/plato ; hard fork seulement quand une fusion coûte plus d'un
  jour ou que la réécriture de la base Plato est programmée (étude reader-kobo #65).
- **Images des articles Miniflux** absentes sur la Kobo (3/12) : la cause était dans le moteur de
  mise en page de Plato, pas dans reader-hub. La liseuse ignore la mise en page fournie par le livre
  (`ignore-document-css`) : les images que reader-hub met les unes après les autres sont alors
  traitées comme des mots d'une même ligne. Le moteur supprimait l'espace entre deux images, ne
  trouvait plus où couper la ligne et abandonnait tout le paragraphe sans message. Corrigé dans
  reader-kobo #53 (`212cf52`), validé sur la Libra Colour. Gabriel a choisi de ne rien contourner
  côté reader-hub (Readeck met chaque image dans son propre paragraphe, ce qui masquait le bug).
- **X4 Pro** : écran reader-hub à côté de la bibliothèque locale ; synchro manuelle, et auto à la mise
  en veille si un Wi-Fi connu est à portée et que la dernière synchro a plus d'1 h (ou s'il reste des
  téléchargements 10 min après la dernière) ; nouvelle UI façon Bibliothèque CrossPoint.
  OTA sans câble, déclenché à la main depuis Réglages, reader-hub sert de pont vers GitHub, versions
  calendaires `2026.12.N`, SHA-256 + TLS sans signature (cosign abandonné : ~68 modules, +18 Mo ;
  peut revenir). Certificat RSA côté serveur.
- **Méthode** : SDD (implémenteur et relecteur par tâche, PR draft par tâche, correctifs de relecture
  en commits séparés, relecture finale par tranche), titres de PR Conventional Commits sur
  reader-xteink.

## Suites ouvertes

1. **Arrivée de la X4 Pro** (procédure dans `reader-xteink/docs/reader-xteink/AGENTS.md`) :
   `mise run backup-flash` puis `mise run flash`, `config.json` avec l'URL publique et le jeton
   `~/.config/reader-hub/x4pro.token`. Puis, dans l'ordre : HTTPS de prod (la chaîne RSA est vérifiée
   côté serveur, reste l'appareil), vrai Wi-Fi, heap pendant une synchro TLS (marge mince sur une
   grosse bibliothèque ; `PsramFirst` est global, lwIP peut allouer en PSRAM pendant ces fenêtres),
   consommation de la synchro à la mise en veille (problème upstream #2857).
   Aussi sur l'appareil : test du retour arrière OTA avec une image cassée, durée des tentatives Wi-Fi
   loin de chez soi (bornées à 60 s), heure « Synchronisé à » affichée en UTC au simulateur,
   position serveur non mappable laissée en attente (#32), Wi-Fi et synchro comme sur reader-kobo
   (suite 8 ; points « Not verified » du Handoff de reader-xteink `2026-12-02-sync-wifi.md`, assert du
   pilote Wi-Fi vu environ 1 fois sur 10 à l'émulateur).
2. **Kobo Libra Colour** : reader-kobo y tourne, menée par une autre session. reader-kobo #38 à #43
   fusionnées le 2/12 (dont l'étude de faisabilité #38 et la garde de veille des Kobo MediaTek, pas
   de mise en veille pendant la charge, #39) ; le niveau Wi-Fi (#40) est confirmé sur l'appareil ;
   l'essai couleur est fait et `dithered-kinds` est revenu aux valeurs d'origine (`reader-kobo/docs/plans/2026-12-02-libra-colour-feasibility.md`).
   Jeton de liseuse : `~/.config/reader-hub/libra-colour.token`. Reste : vérifier le Wi-Fi au réveil
   de veille ; proposer la garde de veille MediaTek en amont dans quelques semaines.
3. **reader-kobo** : **clos**. Chantier Wi-Fi/batterie du 1–2/12 (spec
   `2026-12-01-sync-wifi-battery-design.md`, PR #30 à #35) fusionné. Gestes de luminosité : **livrés** (reader-kobo #44 à
   #46, `2f25ac2`, 3/12), validés par Gabriel sur la Libra Colour ; non essayés sur la H₂O, à sa
   demande (même code, même écran, même type de lumière). Écrans de veille avec le logo reader-hub
   (#52) et images Miniflux (#53) : **livrés** le 3/12 (`212cf52`), validés sur la Libra Colour.
4. **À vérifier en prod ou sur appareil** (vu seulement sur la stack locale) : reader-hub ne reprend
   pas un désarchivage Readeck ni un « en cours » BookOrbit.
5. **Plus tard** (Gabriel) : reports de la spec (couvertures, descriptions, report d'état après une
   fusion BookOrbit, webhooks BookOrbit, filtres Miniflux) ; réglages par collection générée ;
   identifiant de collection `new` à réserver ; recherche X4 sur la série et les étiquettes (non
   stockées sur la liseuse).
   Mise à jour automatique de reader-kobo par reader-hub : **faite** le 4/12 (plan
   `docs/plans/2026-12-03-kobo-ota.md` de reader-kobo). Les deux Kobo sont passées de 2026.12.1 à
   2026.12.2 par le Wi-Fi. Désormais, une installation se fait par un tag `kobo-AAAA.M.N` sur
   `origin/main` de reader-kobo, puis « Mises à jour » dans le menu de la liseuse ; l'USB ne sert
   plus qu'à une première installation (README de reader-kobo).
6. **Ménage facultatif** : `/var/lib/bookorbit/migration-import` (~700 Ko), anciennes sauvegardes
   `reader-hub.db.*` sur srv-1, entrée `nixpkgs-bookorbit` à la sortie de 26.11.
7. **Retrait de crosspoint-sync** (KOSync, `hosts/srv-1/services/kosync.nix`) : **clos**.
   nixos-config #85 fusionnée (`841f766`) et déployée le 2/12, données supprimées sur srv-1 ; restic
   garde l'ancien contenu environ un mois.
8. **Prochaine tranche du client X4** (chantier d'harmonisation de la synchro sur le modèle de
   reader-kobo, mené dans une session dédiée) :
   - position serveur non mappable déclarée appliquée : **corrigé** (reader-xteink #32, `9f394b8`,
     3/12), vérifié au simulateur contre la stack locale (`readerhub-position`,
     `readerhub-position-in`), pas encore sur l'appareil ; postérieur à la release
     `xteink-2026.12.1`, donc absent de l'image OTA actuelle ;
   - Wi-Fi et synchro comme sur reader-kobo : **fait** au simulateur et à l'émulateur (reader-xteink
     #35 à #40, dernière fusion `61a649e`, 3/12). Reste : essai sur la X4 Pro et décisions à faire
     valider par Gabriel, listés dans la section Handoff de
     `reader-xteink/docs/superpowers/plans/2026-12-02-sync-wifi.md` (le journal SDD et ses arbitrages,
     hors git, sont partis avec le worktree `xteink-sync`, supprimé le 12/12). Absent lui aussi de
     l'image OTA actuelle.
9. **Taille de `files/`** sur srv-1 (713 Mo le 30/11) : à remesurer de temps en temps.
10. **Suites de reader-kobo** (reader-kobo et reader-xteink ont les issues désactivées) :
    - crash de la Libra Colour du 2/12 : à la prochaine occurrence, lire dans `info.log` les lignes
      `boot:` / `plato-supervisor:` et le dmesg du premier refus de veille ;
    - dictionnaire de Plato : la première recherche charge l'index entier (8,8 s pour le Wiktionnaire
      français, 4,8 s pour l'anglais, reader-kobo#71), accepté pour l'instant ; pistes : chargement en
      tâche de fond à l'ouverture du livre, index pré-trié, index compact ;
    - Wi-Fi de Plato plus lent que celui de Nickel : mesurer puis comparer.

## Points parqués

Défauts connus, aucun bloquant.

**reader-kobo** (même cause : le domaine prédit ce que Plato applique)
- Un instantané pris pendant l'envoi d'une synchro peut précéder l'application du plan : faux geste.
- Un document dont la nouvelle version n'est pas téléchargée manque aux instantanés : la lecture sur
  l'ancienne version n'est pas envoyée.
- Une position serveur d'un format autre que 1 serait adoptée sans être appliquée (le serveur n'émet
  que le format 1).
- Fenêtre de course de quelques centaines de ms à l'ouverture d'un document pendant l'application
  d'un plan.
- e2e : la vérification « pas d'erreur » de `mark_new_from_menu` peut lire une synchro précédente,
  `stop_emulator` avale `TimeoutError`, pause fixe à l'ouverture du menu ; scénario « téléchargement
  raté » à ajouter.
- Positions : pages faites seulement d'images, test du bloc séparateur, offsets des tests unitaires,
  `set_current_dir`.
- Correctif moteur « bloc sans largeur » proposé à thataboy : thataboy/plato#1.
- Moteur EPUB : un paragraphe que la coupure de lignes ne sait pas couper est abandonné sans rien
  écrire dans `info.log`. Un message aurait rendu le bug des images Miniflux visible tout de suite
  (#53). Deux cas rares restent après #53 : un espace séparé d'une image par une marge reste
  supprimé ; une image centrée suivie d'un retour à la ligne se décale d'un demi-espace.

**reader-xteink**
- Changement de version d'un fichier : corrigé mais testé sur hôte seulement.
- OTA : fenêtre de redémarrage entre la première image et le passage suivant de `loop()` (faux retour
  arrière rare, corrigé en refaisant la mise à jour) ; erreurs 4xx affichées « injoignable » ; premier
  contrôle en échec (15 s) pendant que reader-hub télécharge l'image, la nouvelle tentative marche ;
  « Taille: » sans espace avant les deux-points ; valeurs de retour mbedtls ; `HeapLow` dans
  `SyncRunner.h` ; règle `-rc` / `strcmp` de `FirmwareOffer` gardée par fidélité à upstream ; nommage
  des images dupliqué entre dépôts et scripts.
- Protocole : UTF-8 invalide transmis tel quel ; échantillonnage `HeapLow` à chaque bloc gardé (27 ms
  à 408 documents).
- Client : `returnTo` reste posé si on quitte un livre par « Accueil » de l'écran de fin ; un appui
  long sur Retour ouvre l'explorateur sur `/.reader-hub/` (comportement upstream) ; points d'accroche
  fragiles dans les fichiers upstream ; petites duplications.
- eink-qemu 0.9.3 corrompt son heap après une coupure du Wi-Fi (bug de l'émulateur) : les synchros
  restent en dernier dans les scénarios.

**reader-hub**
- Pont firmware : tant que reader-hub télécharge l'image d'une nouvelle release, les vérifications
  répondent 503. La X4 l'affiche comme une erreur (« réessaie »).
- Pont firmware : le marqueur « en préparation » n'a qu'une case. Si une release A est en cours de
  téléchargement, puis une release B est publiée puis retirée, A peut être téléchargée deux fois.
  C'est rare et sans danger. Une map par tag le fermerait.
- Le cache du pont firmware (`/var/cache/reader-hub/firmware`) n'est jamais purgé : environ 25 Mo
  par release Kobo, et un `.tmp-*` reste si `serve` s'arrête pendant un téléchargement. Il est
  retéléchargeable : le vider à la main si la place manque.
- Numéro dans la série BookOrbit en texte : « 2.10 » et « 2.1 » donnent le même nombre.
- Miniflux : l'EPUB d'une entrée n'est construit qu'une fois, au premier poll (reader-hub ne voit
  pas qu'une entrée Miniflux a changé). Une image dont le téléchargement échoue à ce moment-là
  (journal `miniflux: image dropped` de `reader-hub-poll`, ou de `reader-hub` pour un poll manuel)
  manque pour toujours, même si le site revient.

## Handoff

**Objectif.** Un hub de lecture personnel : reader-hub agrège Readeck, Miniflux et BookOrbit en
collections, et les synchronise (fichiers, positions, statuts) avec la Kobo et la X4 Pro. Le serveur,
le client Kobo et le client X4 (firmware et OTA) sont faits et en prod ; il reste la validation sur la
X4 Pro, la Libra Colour, et les « plus tard » de Gabriel.

**Décisions et pourquoi.** Voir « Décisions encore valables ». Les plus structurantes : le serveur
calcule et les liseuses affichent (un seul endroit à faire évoluer) ; BookOrbit plutôt que calibre-web
(API, progression, OIDC) ; RSA côté serveur parce que l'ECDSA SHA-384 coûte 1,7 à 4,3 s de handshake
sur la X4 (0,35 s seulement au prix de +96 Ko et d'une config wolfSSL modifiée) ; OTA sans signature
tant que le coût de sigstore n'en vaut pas la peine.

**Fils ouverts.** Suites 1, 2, 4 et 8. Arbitrages : tout est relu et validé par Gabriel au 2/12
(`arbitrages.md`, « À lire » vide). Les PR de ce rangement sont fusionnées : reader-hub #94 (ce
fichier), reader-xteink #31 et reader-kobo #37 (une ligne qui pointe ici).

**Ce qu'il ne faut pas refaire.**
- Vérifier la chaîne RSA de prod : fait le 2/12.
- Mesurer l'ECDSA sur la X4, évaluer cosign, importer la progression KOSync, nettoyer calibre-web
  (données, secret `caddy-opds-env`, chemin restic ; aucun DNS `books.*`) : faits et tranchés.
- Release `xteink-2026.12.1` et fusion d'upstream (#29) : faites.
- Recréer des fichiers de suivi dans le home : ce fichier et `arbitrages.md` les remplacent ; les
  registres SDD vivent dans `.superpowers/` (ignoré) du dépôt concerné, le temps d'un chantier.

**Reprendre** (fish) :

```fish
cd ~/Projects/github.com/Crocmagnon/reader-hub; and claude "Lis docs/plans/ecosystem.md et docs/plans/arbitrages.md, puis reprends les suites ouvertes."
```
