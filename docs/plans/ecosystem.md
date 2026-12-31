# Écosystème reader-hub : état et suivi

Suivi transverse de reader-hub, reader-kobo, reader-xteink et BookOrbit. État au 13 décembre 2026.
Les décisions prises à la place de Gabriel sont dans [`arbitrages.md`](arbitrages.md). La conception
de chaque morceau reste dans les specs et plans de chaque dépôt (`docs/superpowers/`), référencés
ci-dessous sans être recopiés.

## Dépôts

| Dépôt | Rôle | Conception |
|---|---|---|
| `Crocmagnon/reader-hub` | serveur Go : sources → collections → liseuses, UI web | `docs/superpowers/specs/2026-11-28-reader-hub-design.md` et les specs/plans listés dans `CLAUDE.md` |
| `Crocmagnon/reader-kobo` | client Kobo, hard fork de Plato (par le fork de thataboy) | `docs/superpowers/specs/2026-11-29-reader-kobo-design.md`, `…/2026-12-01-sync-wifi-battery-design.md`, `docs/roadmap.md` |
| `Crocmagnon/reader-xteink` | client Xteink X4 Pro, fork de CrossPoint Reader | `docs/reader-xteink/AGENTS.md` (règles du fork), `docs/superpowers/specs/2026-11-30-vision-and-dev-env-design.md`, `…/2026-12-01-reader-hub-client-design.md`, `…/2026-12-01-ota-via-reader-hub-design.md`, `docs/reader-xteink/benchmarks.md` |
| `Crocmagnon/nixos-config` | déploiement srv-1 | `hosts/srv-1/services/reader-hub.nix` (dont la procédure de retour arrière), `bookorbit.nix` |

Clones sous `~/Projects/github.com/Crocmagnon/`. srv-1 : `ssh srv-1`, shell distant fish (scripts bash
par `ssh srv-1 bash -s < script`).

## Ce qui tourne

### srv-1 (prod)

