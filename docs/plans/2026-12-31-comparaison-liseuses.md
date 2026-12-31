# Comparaison de reader-xteink et reader-kobo

Date : 2026-12-31. État : décisions prises et issues créées le 2026-12-31 ; à refaire quand elles seront toutes fermées ([issue 146](https://github.com/Crocmagnon/reader-hub/issues/146)). Code lu : reader-xteink `d632b96f`, reader-kobo `216853e8`, reader-hub `e0a835e`.

But : une expérience uniforme sur la X4 Pro et les Kobo, chaque liseuse reprenant ce que l'autre fait mieux.

**Méthode.** Cinq lectures indépendantes du code, une par domaine, puis relecture dans le code des constats les plus graves. Rien n'a été lancé : ni test, ni simulateur, ni liseuse. Chaque correction de bug commence donc par un test qui échoue. La colonne « Preuve » des issues dit :

- **relu** : constat retrouvé dans le code une seconde fois ;
- **lu** : constat d'une seule lecture du code ;
- **estimé** : simulé ou déduit.

## Conclusion

- **La synchro est déjà presque uniforme.** Même protocole, mêmes modes Wi-Fi, même coupure après 3 min d'inactivité, même question de position, presque les mêmes textes.
- **Il reste des pertes de données possibles**, trois sur chaque liseuse. Elles passent avant l'uniformité.
- **L'écart le plus visible est la langue** : la X4 Pro est en français, la Kobo mélange français et anglais.
- **L'écart de méthode le plus coûteux est la CI de reader-xteink** : ses scénarios de bout en bout ne tournent qu'en local, alors que ceux de reader-kobo sont exigés pour fusionner.

> [!WARNING]
> En attendant les corrections :
>
> - n'utilise pas « Vider le cache de lecture » sur la X4 Pro ;
> - ne remets pas en « non lu » un livre annoté sur une Kobo, ni depuis une liseuse, ni depuis Readeck ou BookOrbit ;
> - ne rouvre pas sur une Kobo un livre terminé qui est annoté sur une autre Kobo : le refermer à la première page le repasse « non lu » partout.

## Décisions

| Nº | Question | Recommandation | Décision de Gabriel, 2026-12-31 |
|---|---|---|---|
| D1 | Rouvrir un livre terminé : la Kobo le remet au début et le repasse « non lu » partout ; la X4 Pro le laisse « lu », à la dernière page. Que faire ? | Comme la X4 Pro. Relire passe par « Marquer comme non lu ». | Oui. |
| D2 | Traduire les menus de la Kobo ? Tu as validé des noms anglais le 29/12 (« Annotate », « Debug »…). | Oui, tout en français, avec les mots de la X4 Pro. | Oui. |
| D3 | Recherche dans la bibliothèque : la X4 Pro cherche partout, la Kobo dans le dossier affiché. | Partout, pour la bibliothèque reader-hub. | Non : chercher dans le dossier ouvert, sur les deux liseuses. Sans dossier choisi, la recherche porte déjà sur tout. |
| D4 | Annoncer une mise à jour sur la X4 Pro après une synchro ? Tu avais demandé une vérification manuelle seulement. | Oui, une fois par jour au plus ; l'installation reste manuelle. | Oui, au même rythme sur les deux : une vérification automatique par jour au plus, installation manuelle, et une vérification forcée toujours possible. |
| D5 | Écran de veille de la X4 Pro : dire quand la position n'est pas partie ? La conception du bandeau dit de ne rien afficher. | Oui, seulement s'il reste quelque chose à envoyer. | Oui. |
| D6 | Essais sur la X4 Pro : les limiter à ce que le simulateur et l'émulateur ne voient pas, comme sur Kobo ? | Oui, une fois les scénarios en CI. | Oui. |
| D7 | Dictionnaire de la Kobo : la première recherche prend 9 à 16 s ; tu l'avais accepté « pour l'instant ». Y revenir ? | Oui. | Oui si c'est possible ; sinon, un écran de chargement animé, que l'on peut annuler. |

## Issues créées

Taille : S (petite), M (moyenne), L (grande). « D1 » renvoie aux décisions ci-dessus.

### D'abord : ne rien perdre

| Dépôt | Issue | Ce qui se passe aujourd'hui | Ce qu'on veut | Réussite | Valeur, taille | Preuve |
|---|---|---|---|---|---|---|
| xteink | **Vider le cache de lecture ne doit pas remettre à zéro les livres de reader-hub** ([X1](https://github.com/Crocmagnon/reader-xteink/issues/126)) | La position locale est effacée. Rouvrir puis fermer le livre envoie son début au serveur, comme position à jour. | Le livre rouvre à la dernière position connue de reader-hub. | Scénario : lire, synchroniser, vider, rouvrir, fermer ; le serveur garde la position. | Haute, S/M | relu ; acceptation par le serveur déduite de son code |
| xteink | **Garder surlignages et marque-pages quand un livre change de version** ([X2](https://github.com/Crocmagnon/reader-xteink/issues/127)) | L'ancien fichier part avec ses surlignages ; les marque-pages, rangés sous son nom, deviennent introuvables. | Les transférer avant de supprimer l'ancien, comme la Kobo. | Scénario : surligner, changer la version, le surlignage est là. Une coupure ne perd rien. | Haute, M | relu |
| xteink | **Compléter l'[issue 123](https://github.com/Crocmagnon/reader-xteink/issues/123), déjà ouverte** (restauration de reader-hub) | Toujours vraie. L'état ne garde pas l'identifiant de l'écriture adoptée. Cas en plus : livre « non lu » ici, serveur restauré ; la position d'une autre liseuse est ignorée, puis écrasée. | La règle de reader-kobo (PR 258), et un nouveau format d'état qui relit l'ancien. | Les tests actuels, qui figent l'ancienne règle, changent avec elle. | Haute, M | relu |
| kobo | **« Non lu » ne doit pas effacer surlignages, notes et marque-pages** ([K1](https://github.com/Crocmagnon/reader-kobo/issues/262)) | Tout l'état du livre est supprimé, même quand le « non lu » vient d'ailleurs : autre liseuse, Readeck, ou livre terminé rouvert puis refermé à la première page sur une autre Kobo (K6). | Seuls la position et le statut repartent à zéro. | Tests sur le geste local, sur le « non lu » reçu et sur le nouveau cycle né d'une réouverture ailleurs. | Haute, M | relu |
| kobo | **Un retour en arrière ne doit pas être annulé après une réponse perdue** ([K2](https://github.com/Crocmagnon/reader-kobo/issues/263)) | Une position déjà envoyée est remplacée dans la file. Le serveur ne reconnaît pas la suivante et garde la plus avancée. | Comme la X4 Pro : une position partie n'est plus remplacée, la suivante la cite. | Test : réponse coupée, position en arrière, synchro ; elle est gardée. | Haute, S | relu |
| kobo | **Ne pas écraser une position reçue qu'on n'a pas pu appliquer** ([K3](https://github.com/Crocmagnon/reader-kobo/issues/264)) | Elle est adoptée puis ignorée sans trace ; la page locale l'écrase ensuite. Un cas voisin (format de position inconnu) est déjà dans les points parqués d'`ecosystem.md` ; le chapitre hors limites est nouveau. | La révision n'avance que si la position s'applique ; sinon une ligne de journal. | Test avec un chapitre hors limites. | Moyenne (rare), S | relu |

### Ensuite : la même expérience

#### Les deux liseuses

| Issue | Ce qui se passe aujourd'hui | Ce qu'on veut | Réussite | Valeur, taille | Preuve |
|---|---|---|---|---|---|
| **Dictionnaire : trouver le mot derrière une apostrophe** ([X3](https://github.com/Crocmagnon/reader-xteink/issues/130), [K4](https://github.com/Crocmagnon/reader-kobo/issues/266)) | Kobo : « l'homme » donne la fiche de « Lhomme ». X4 Pro : introuvable. | Le mot entier d'abord, puis sans `l' d' j' m' t' s' n' c' qu' jusqu' lorsqu' puisqu' quoiqu'`, apostrophe droite ou courbe. | Mêmes cas dans les deux dépôts : l'homme, n'est, qu'il, lorsqu'elle ; d'abord et aujourd'hui inchangés. | Haute, S par dépôt | estimé |
| **Ouvrir un livre : demander aussitôt sa dernière position** ([X19](https://github.com/Crocmagnon/reader-xteink/issues/144), [K19](https://github.com/Crocmagnon/reader-kobo/issues/280), demande de Gabriel) | Réveil sur une liste, livre ouvert vite : la position d'une autre liseuse n'est pas proposée. | Se servir de la synchro en cours, sinon en lancer une courte, sans retarder l'ouverture. | Scénario : une autre liseuse avance, réveil sur la liste, ouverture ; la question s'affiche. | Haute, S/M par dépôt | relu |
| **Dire qu'un livre ne s'ouvre pas** ([X4](https://github.com/Crocmagnon/reader-xteink/issues/134), [K5](https://github.com/Crocmagnon/reader-kobo/issues/272)) | Retour à la liste sans message. | « Impossible d'ouvrir ce livre. » | Test avec un EPUB tronqué. | Moyenne, S par dépôt | lu |

#### reader-xteink

| Issue | Ce qui se passe aujourd'hui | Ce qu'on veut | Réussite | Valeur, taille | Preuve |
|---|---|---|---|---|---|
| **À la fin d'un document reader-hub, revenir à sa liste** ([X5](https://github.com/Crocmagnon/reader-xteink/issues/131)) | On arrive à l'Accueil. | La liste d'où le document a été ouvert. | Scénario : liste, article, fin, même liste. | Haute, S | relu |
| **Écran de veille : dire quand la position n'est pas partie** ([X6](https://github.com/Crocmagnon/reader-xteink/issues/132), D5) | Rien en pause, Wi-Fi éteint ou batterie sous 20 %. | « En pause · n en attente », et de même pour les deux autres cas. | Le scénario `readerhub-sleep-paused` attend ce texte. | Haute, S | relu |
| **Compter les liens Readeck en attente** ([X7](https://github.com/Crocmagnon/reader-xteink/issues/135)) | Un lien gardé seul ne déclenche pas la synchro de veille et n'apparaît pas dans « en attente ». | Le compter, comme la Kobo. | Test hôte : un lien seul part à la veille. | Moyenne, S | relu |
| **Mise à jour : distinguer « en préparation » de « injoignable »** ([X8](https://github.com/Crocmagnon/reader-xteink/issues/136)) | Tant que reader-hub récupère le paquet, la liseuse affiche « Serveur injoignable ». | Les textes de la Kobo. | Scénario avec un serveur qui répond 503. | Moyenne, S | relu |
| **Ne plus effacer un surlignage par un simple appui long** ([X9](https://github.com/Crocmagnon/reader-xteink/issues/137)) | L'appui long, qui sert aussi au dictionnaire, efface le surlignage aussitôt. | La sélection habituelle, avec « Supprimer » en plus. | Chercher un mot surligné ne l'efface pas. | Moyenne, S/M | relu |
| **Montrer la série d'un livre et la chercher** ([X10](https://github.com/Crocmagnon/reader-xteink/issues/138)) | Le champ est envoyé par reader-hub, mais ignoré. | « Titre (Série #2) », comme la Kobo. | Scénario : trouver un livre par sa série. | Moyenne, M ; mémoire à mesurer | lu |
| **Journal de synchro : écrire la cause d'un échec ou d'un saut** ([X11](https://github.com/Crocmagnon/reader-xteink/issues/139)) | La cause (code HTTP, batterie, pause) ne sort que sur le port série. | L'écrire aussi dans `sync.log`, sur la carte. | Test : un échec HTTP et une veille sautée laissent leur cause. | Moyenne, S | lu |
| **Annoncer une mise à jour après une synchro** ([X12](https://github.com/Crocmagnon/reader-xteink/issues/140), D4) | Il faut aller la chercher dans les réglages. | « màj · » dans la ligne d'état, une vérification automatique par jour au plus ; celle des réglages reste immédiate. | Scénario avec une version plus récente. | Moyenne, M ; mémoire à mesurer | lu |
| **Reprendre les synchros automatiques après une pause** ([X13](https://github.com/Crocmagnon/reader-xteink/issues/141)) | En Wi-Fi « Autorisé », une veille hors de portée suspend tout jusqu'à un geste, même de retour chez toi. | Un nouvel essai après quelques heures. | Test de la règle avec une horloge simulée. | Moyenne, S | lu |
| **Recherche : chercher dans la collection ouverte** ([X18](https://github.com/Crocmagnon/reader-xteink/issues/133), D3) | La recherche porte sur toute la carte, même dans une collection. | Chercher dans le groupe ou la collection affichés. | Scénario : un document d'une autre collection n'est pas trouvé. | Moyenne, S | relu |

#### reader-kobo

| Issue | Ce qui se passe aujourd'hui | Ce qu'on veut | Réussite | Valeur, taille | Preuve |
|---|---|---|---|---|---|
| **Rouvrir un livre terminé ne doit rien changer** ([K6](https://github.com/Crocmagnon/reader-kobo/issues/265), D1) | Le livre repart au début et repasse « non lu », puis « en cours » dès qu'on avance, sur toutes les liseuses. Un simple coup d'œil peut ainsi effacer les annotations d'une autre Kobo (K1). | Comme la X4 Pro. | Test : ouvrir puis fermer un livre terminé n'envoie rien. | Haute, S/M | relu |
| **Menus et messages en français, avec les mots de la X4 Pro** ([K7](https://github.com/Crocmagnon/reader-kobo/issues/267), D2) | « Mark As ▸ Finished », « Sort by », « Share storage via USB? », « Define »… à côté de « Synchroniser ». | Tout en français. À l'appui long : « Marquer comme lu », « Marquer comme non lu ». Découper en trois PR : bibliothèque, lecteur, messages système. | Plus de texte anglais ; captures relues. | Haute, M | lu |
| **Collection disparue ou vide : revenir au groupe, et l'expliquer** ([K8](https://github.com/Crocmagnon/reader-kobo/issues/268)) | Après une synchro, la liste reste vide, sans un mot. | Repli sur le groupe, puis sur tout ; les textes de liste vide de la X4 Pro. | Tests : dossier retiré, groupe retiré. | Haute, S | relu |
| **Recherche : accents, ligatures, et pas le nom de fichier** ([K9](https://github.com/Crocmagnon/reader-kobo/issues/269)) | « coeur » ne trouve pas « cœur » ; « 42 » trouve des livres au hasard, par leur nom de fichier. | La même normalisation que la X4 Pro. | « Etat », « coeur », « l'ete » trouvent ; « 42 » et « epub » ne trouvent que de vrais titres. | Haute, S | relu |
| **Dire quand un téléchargement a échoué, et vérifier le fichier** ([K10](https://github.com/Crocmagnon/reader-kobo/issues/270)) | Aucune trace, et l'écran dit « Synchronisé à… ». L'empreinte n'est pas vérifiée. | « Synchronisé à…, n à télécharger » (forme courte à trouver), la cause au journal, taille et sha256 vérifiés. | Tests : contenu faux, erreur HTTP. | Haute, S/M | relu |
| **Dictionnaire : première définition sans attente** ([K11](https://github.com/Crocmagnon/reader-kobo/issues/271), D7) | 8,8 s sur la Colour, 15,8 s sur la H₂O, à chaque lancement (mesures de la doc). | Un index lu sur disque, comme la X4 Pro ; s'il reste une attente, un écran de chargement animé et annulable. | Moins de 1 s sur la H₂O, mêmes résultats. | Haute, M | lu |
| **Réveil dans un livre : montrer le résultat de la synchro** ([K12](https://github.com/Crocmagnon/reader-kobo/issues/275)) | Au mieux « Wi-Fi connecté ». | Un bandeau de résultat, au moins en cas d'échec. | Scénario : réveil, serveur coupé, « Serveur injoignable ». | Moyenne, S | lu |
| **Revenir à l'ordre du serveur doit réordonner la liste** ([K13](https://github.com/Crocmagnon/reader-kobo/issues/276)) | Après un tri par titre, « Rank » ne change rien. | L'ordre du serveur, tout de suite. | Test : « Title » puis « Rank ». | Moyenne, S | relu |
| **Rouvrir la dernière collection après un redémarrage** ([K14](https://github.com/Crocmagnon/reader-kobo/issues/277)) | Retour à la racine. | Comme la X4 Pro. | Scénario : choisir, redémarrer, retrouver. | Moyenne, S | lu |
| **Reprendre les synchros automatiques après une pause** ([K17](https://github.com/Crocmagnon/reader-kobo/issues/274)) | Même défaut que X13 en Wi-Fi « Autorisé ». | La même règle que X13. | Test de la règle avec une horloge simulée. | Moyenne, S | relu |
| **Vérifier les mises à jour une fois par jour au plus, et toujours à la demande** ([K18](https://github.com/Crocmagnon/reader-kobo/issues/273), D4) | Une fois par heure au plus. | Le rythme de X12 ; la vérification du menu reste immédiate. | Tests avec une horloge simulée. | Moyenne, S | relu |

### Méthode : attraper les régressions avant toi

| Dépôt | Issue | Constat | Ce qu'on veut | Réussite | Valeur, taille |
|---|---|---|---|---|---|
| xteink | **Lancer les scénarios reader-hub du simulateur en CI** ([X14](https://github.com/Crocmagnon/reader-xteink/issues/128)) | 11 groupes de scénarios, seulement en local. L'enchaînement de la question de position n'est testé que là. | Un job sur les PR de code, informatif puis requis. | 20 passages stables ; un bug introduit exprès rend la PR rouge. | Haute, M ; durée et mémoire sur GitHub inconnues |
| xteink | **Brancher ou supprimer les scénarios orphelins** ([X15](https://github.com/Crocmagnon/reader-xteink/issues/129)) | 13 scénarios ne sont lancés par aucune tâche, sans compter `boot` et `fail`. L'un s'était cassé sans bruit (PR 124). | Chacun dans une tâche, ou supprimé. | Un contrôle échoue sur un scénario orphelin, sauf `fail`, qui échoue exprès. | Moyenne, S/M |
| xteink | **N'essayer sur l'appareil que ce que les outils ne voient pas** ([X16](https://github.com/Crocmagnon/reader-xteink/issues/142), D6) | Tout changement de firmware attend ton essai. | La règle de reader-kobo du 28/12. | Règle dans `AGENTS.md` et décision écrite. | Haute, S ; après X14 |
| hub | **Lancer les scénarios des clients quand l'API, les EPUB ou la pile locale changent** ([H1](https://github.com/Crocmagnon/reader-hub/issues/144)) | Le 31/12, reader-hub 137 a rendu rouges toutes les PR de reader-kobo ; son correctif (142) a cassé un scénario de reader-xteink. | Ceux de reader-kobo d'abord, ceux de reader-xteink après X14 et X15 (le scénario cassé par 142 est un orphelin). | Rejouer 137 échoue avant la fusion. | Haute, M |
| hub, puis clients | **Cas de synchro partagés par les deux clients** ([H2](https://github.com/Crocmagnon/reader-hub/issues/145)) | Chaque client a ses propres données de test. La règle de restauration, corrigée d'un côté, est restée fausse de l'autre. | Une dizaine de cas en JSON dans reader-hub : restauration, conflit, nouveau cycle, nouvelle version, réponse perdue. | Le cas « restauration » échoue sur reader-xteink avant l'issue 123. | Moyenne, M |
| xteink, kobo | **Notes de version avec la liste des changements** ([X17](https://github.com/Crocmagnon/reader-xteink/issues/143), [K15](https://github.com/Crocmagnon/reader-kobo/issues/278)) | Les notes ne disent pas ce qui change. | Les titres des PR depuis la version précédente. | La prochaine version les liste. | Moyenne, S par dépôt |
| kobo | **Scénarios pour la recherche et les notes en fenêtre** ([K16](https://github.com/Crocmagnon/reader-kobo/issues/279)) | Aucun scénario trouvé. | Un scénario court pour chacune. | Casser l'une des deux le fait échouer. | Moyenne, S/M |

**Total : 19 issues pour reader-xteink, 19 pour reader-kobo, 2 pour reader-hub**, plus l'issue 123, complétée. Les cinq dernières (X18, X19, K17, K18, K19) viennent des réponses de Gabriel.

### Ordre conseillé

1. **Pertes de données** : X1, X2, issue 123, K1, K2, K3 et K6.
2. **Filet de sécurité** : X14 et X15, puis H1. Les corrections suivantes en profitent.
3. **Le plus visible au quotidien** : X3 et K4 (apostrophes), X5, X7 puis X6, X18, X19, K7 à K11 et K19.
4. **Le reste**, au fil de l'eau.

Blocages, posés dans GitHub :

- X14 et X15 avant H1 (sa partie reader-kobo peut commencer avant) ;
- X14 avant X16 ;
- l'issue 123 et K2 avant H2 : sans elles, les cas partagés rendraient la CI d'un client rouge ;
- l'issue 123 avant X10 : les deux changent le format de `state.bin` ;
- X7 avant X6 : sinon « n en attente » oublierait les liens Readeck ;
- K8 avant K14, et K9 avant K16 ;
- toutes avant la [nouvelle comparaison](https://github.com/Crocmagnon/reader-hub/issues/146).

## Comparaison détaillée

« Voulu » : l'écart vient d'une décision écrite ou du matériel.

### Synchro : les données

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Requête, réponse coupée | Un seul envoi, réponse vérifiée en entier | Idem | Aucun |
| Nombre de documents | 1000 au plus | Sans limite | Voulu (mémoire) |
| Position : format | Chapitre et fraction de son texte | Idem, mais le texte n'est pas compté pareil : 0,5 % d'écart sur les livres de la pile locale, 4,6 % au pire (estimé) | Accepté |
| Position : enregistrement local | À chaque page | Toutes les 5 pages | Voulu |
| Position déjà envoyée | Jamais remplacée | Remplacée | K2 |
| Position inapplicable | Laissée en attente | Adoptée puis ignorée | K3 |
| Livre ouvert pendant la synchro | Protégé, question si une autre liseuse a avancé | Idem | Aucun |
| Nouvelle version d'un livre | Position gardée, annotations perdues | Tout est repris | X2 |
| Marquer « non lu » | Garde les annotations | Efface tout | K1 |
| Rouvrir un livre terminé | Reste « lu » | Repart au début | K6 |
| Restauration du serveur | Ancienne règle | La plus avancée gagne | Issue 123 |
| Adoption de la réponse | Avant les téléchargements, livres visibles un par un | Après tous les téléchargements | Écart gardé, voir plus bas |
| Fichier reçu | Taille et sha256 | Coupure seulement | K10 |
| Document retiré | Supprimé, sauf s'il est ouvert | Idem | Aucun |
| État local illisible | Mis de côté | Mis de côté | Aucun |

### Synchro : déclencheurs, Wi-Fi, veille

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Démarrage | Pas de synchro | Synchro complète si la bibliothèque reader-hub est choisie | Voulu |
| Ouverture de la liste, marquer lu | Synchro | Synchro | Aucun |
| Fermeture d'un livre | Si on revient à la liste reader-hub | Toujours | Mineur, la veille rattrape |
| Livre ouvert, à la main | Entrée de menu | Ligne dans les barres | Mineur |
| Veille | Si la dernière date d'1 h, s'il manque des fichiers ou s'il reste des envois ; 20 s ou 60 s | À chaque veille ; 20 s, sans téléchargement | Voulu |
| Bandeau de veille | Rien si la synchro ne part pas | Toujours | X6 |
| Réveil dans un livre | Synchro, début et résultat affichés | Synchro muette | K12 |
| Écran au réveil | Livre, liste reader-hub ou Accueil | L'écran quitté | Voulu (le réveil redémarre la X4 Pro) |
| Réveil sur une liste, puis livre ouvert | Aucune synchro ; ouvrir un livre arrête celle en cours | Aucune synchro ; celle en cours continue, sans poser la question si elle est automatique | X19, K19 |
| Modes Wi-Fi | Toujours allumé, Autorisé, Éteint | Idem | Aucun |
| Coupure sur inactivité | 3 min | 3 min | Aucun |
| Attente du réseau | 10 s par réseau | 45 s | Voulu |
| Batterie sous 20 % | Pas de synchro à la veille ni au réveil | Pas de garde-fou | Accepté |
| Pause | Survit à la veille, sans expiration | Perdue au redémarrage, sans expiration | X13, K17 |
| Batterie faible | Aucune alerte trouvée | Alerte sous 10 %, extinction sous 3 % | Accepté |
| Veille automatique | 10 min, réglable | 30 min dans le code, 5 min sur tes liseuses | Mineur |

### Mises à jour et diagnostic

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Vérification | À la main | Après une synchro, une fois par heure au plus | X12, K18 |
| Erreurs | Jeton, configuration et fichier corrompu distingués ; les autres erreurs du serveur donnent « Serveur injoignable » | Cas distingués | X8 |
| Version qui ne démarre pas | Retour arrière, sans message ; elle est reproposée | Retour arrière annoncé, plus reproposée | À joindre à X12 |
| Journal | `sync.log` sur la carte, causes sur le port série | `info.log`, tout y est | X11 |
| Accès à distance | Aucun | SSH et pilotage | Voulu (matériel) |

### Lecture

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Toucher | Seul le centre agit par défaut ; zones réglables | Bords, coins, haut et bas | Réglage de la X4 Pro |
| Appui long des boutons | Rien par défaut | Chapitre | Réglage de la X4 Pro |
| Lumière au bord de l'écran | Désactivée par défaut | Active | Réglage de la X4 Pro |
| Barre permanente | Batterie, chapitre, pages, % ; heure masquée | Heure, avancement, pages restantes | L'heure est un réglage |
| Portée des réglages | Globale | Globale | Aucun |
| Style du livre désactivé | Garde italique, gras, souligné, barré, exposants, petites capitales | Idem | Aucun |
| Répliques de dialogue, style désactivé | Espacées | Collées | Seulement si tu désactives le style sur la X4 Pro |
| Notes en fenêtre | Oui | Oui | Aucun |
| Liens web | QR code, « Ajouter à Readeck » | Idem | Aucun |
| Dictionnaire : vitesse | Index lu sur la carte | Index chargé en mémoire | K11 |
| Dictionnaire : apostrophes | Introuvable | Mauvaise fiche | X3, K4 |
| Surlignages | Copie du texte dans `My Clippings.txt` | Notes attachées, pas de copie | Voir plus bas |
| Recherche dans le livre | Absente | Complète | Voir plus bas |
| Images | JPEG, PNG, GIF ; gris | WebP et SVG en plus, plein écran, couleur sur la Colour | Voulu en partie |
| Fin de livre | Accueil | Retour à la liste | X5 |
| Livre illisible | Aucun message | Aucun message | X4, K5 |

### Hors du livre

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Accueil | Livres récents, puis entrées | La bibliothèque | Voulu |
| Groupes et collections | Deux listes déroulantes, avec le nombre | Dossiers, sans nombre | Voulu |
| Ordre du serveur | Suivi | Suivi | Aucun |
| Collection disparue | Repli sur le groupe | Liste vide | K8 |
| Dernière collection | Gardée après redémarrage | En mémoire seulement | K14 |
| Série | Absente | Affichée et cherchée | X10 |
| Statut | Texte et % | Ronds et barre | Accepté |
| Recherche | Partout ; sans accents ni ligatures | Dossier affiché ; accents en partie | X18, K9 |
| Appui long | Ouvrir, marquer lu, marquer non lu | Sous-menu « Mark As » | K7 |
| Tri sur l'appareil | Aucun | 12 critères | Voulu ; K13 |
| Couvertures dans la liste | Non | Oui | Voulu |
| Langue | Français ou anglais, au choix | Mélange fixe | K7 |

### Tests, CI et règles

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Format et lint | CI, requis | CI, requis ; mêmes tâches avant chaque commit | Mineur |
| Tests unitaires | 1700 en CI, dont 193 pour reader-hub | 718 en Rust et 88 en Python, en CI | Aucun |
| Bout en bout avec reader-hub | 11 groupes, **local seulement** | 37 scénarios, **CI et requis**, environ 6 min | X14 |
| Autres scénarios | Notes, dictionnaires, menus, USB : simulateur, en local | Menus et dictionnaire dans la même suite ; aucun scénario pour les notes ni l'USB | X14, X15, K16 |
| Vrai binaire émulé | Oui, avec mise à jour et retour arrière ; local | Non, paquet contrôlé seulement | Voulu |
| Mémoire et vitesse | Comparaison avant et après, à la main | Presque rien | Voulu |
| Boucle principale | Indirectement | 37 tests en CI | Voulu (code d'upstream) |
| Essai sur appareil | Toute PR de firmware | Ce que l'émulateur ne voit pas | X16 |
| Version de reader-hub testée | Le clone local, tel quel | `main`, à chaque passage | H1 |
| Notes de version | Pas de liste de changements | Idem | X17, K15 |

Comportements et endroit où ils sont testés :

| Comportement | reader-xteink | reader-kobo |
|---|---|---|
| Synchro, file, hors ligne | Unitaire en CI, bout en bout en local | Unitaire et bout en bout en CI |
| Question de position | Règles en CI ; enchaînement en local seulement | Unitaire et bout en bout en CI |
| Restauration du serveur | Unitaire, ancienne règle | Unitaire, nouvelle règle |
| Veille et réveil | Unitaire en CI ; scénarios et binaire émulé en local | Unitaire et bout en bout en CI |
| Livre fini par la lecture | Scénario orphelin | Bout en bout en CI |
| Mise à jour | Unitaire en CI ; parcours complet émulé en local | Par morceaux en CI, pas de parcours complet |
| Notes en fenêtre | Unitaire en CI, scénario local | Unitaire en CI |
| Recherche dans la bibliothèque | Scénario local | Aucun scénario trouvé |
| Batterie faible | Aucun | Boucle principale, en CI |

## Sans issue

**À régler sur la X4 Pro**, si tu veux les gestes de la Kobo :

- colonne gauche : page précédente ; colonne droite : page suivante ; coin haut droit : marque-page ;
- glissement au bord pour la lumière : activé ;
- appui long des boutons : chapitre ;
- heure affichée ; menu en barre d'outils.

**Écarté, et pourquoi :**

- **Copie des surlignages de la Kobo** quand le livre quitte la liseuse : l'issue 133 de reader-hub doit les synchroniser. À ajouter à sa conception : que deviennent les surlignages d'un document retiré.
- **Recherche dans le livre et image en plein écran sur la X4 Pro** : gros écart avec upstream, besoin pas encore vu.
- **Répliques collées sur la X4 Pro** : utile seulement si tu désactives le style du livre.
- **Adopter la réponse avant les téléchargements sur la Kobo**, et ne pas s'endormir pendant un gros téléchargement : gain faible au quotidien.
- **Alerte de batterie sur la X4 Pro, délais réseau, couvertures, langue des issues** : pas de gêne connue.

## Plus tard

- Pas de test pour le contrôle des versions de reader-kobo (`tools/release_check.py`) ; celui de reader-xteink se lance à la main.
- Le formatage avant commit n'est pas actif dans le clone de reader-xteink.
- Documentation périmée : `ecosystem.md` dit que les issues sont désactivées sur les deux clients, et demande encore un essai sur liseuse pour toute PR de reader-kobo.

## Non vérifié

- Tes réglages réels sur les liseuses.
- La fréquence des cas de perte : réponses perdues, nouvelles versions de fichiers, positions inapplicables.
- La tenue du simulateur de reader-xteink sur les machines de GitHub.
- Le coût en mémoire de X10 et X12.
- L'échec des apostrophes sur la X4 Pro, déduit du code.
