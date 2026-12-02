# Arbitrages pris à la place de Gabriel

Décisions prises par Claude sans attendre Gabriel, pour sa relecture. Chaque ligne : la décision, la
raison, et ce que ça coûte si elle est fausse. Les nouvelles vont à la fin de « À lire ». Une fois lues
par Gabriel, les entrées quittent « À lire » et se résument dans « Déjà lu ». État transverse :
[`ecosystem.md`](ecosystem.md).

## Déjà lu (jusqu'au 30/11/2026)

En bref, ce que Gabriel a relu et accepté (décisions de Claude, et quelques consignes de Gabriel
rappelées au passage) :

- **Client Kobo** : effet net des gestes comparé à chaque déclencheur (pas d'interception un par un),
  positions envoyées `approximate`, fichiers à plat dans `/mnt/onboard/.reader-hub/`, bibliothèques
  reader-hub en dossiers virtuels, documents non téléchargés masqués, découpage domaine / adaptateurs
  gardé malgré la relecture finale.
- **Pile locale** dans `reader-hub/dev/stack`, versions épinglées ; poll toutes les 2 s par la pile
  plutôt qu'un réglage serveur ; vrais articles Readeck jamais commités (contenu de tiers).
- **Miniflux** : garde-fou de suppression limité aux non lus / en cours, date d'ajout = `created_at`,
  `public_url` pour les images, catégorie = label, premier import des seuls non lus.
- **UI web** : OIDC (go-oidc + oauth2), tailnet seulement, frontend embarqué (htmx autorisé, pages
  utilisables sans JS), collections de la config validées à l'import seulement, identifiant `new` à
  réserver plus tard.
- **BookOrbit** : entrée flake dédiée, PostgreSQL local, « reading » avant une progression, plafond à
  97 %, EPUB principal, calibre-web éteint ; section « Sources » avec une petite écriture par poll.
- **Exécution** : petits correctifs vérifiés au diff plutôt qu'en nouvelle relecture, fusions
  nixos-config sans attendre la GitHub Action quand le build local passe.

## À lire

### Groupes de collections, statuts, menu des liens (30/11)

- Les documents sans auteur se trient en dernier, comme ceux sans série, dans les deux sens (déjà
  confirmé par toi le 30/11).
- Les étiquettes nommées `.` ou `..` sont renommées sur la Kobo : sinon des dossiers fantômes.
- Pas d'étape « retirer les collections générées vides » : une collection générée ne peut pas être vide
  (chaque valeur vient d'un document qui passe le filtre).
- htmx 4.0.2 (ta version), finale du 18/11, alors que npm affiche encore la 2.0.11 en « latest ».
- La liste « Groupe » du formulaire est triée sans casse ni accents ; collections générées et tris
  par auteur et série ignorent aussi les accents, pas le tri par titre (pour ne pas bouger les rangs).
- La validation des collections et celle des groupes restent séparées : sinon un groupe devenu
  invalide bloquerait l'enregistrement d'une collection.
- Le numéro dans la série BookOrbit est un texte : « 2.10 » et « 2.1 » donnent le même nombre (limite
  notée dans le code).
- Tests de bout en bout du client Kobo réparés avant l'installation (ils ne tournaient plus depuis
  l'arrivée de Flux et des livres).
- Client Kobo des groupes installé juste avant la fin du déploiement serveur (il lit aussi l'ancien
  format).
- Statuts : « Aléatoire » seulement en clé de tri principale ; le protocole garde `any` / `not_read`
  pour les cas existants ; plan court sans relecture séparée (écrit à partir de tes décisions).
- Menu des liens : l'essai réel d'un « Ajouter à Readeck » prévu au déploiement a été sauté, et le
  jeton Readeck manquait au service `serve`. Corrigé (nixos-config #72), aucun lien perdu (restés en
  file sur la Kobo).
- Correctif du QR (reader-kobo #27) et file en BTreeMap (#28) relus par moi sur le diff, sans relecteur
  séparé, pour installer pendant que la Kobo était branchée.

### reader-xteink : environnement de dev (30/11)

- Ta méthode remplace les règles de process upstream dans le fork ; une contribution upstream suit
  leurs règles (ta décision).
- Scénarios jugés sur les journaux et le texte affiché, pas sur les pixels ; réseau prouvé par le
  navigateur OPDS sur un flux local ; pas de CI dans cette tranche ; toolchain = shell Nix upstream tel
  quel ; `mise run backup-flash` ajouté par sécurité. Coût si faux : à reprendre pour une CI.
- Relecture finale : 8 mineurs corrigés, 10 laissés (nixpkgs#git non épinglé, bruit « dirty tree »,
  BMP tronqué, erreur sur un scénario mal formé, etc.). Pas de module commun aux trois scripts
  d'enrobage : le vrai partage est trivial et la gestion des sous-processus diffère exprès. Coût si
  faux : une petite duplication à factoriser.
- Une perte de permission du moniteur série **après** son démarrage est retentée en silence : le cas
  courant est couvert par la vérification avant chaque commande. Coût si faux : un moniteur muet
  jusqu'à Ctrl-C, dans un cas rare.

### reader-xteink : client reader-hub (nuit du 30/11 au 1/12)

- Écran reader-hub à côté de la bibliothèque locale, synchro manuelle au premier plan et annulée
  proprement si on quitte l'écran, synchro auto à la veille (tes décisions) ; budget de 60 s à la
  veille (mon choix).
- Groupes reader-hub affichés comme des dossiers sur la X4. Coût si faux : la navigation de l'écran à
  revoir.
- Certificat vérifié avec les racines ISRG (upstream ne vérifie rien) ; `http://` accepté pour la pile
  locale.
- Livre en cours à la mise en veille protégé : ni suppression, ni remplacement, ni position.
- Position Kobo appliquée à la prochaine ouverture, y compris par « continuer la lecture » ; pas de
  pourcentage pour un document jamais ouvert sur la X4.
- Fichiers retirés du manifeste supprimés de la carte SD ; config dans `/.reader-hub/config.json`.
- L'écran reader-hub minimal est posé dès la tâche 4, au lieu d'une entrée de debug jetable.
- État client corrompu (checksum) : mis de côté et départ à vide, puisque le hub fait foi. Coût : des
  positions pas encore envoyées.
- Chaque synchro https attend l'heure SNTP jusqu'à 5 s (aucune API ne dit que l'horloge est fiable).
- Un appui qui interrompt la synchro de veille, relâché avant le sommeil profond, est perdu : il faut
  rappuyer pour réveiller.
- « Marquer lu » seulement en quittant par l'écran de fin de livre, pas en tournant la dernière page.
- Pas de raccourci à l'ouverture d'un livre : surcoût mesuré de +15 à +200 ms sur 2 à 3,5 s.
- Relecture finale : nouvelle version de fichier → position du serveur appliquée à la première
  ouverture (corrigé, testé sur hôte seulement). Laissés : tentatives Wi-Fi à chaque veille loin de
  chez toi (bornées à 60 s, à mesurer), petites duplications.
- Reporté à la tranche suivante : une position serveur qui ne se mappe pas sur le livre est déclarée
  appliquée ; refermer au début renvoie « début » au serveur.
- reader-hub : `dev/stack/stack.py hub group|ungroup` pour le test e2e (PR #83, #84), et correctif
  d'un démarrage aléatoire de la pile (secret commençant par « - »).
- `mise run sim` force `SDL_VIDEODRIVER=x11` (la fenêtre Wayland ne s'affichait pas sous KDE) ;
  PR #17 fusionnée sans relecture séparée (une ligne, vérifiée à l'écran).

### reader-xteink : TLS et OTA (1–2/12)

- Outil TLS de test (PR #19) : chaîne ECDSA retirée, RSA seule, puisque la prod passe en RSA ; la
  mesure ECDSA / SHA-384 reste dans la PR. Coût si faux : la recréer si on active SHA-384.
- OTA : pas de seuil de batterie (un téléchargement interrompu est sans danger) ; cache firmware de
  reader-hub en `CacheDirectory`, hors restic (retéléchargeable) ; test du retour arrière avec une
  image cassée reporté à l'arrivée de la liseuse.
- Les endpoints firmware de reader-hub acceptent n'importe quel jeton de liseuse, sans filtrer
  Kobo / X4 (sinon toucher le port `DeviceUser` à 8 endroits).
- Une release dont `SHA256SUMS` ou l'image échoue renvoie une erreur, sans proposer une version plus
  ancienne : le contrôle suivant réessaie.
- Fusions d'upstream poussées en avance rapide sur `main` (le squash perdrait l'historique upstream) ;
  procédure dans `AGENTS.md` (PR #30).
- Relecture finale OTA : simplifications reader-hub laissées (carte `offered`, double enveloppe
  d'erreur, `Asset.Size` mort) pour éviter un redéploiement ; « Taille: » sans espace français (pas de
  nouvelle chaîne). Coût : un 404 au téléchargement après un redémarrage de `serve`, jusqu'au
  contrôle suivant.
- Fenêtre de redémarrage entre la première image et le passage suivant de `loop()` laissée : faux
  retour arrière rare juste après une OTA, réparé en refaisant la mise à jour.
- X4 Pro enregistrée en prod (ta décision) pour vérifier la release ; jeton gardé pour la config de
  la liseuse (`~/.config/reader-hub/x4pro.token`).

### Rangement du suivi (2/12)

- Les fichiers de suivi du home (avancement, arbitrages, récap de nuit, registres SDD archivés,
  rapports de déploiement, brief et rapports BookOrbit) sont remplacés par `ecosystem.md` et ce
  fichier, puis supprimés. Le journal pas à pas (PR par PR, heures, mesures de chaque déploiement)
  n'est pas repris : `git log`, les PR et l'en-tête de `reader-hub.nix` le portent. Coût si faux : un
  détail historique à retrouver dans GitHub.
- Le fichier du jeton `kobo-emu` ne garde que le jeton (la ligne de journal qui le précédait est
  retirée), pour être lisible tel quel.