- **reader-hub `d718cf3`** (nixos-config #109, déployée le 19/12 à 21 h, binaire vérifié sur srv-1 ;
  l'auto-upgrade nocturne applique `main` de nixos-config, où reader-hub est épinglé par le
  `flake.lock` : fusionner reader-hub ne déploie rien), schéma SQLite v8. Les EPUB des nouveaux
  articles Readeck sont construits par reader-hub (reader-hub #123, gros PNG réencodés en JPEG ; essai
  sur liseuse : reader-hub #124) ; les articles déjà stockés gardent l'export de Readeck. Avant elle : `37ce901` (interface web traduite, nixos-config #108).
  - srv-1 est en NixOS 26.11 depuis le 11/12 (nixos-config #95, qui retire aussi l'entrée flake
    `nixpkgs-bookorbit`). Les derniers `TODO(26.11)` sont retirés le 12/12 (#100).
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
    - `x4pro` : reader-xteink. La dernière release est `xteink-2026.12.2` (11/12). Que la prod la
      propose n'a pas été vérifié : aucun appareil ne l'a encore demandée par l'OTA ;
    - `kobo` : reader-kobo, tags `kobo-*`, paquets jusqu'à 64 Mio. Propose `kobo-2026.12.4` (le
      `info.log` de la H₂O dit `installed 2026.12.4, latest 2026.12.4` le 11/12 à 22 h 08).

    Vérifié le 3/12 à 20 h 25 avec le jeton `x4pro.token`, en lecture seule : `x4pro` proposait
    `2026.12.1` (sha256 `c49e8131…`, en cache d'avant le déploiement, donc servi sans 503),
    l'image se téléchargeait (Range 206), et `kobo` répondait 404 (pas encore de release).
  - Import Adobe : `.acsm` / EPUB-PDF Adobe → libgourou → BookOrbit. Activation ByteBooks dans agenix
    et Bitwarden, copie de travail `/var/lib/private/reader-hub/adobe/`.
  - Sauvegardes de la base avant chaque migration : `/var/lib/private/reader-hub/reader-hub.db.*`
    (`slice1` … `slice-adobe`, `excluded-series`). `files/` pesait 713 Mo le 30/11.
  - Un poll sans changement écrit ~144 Ko (3 commits d'une page × amplification btrfs) : analysé,
    ≈1 % des écritures de srv-1, rien à faire sauf demande.
- **BookOrbit 3.9.0** : `https://bookorbit.srv-1.augendre.info` (tailnet, OIDC Authelia validé par
  Gabriel ; réglages OIDC en base, pas dans nix : création automatique de compte désactivée, liaison
  au compte local `gaugendre` activée ; `DISABLE_LOCAL_AUTH` casserait le setup). Vient de nixpkgs
  26.11 depuis le retrait de l'entrée `nixpkgs-bookorbit` (nixos-config #95 ; 26.11 a la 3.9.0,
  version déployée non revérifiée), PostgreSQL 17 local avec pgvector (la base OVH n'a pas pgvector), dump PostgreSQL avant restic. Bibliothèque
  « Livres » (81 livres importés de calibre-web, statuts compris ; titres Arsène Lupin nettoyés).
  « Go Web Programming » n'existe qu'en PDF (jamais sur les liseuses) ; « The Clean Coder » a une
  spine illisible (pourcentages selon la règle des articles).
- **calibre-web** : retiré, données supprimées (restent dans les anciens snapshots restic).

### Liseuses

- **Kobo Libra H₂O** (`libra-h2o`, device `ca4dcb034fd643c3`) : reader-kobo `2026.12.4`, copié
  par USB le 11/12 (zip de la release par-dessus `.adds/reader-kobo`, sans passer par l'OTA), avec
  les dictionnaires français et anglais (reader-kobo #71). Gabriel a fait une recherche en français
  puis en anglais, et l'`info.log` le confirme. `.adds/reader-kobo` (`.adds/reader-kobo.prev` n'a pas
  été renouvelé par cette copie : il ne contient pas la 2026.12.3), lanceur
  `.adds/reader-kobo-launch.sh`, NickelMenu `.adds/nm/reader-hub`
  (KOReader et ses lignes NickelMenu à côté), `Settings.toml` avec `[reader-hub]`, `libraries = []`,
  `selected-library = 0`. La bibliothèque « Reader hub » n'est jamais écrite dans `Settings.toml` :
  retirer `[reader-hub]` rend un Plato sans reader-hub (retour arrière côté liseuse), mais plus celui
  de thataboy : reader-kobo en retire des fonctions depuis le hard fork du 30/12.
- **Xteink X4 Pro** (tactile) : reçue le 9/12 et installée le jour même. Liseuse « x4pro » en prod
  (device `ea520bb920e18d1a`).
  - Firmware : le build de reader-xteink #52 (fusion d'upstream,
    `2.1.0-dev-upstream-sync-2026-12-11-b1840b56`), flashé par USB le 11/12. Il a le même code que la release `xteink-2026.12.2` : seule la doc a
    changé après lui (`f831a3ea`). L'OTA n'a encore jamais tourné sur l'appareil.
  - `/.reader-hub/config.json` : URL publique et jeton `~/.config/reader-hub/x4pro.token`. Police
    Libron installée sur la carte SD.
  - Sauvegarde complète de la flash (16 Mo, 9/12) : seule copie dans le pCloud de Gabriel,
    `Archives/2026-12-09 - X4 Pro sauvegarde flash.bin`. `mise run flash` refuse de partir sans elle
    dans `dev/out/device/` (procédure dans `reader-xteink/docs/reader-xteink/AGENTS.md`). On flashe
    toujours sans le stub d'esptool, qui cale après 8 Ko sur cet appareil (reader-xteink #45).
    Ne jamais écrire `firmware.factory.bin` en 0x0 : ça effacerait la NVS et le secret de l'appareil.
  - Positions de lecture : la fusion d'upstream renomme les dossiers de cache des livres (upstream
    #4766, sans migration). Les 5 livres en cache ont été migrés à la main le 11/12 par un script
    ponctuel, hors git : `reader-xteink/dev/out/sd-backup/migrate_epub_cache.py`, à côté de la
    sauvegarde `reader-xteink/dev/out/sd-backup/crosspoint-20261211-161638`.
    La lecture faite entre le flash et la migration est perdue (« git sync murder » revenu au
    chapitre 16).
- **Kobo Libra Colour** : reçue par Gabriel ; phase 1 de reader-kobo validée sur l'appareil le 2/12
  (voir les suites).
  - reader-kobo `2026.12.4` (copié par USB le 11/12, comme sur la H₂O ; dictionnaires français
    et anglais vérifiés par Gabriel). `.adds/reader-kobo.prev` n'a pas été renouvelé par cette
    copie. Lanceur `.adds/reader-kobo-launch.sh`.
  - Gabriel y a validé les écrans de veille, de partage USB et d'extinction (#52) et les images
    Miniflux (#53).
  - `Settings.toml` a `ignore-document-css = true` : la liseuse ignore la mise en page fournie par
    le livre.

### Poste de Gabriel

- Stack locale `dev/stack` : relancée le 11/12 pour les e2e de reader-xteink. Ses processus sont
  morts depuis le 12/12 au soir, mais `down.sh` n'a pas tourné : `dev/stack/run/` est resté, et
  `up.sh` refusera de démarrer tant que `down.sh` ne l'aura pas supprimé. Le clone principal de reader-hub est à jour de `main` au 13/12.
- Jetons, hors dépôts (dossiers 0700, fichiers 0600) :
  - `~/.config/reader-hub/x4pro.token` : jeton de prod de la X4 Pro, déjà dans
    `/.reader-hub/config.json` de sa carte SD ;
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
- **Fork de Plato** : hard fork depuis le 2026-12-30. thataboy/plato n'est plus fusionné ; un commit
  utile est recopié au cas par cas
  ([décision](https://github.com/Crocmagnon/reader-kobo/blob/main/docs/decisions/2026-12-30-hard-fork.md)).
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
- **X4 Pro, après les premiers essais** (demandes de Gabriel du 9 et du 11/12, livrées le 11/12) :
  - la touche Home peut mener à reader-hub (action réglable en tap, double tap ou appui long ; sur
    l'écran reader-hub, elle ramène à l'Accueil ; reader-xteink #42) ;
  - au réveil d'une veille prise sur l'écran reader-hub, la liseuse revient sur la même vue, sans
    synchro (choix de Gabriel ; état sur la carte SD, pas en RTC ; #43) ;
  - « Marquer non lu » sur un document en cours, comme sur Plato. La position locale est effacée et
    le livre rouvre au début (#46) ;
  - la liste montre le % d'une position venue d'un autre appareil tant qu'elle attend d'être
    appliquée (#51) ;
  - le flash passe sans le stub d'esptool et garde la NVS (#45) ;
  - les PR de reader-xteink se fusionnent désormais après relecture, CI verte et, pour le firmware ou
    l'outillage de l'appareil, l'essai de Gabriel sur la X4 Pro. La règle qui permettait de fusionner
    sur les seuls essais au simulateur est caduque.
- **Méthode** : SDD (implémenteur et relecteur par tâche, PR draft par tâche, correctifs de relecture
  en commits séparés, relecture finale par tranche), titres de PR Conventional Commits sur
  reader-xteink.

## Suites ouvertes

1. **X4 Pro** : reçue le 9/12, installée et essayée par Gabriel les 9 et 11/12 (plan
   `reader-xteink/docs/superpowers/plans/2026-12-11-x4pro-suite.md`).
   - **Vérifié sur l'appareil.**
     - 9/12 :
       - synchro HTTPS de prod sur le vrai Wi-Fi, 141 documents téléchargés ;
       - livre ouvert tout de suite pendant une synchro ;
       - hors réseau : abandon au bout de 13 s, « Hors ligne - 0 en attente », puis « En pause »,
         levé quand la connexion revient ;
       - heure « Synchronisé à » : d'abord en avance d'environ 30 min après le premier démarrage
         (« 16h29 » à 15 h 52), correcte ensuite, cause inconnue (voir les points parqués) ;
       - position venue de la Kobo appliquée après une resynchro ;
       - police Libron.
     - 11/12 : reader-xteink #42, #43, #45, #46, #51, puis la fusion d'upstream (#52) :
       - réveil par Power tenu 400 ms, réveil au toucher, 4 tours de page en file ;
       - images en niveaux de gris, « Aller à % » ;
       - positions migrées retrouvées.
   - **Reste à essayer** (carte `liseuses-x4pro-veille`, remise à plus tard par Gabriel le 11/12) :
     - synchro à la mise en veille : dernière synchro réussie il y a plus d'1 h, Wi-Fi « À la
       demande » ; une synchro tourne-t-elle avant l'extinction ?
     - batterie avant et après une nuit de veille (problème upstream #2857) ;
     - appui bref sur Power pendant la synchro de veille : la liseuse doit se rendormir (nouvelle
       règle d'upstream, #4765) ;
     - mise en veille automatique pendant une longue synchro ;
     - retour arrière OTA avec une image cassée, et une première OTA réelle vers une release ;
     - heap pendant une synchro TLS sur une grosse bibliothèque ;
     - points « Not verified » et décisions du Handoff de
       `reader-xteink/docs/superpowers/plans/2026-12-02-sync-wifi.md`, pas encore essayés ni
       validés. Entre autres : la pause gardée à travers une vraie veille profonde, la clé USB qui
       attend la fin de la synchro, l'indicateur Wi-Fi en paysage sur les écrans ouverts depuis le
       lecteur, l'arrêt du worker face au watchdog, l'assert du pilote Wi-Fi vu environ 1 fois sur
       10 à l'émulateur ;
     - position serveur non mappable laissée en attente (#32), jamais provoquée sur l'appareil.
     Gabriel ouvrira un bug s'il voit un problème à l'usage.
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
   plus qu'à une première installation (README de reader-kobo). Dernière release : `kobo-2026.12.4`
   (11/12, dictionnaires français et anglais, reader-kobo #71), sur les deux Kobo.
6. **Ménage facultatif** : `/var/lib/bookorbit/migration-import` (~700 Ko), anciennes sauvegardes
   `reader-hub.db.*` sur srv-1 (l'entrée `nixpkgs-bookorbit` est retirée : nixos-config #100).
7. **Retrait de crosspoint-sync** (KOSync, `hosts/srv-1/services/kosync.nix`) : **clos**.
   nixos-config #85 fusionnée (`841f766`) et déployée le 2/12, données supprimées sur srv-1 ; restic
   garde l'ancien contenu environ un mois.
8. **Harmonisation de la synchro du client X4 sur reader-kobo** : **close**. reader-xteink #32 et
   #35 à #40 sont dans la release `xteink-2026.12.2` (11/12), qui contient aussi #42 à #51 et la
   fusion d'upstream du 11/12. Son code tourne sur la X4 Pro ; ce qui n'y a pas encore été essayé est
   listé à la suite 1 (le
   journal SDD, hors git, est parti avec le worktree `xteink-sync`, supprimé le 12/12).
9. **Taille de `files/`** sur srv-1 (713 Mo le 30/11) : à remesurer de temps en temps.
10. **Suites de reader-kobo** (reader-kobo et reader-xteink ont les issues désactivées) :
    - crash de la Libra Colour du 2/12 : à la prochaine occurrence, lire dans `info.log` les lignes
      `boot:` / `plato-supervisor:` et le dmesg du premier refus de veille ;
    - dictionnaire de Plato : la première recherche charge l'index entier (Wiktionnaire français :
      8,8 s sur la Colour, 15,8 s sur la H₂O ; anglais : 4,8 s et 8,9 s ; reader-kobo #71), accepté
      pour l'instant. Pistes : chargement en tâche de fond à l'ouverture du livre, index pré-trié,
      index compact (moins de mémoire, utile sur les 512 Mo de la H₂O) ;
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
- Heure « Synchronisé à » en avance d'environ 30 min après le premier démarrage (9/12), revenue
  juste ensuite, cause inconnue : à surveiller après un prochain premier démarrage.
- Liste reader-hub (#51) : un livre jamais ouvert sur la X4 reste « En cours » sans %. Pour un
  chapitre illisible, la liste montrerait le % de l'autre appareil alors que le livre s'ouvre à la
  position locale (accepté en relecture).
- « Marquer non lu » pendant une synchro déjà envoyée : corrigé (#46, squash `c6ca5b24`), couvert par deux
  tests hôte, pas rejoué sur l'appareil.
- Cache des livres renommé par upstream (#4766) sans migration dans le fork : la X4 Pro est migrée,
  une autre liseuse sous ce firmware perdrait ses positions locales.
- X4 Pro : pas de bouton Back physique, donc pas de « Back tenu au réveil » ; câble USB branché, chaque
  réveil affiche l'écran de démarrage.
- Touche Home pendant la ~1 s de chargement d'un livre : ouvre un nouvel écran reader-hub au lieu de
  la liste (#42, accepté en relecture).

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
le client Kobo et le client X4 (firmware et OTA) sont faits et sur les trois liseuses. Restent les
essais de veille et d'OTA de la X4 Pro, le Wi-Fi au réveil de la Libra Colour, et les « plus tard »
de Gabriel.

**Décisions et pourquoi.** Voir « Décisions encore valables ». Les plus structurantes : le serveur
calcule et les liseuses affichent (un seul endroit à faire évoluer) ; BookOrbit plutôt que calibre-web
(API, progression, OIDC) ; RSA côté serveur parce que l'ECDSA SHA-384 coûte 1,7 à 4,3 s de handshake
sur la X4 (0,35 s seulement au prix de +96 Ko et d'une config wolfSSL modifiée) ; OTA sans signature
tant que le coût de sigstore n'en vaut pas la peine.

**Fils ouverts.** Suites 1, 2, 4 et 10. Déploiement de go-oidc v3.22.0 (reader-hub #103) en
attente. Arbitrages : une entrée dans « À lire » de `arbitrages.md`, devenue caduque à l'arrivée de la
X4 Pro.

**Ce qu'il ne faut pas refaire.**
- Vérifier la chaîne RSA de prod : fait le 2/12.
- Mesurer l'ECDSA sur la X4, évaluer cosign, importer la progression KOSync, nettoyer calibre-web
  (données, secret `caddy-opds-env`, chemin restic ; aucun DNS `books.*`) : faits et tranchés.
- Releases `xteink-2026.12.1` et `xteink-2026.12.2`, fusions d'upstream (#29, puis #52 le 11/12) :
  faites.
- Installer la X4 Pro, migrer ses positions après la fusion d'upstream : fait le 9 et le 11/12.
- Recréer des fichiers de suivi dans le home : ce fichier et `arbitrages.md` les remplacent ; les
  registres SDD vivent dans `.superpowers/` (ignoré) du dépôt concerné, le temps d'un chantier.

**Reprendre** (fish) :

```fish
cd ~/Projects/github.com/Crocmagnon/reader-hub; and claude "Lis docs/plans/ecosystem.md et docs/plans/arbitrages.md, puis reprends les suites ouvertes."
```
