# Seconde comparaison de reader-xteink et reader-kobo

Date : 2027-01-01. État : choix fait, propositions 1 à 8, 10, 11 et 13 créées, pas 9 ni 12 ([reader-hub 153](https://github.com/Crocmagnon/reader-hub/issues/153), [reader-hub 154](https://github.com/Crocmagnon/reader-hub/issues/154) ; [reader-xteink 183](https://github.com/Crocmagnon/reader-xteink/issues/183), [reader-xteink 184](https://github.com/Crocmagnon/reader-xteink/issues/184), [reader-xteink 185](https://github.com/Crocmagnon/reader-xteink/issues/185) ; [reader-kobo 327](https://github.com/Crocmagnon/reader-kobo/issues/327), [reader-kobo 328](https://github.com/Crocmagnon/reader-kobo/issues/328), [reader-kobo 329](https://github.com/Crocmagnon/reader-kobo/issues/329), [reader-kobo 330](https://github.com/Crocmagnon/reader-kobo/issues/330), [reader-kobo 331](https://github.com/Crocmagnon/reader-kobo/issues/331), [reader-kobo 332](https://github.com/Crocmagnon/reader-kobo/issues/332)). Code lu : reader-xteink `12b978c6`, reader-kobo `3ee87152`, reader-hub `f8a08b9`. Suite de la [comparaison du 2026-12-31](2026-12-31-comparaison-liseuses.md) ([issue 146](https://github.com/Crocmagnon/reader-hub/issues/146)).

But : savoir s'il reste du travail pour que la X4 Pro et les Kobo offrent la même expérience, chacune reprenant ce que l'autre fait mieux.

**Méthode.** Cinq lectures indépendantes du code, une par domaine, puis relecture dans le code de chaque constat proposé en issue. Rien n'a été lancé : ni test, ni simulateur, ni liseuse. Chaque correction de bug commence donc par un test qui échoue. La preuve, dans la dernière colonne des issues proposées, est **relu** (retrouvé une seconde fois dans le code), **lu** (une seule lecture) ou **estimé** (déduit).

## Conclusion

- **Le travail de la première comparaison est fait.** Les écarts sont comblés dans le code, sauf deux en partie : le numéro de tome, cherché sur la X4 Pro seulement (X10), et les notes de version de la Kobo, prêtes mais jamais exercées (K15).
- **Aucune nouvelle perte de données** trouvée dans l'usage courant.
- **Mais aucune version de reader-kobo ne contient encore ces corrections.** La dernière, 2026.12.9, est le code comparé le 31/12 ; `main` a 32 commits de plus, dont K1, K2, K3 et K6. La X4 Pro a les siennes dans la 2027.1.1.
- **Il reste de petits écarts**, aucun grave : treize issues proposées, presque toutes petites. Le plus visible s'est inversé : c'est maintenant la X4 Pro qui mélange français et anglais.

> [!WARNING]
> Tant qu'une Kobo a la version 2026.12.9 ou une plus ancienne :
>
> - ne remets pas en « non lu » un livre annoté sur elle, d'où que ce soit ;
> - ne rouvre pas sur une Kobo un livre terminé qui est annoté sur une autre.

## Issues proposées

Celles que Gabriel a retenues sont créées (voir « État »). Taille : S (petite), M (moyenne), L (grande).

| Nº, dépôt | Issue | Ce qui se passe aujourd'hui | Ce qu'on veut | Réussite | Valeur, taille, preuve |
|---|---|---|---|---|---|
| 1, xteink | **Finir le français, avec les mots de la Kobo** | 189 des 727 textes manquent dans `french.yaml` et s'affichent en anglais ; 18 n'ont rien à traduire (« 50% », « +1 px »…) et une partie appartient à des fonctions masquées ou retirées (OPDS, extensions, Bluetooth) : le travail réel est plus petit. Visibles d'après le code : « Clip » dans la barre de sélection, « Clipping Removed », « Go to Passage », « System », « Connectivity », « Tap Zones », « Word Spacing »… De plus, « Rechercher » ouvre le dictionnaire sur la X4 Pro, mais fouille le livre sur la Kobo. | Traduire les textes visibles. « Dictionnaire » et « Surligner » dans la barre de sélection, avec une nouvelle clé pour le premier (`STR_LOOKUP` sert à plusieurs écrans). | Un contrôle échoue si un texte visible manque en français, avec une liste des textes exclus ; captures de la sélection et des réglages. | Haute, S/M ; relu ; visibilité déduite du code |
| 2, kobo | **Chercher dans le dictionnaire un mot déjà surligné** | L'appui long sur un surlignage ouvre un menu qui ne propose que la suppression et la note. L'appui très long ne fait rien. C'est le miroir de X9, corrigé sur la X4 Pro. | « Dictionnaire » dans ce menu, et l'appui très long qui ouvre la définition. | Scénario : surligner un mot, le chercher ; la définition s'affiche, le surlignage reste. | Moyenne, S ; relu |
| 3, kobo | **Afficher et chercher comme la X4 Pro : site d'un article, numéro de tome** | Un article qui a un auteur n'affiche que lui ; son site, pourtant enregistré avec l'état de synchro, n'arrive ni à la liste ni à la recherche : chercher le nom du journal ne le trouve pas. « saga 2 » ne trouve pas le tome 2, pourtant affiché « (Saga #2) ». | Le site affiché pour un article, le site et les auteurs cherchés, « série numéro » cherché. Attention à « Rechercher l'auteur », qui lit le même champ. | Mêmes cas dans les deux dépôts : site, auteur, « saga 2 », « Saga #2 ». | Moyenne, S ; relu |
| 4, kobo | **À l'ouverture d'un livre, montrer le résultat de la synchro** | Au mieux « Wi-Fi connecté », même si le serveur est arrêté ou refuse le jeton : on croit la position vérifiée. Le réveil, lui, montre le résultat (K12). | La règle du réveil : le résultat remplace « Wi-Fi connecté » ; rien hors réseau, en pause ou si la question de position s'affiche. | Scénario : ouverture, serveur arrêté, « Serveur injoignable ». | Moyenne, S ; relu |
| 5, kobo | **Un livre « non lu » seulement entrouvert reste « non lu »** | Ouvert puis fermé à la première page, il passe « en cours » sur cette Kobo seule ; reader-hub et la X4 Pro le gardent « non lu ». | Comme la X4 Pro et la spec : « en cours » commence à la première position après le début. | Test : ouvrir puis fermer au début, rien n'est envoyé et le livre reste « non lu » ; tourner une page le passe « en cours ». | Moyenne à basse, S ; relu |
| 6, xteink | **Un téléchargement raté n'est pas un échec de synchro** | Les positions sont parties, mais un seul fichier en échec affiche « Échec de la synchronisation ». Tant qu'il échoue, la vérification quotidienne des mises à jour ne part pas non plus. | « Synchronisé à…, n à télécharger », texte qui existe déjà ; la vérification a lieu. La cause reste dans `sync.log`. | Scénario avec un fichier en 404 : « 1 à télécharger », et la vérification part. | Moyenne à basse, S ; relu |
| 7, kobo | **Césure des livres dont la langue est notée `fra`** | La césure ne reconnaît que `fr` : un livre `fra` n'est pas coupé, et un livre sans langue l'est avec les règles anglaises. Le dictionnaire convertit déjà ces codes. | La même conversion pour la césure ; pas de règles anglaises pour une langue inconnue. | Test de mise en page : mêmes coupures avec `fr` et `fra`. | Moyenne à basse, S ; relu ; effet visible non constaté |
| 8, kobo | **Retirer « Ouvrir le dossier » pour un livre de reader-hub** | Ces fichiers sont tous dans le même dossier : l'entrée fait quitter la collection et montre tout, choix gardé au redémarrage. | La masquer, comme « Renommer » et « Supprimer ». | Test : le menu d'un livre synchronisé ne l'a pas. | Basse, S ; peut rejoindre la 3 ; relu |
| 9, xteink | **Dire où porte la recherche** | Pendant une recherche, le nom de la collection disparaît : « Aucun document ne correspond » peut se lire « nulle part ». | Le nom de la collection dans le titre : « “mot” · Articles ». | Le scénario `readerhub-browse` attend ce titre. | Basse, S ; facultative ; relu |
| 10, hub | **Pile locale : ne plus se disputer un port** | `dev/stack/up.sh` choisit un port libre, puis le service démarre plus tard ; une pile lancée en parallèle peut le prendre. Quatre CI de reader-kobo rouges sans raison les 30 et 31/12, relancées à la main. | Réserver les ports entre piles, ou réessayer avec un autre. | Test : deux piles forcées sur le même port démarrent toutes les deux. | Moyenne, S ; relu |
| 11, xteink | **Lancer en CI les 8 scénarios encore locaux** | `smoke`, `menus`, `usb-drive`, `highlight-delete`, `plugin-on-card`, `footnotes` et les deux `dictionaries` ne tournent qu'à la main, alors que la règle des essais s'appuie sur les scénarios. | Un groupe de plus dans le job existant ; durée à mesurer. | Remettre l'effacement d'un surlignage à l'appui long rend la PR rouge. | Moyenne, S ; relu |
| 12, xteink | **Tester ce qui marche déjà : « non lu » et livre terminé** | Aucun test trouvé pour « “non lu” garde les surlignages » ni pour « rouvrir un livre terminé ne change rien ». La Kobo les a. | Étendre `readerhub-mark-new`, ajouter la réouverture. | Casser l'un des deux comportements rend la PR rouge. | Basse, S ; facultative ; lu |
| 13, hub | **Écrire la règle commune après une restauration du serveur** | La spec ne dit pas comment renvoyer un « lu » ou un « non lu » que le serveur restauré a perdu. Elle se contredit aussi quand il est dans un cycle antérieur mais que sa révision dépasse celle de la liseuse : la Kobo renvoie sa position comme à jour, la X4 Pro adopte celle du serveur. Très rare. Devait suivre l'[issue 145](https://github.com/Crocmagnon/reader-hub/issues/145), fermée depuis. | La règle du statut suivie par les deux clients, et celle de la Kobo pour le cycle antérieur, dans la spec et les cas partagés ; la X4 Pro corrigée pour ce cycle. Après la fusion de reader-kobo PR 326. | Les deux clients passent les nouveaux cas partagés. | Moyenne, S/M ; relu |

> [!TIP]
> Recommandation : créer les issues 1 à 8, 10, 11 et 13 (la 8 dans la même PR que la 3), et laisser la 9 et la 12 de côté. Commencer par la 10, qui évite des CI rouges pour rien, puis la 1.

**À décider aussi : publier une version de reader-kobo.** Un tag publie une version immuable ; elle apporterait toutes les corrections aux Kobo et prouverait K15. Recommandation : dès que le statut après restauration (PR 326) est fusionné.

## Issues de la première comparaison : l'écart est-il comblé ?

X : reader-xteink ; K : reader-kobo ; H : reader-hub.

| Issue | Verdict | Ce qui diffère encore |
|---|---|---|
| 123, restauration du serveur | Comblé pour la position | Le statut est corrigé sur la X4 Pro, en cours sur la Kobo (voir « En cours ailleurs ») ; serveur à un cycle antérieur : proposition 13 |
| X1, vider le cache de lecture | Comblé | |
| X2, surlignages et nouvelle version | Comblé | |
| X3 et K4, apostrophes | Comblé | La Kobo montre deux fois la définition de « d'abord », « aujourd'hui » et « c'est » |
| X4 et K5, livre qui ne s'ouvre pas | Comblé | Même texte ; boîte sur la X4 Pro, bandeau sur la Kobo |
| X5, fin d'un document | Comblé | |
| X6, veille et position pas partie | Comblé | Pas de bandeau avec une image personnalisée ni en « Reprise rapide » |
| X7, liens Readeck comptés | Comblé | |
| X8, mise à jour « en préparation » | Comblé | |
| X9, appui long sur un surlignage | Comblé sur la X4 Pro | La Kobo a le défaut inverse : proposition 2 |
| X10, série | En partie | Affichage identique ; le numéro n'est cherché que sur la X4 Pro : proposition 3 |
| X11, causes dans `sync.log` | Comblé | Les questions de position restent sur le port série |
| X12, annonce de mise à jour | Comblé | Le retour arrière reste sans message dédié, et la version reste proposée dans les réglages |
| X13 et K17, pause de 4 h | Comblé | |
| X18, recherche dans la collection | Comblé | Rien ne dit où porte la recherche : proposition 9 |
| X19 et K19, position à l'ouverture | Comblé | La Kobo ne montre pas le résultat : proposition 4 |
| K1, « non lu » garde les annotations | Comblé | |
| K2, retour en arrière et réponse perdue | Comblé | |
| K3, position inapplicable | Comblé | |
| K6, rouvrir un livre terminé | Comblé | Livre « lu » sans position connue : dernière page sur la Kobo, début sur la X4 Pro |
| K7, français | Comblé | L'écart s'est inversé : proposition 1 |
| K8, collection disparue ou vide | Comblé autrement | Collection vidée à l'écran : la X4 Pro y reste, avec un texte qui l'explique |
| K9, recherche sans accents | Comblé | |
| K10, téléchargement échoué | Comblé sur la Kobo | La X4 Pro dit « Échec de la synchronisation » : proposition 6 |
| K11, première définition | Comblé autrement | Il faut avoir relancé `tools/install_dictionaries.py` sur chaque Kobo ; l'essai noté ne porte que sur la Sage |
| K12, résultat au réveil | Comblé autrement | Décision écrite : ni « Synchronisation… » ni « En pause » sur la Kobo |
| K13, ordre du serveur | Comblé | |
| K14, dernière collection | Comblé autrement | Gardée par son nom : perdue si elle est renommée (accepté) |
| K18, une vérification par jour | Comblé | Après un échec, la X4 Pro attend le lendemain, la Kobo la synchro suivante |
| X14, scénarios en CI | Comblé | Requis pour fusionner ; un bug introduit exprès l'a rendu rouge |
| X15, scénarios orphelins | Comblé | Huit ne sont lancés que par une tâche locale : proposition 11 |
| X16, essais sur l'appareil | Comblé | |
| X17, notes de version | Comblé | Vérifié sur la 2027.1.1 |
| K15, notes de version | En partie | Code en place, aucune version publiée depuis |
| K16, scénarios recherche et notes | Comblé autrement | La recherche testée est celle dans un livre ; celle de la bibliothèque n'a pas de scénario |
| H1, scénarios lancés depuis reader-hub | Comblé | Non requis par GitHub (voulu), mais par la règle « CI verte » |
| H2, cas de synchro partagés | Comblé | 15 cas, dans la CI requise des deux clients |

## Comparaison détaillée

« Voulu » : l'écart vient d'une décision écrite ou du matériel. Toutes les lignes du premier document sont reprises.

### Synchro : les données

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Requête, réponse coupée | Un seul envoi, réponse vérifiée en entier | Idem | Aucun |
| Nombre de documents | 1000 au plus | Sans limite | Voulu (mémoire), toujours vrai |
| Position : format | Chapitre et fraction de son texte | Idem, comptage un peu différent ; refuse un format inconnu | Accepté |
| Position : enregistrement local | À chaque page ; en file à la fermeture | Toutes les 5 pages ; relu à chaque synchro | Voulu ; voir « Vu, sans issue proposée » |
| Position déjà envoyée | Jamais remplacée | Idem ; marque reprise si rien n'est parti | Aucun (K2 comblé) |
| Position inapplicable | Laissée en attente | Idem, avec une ligne au journal | Aucun (K3 comblé) |
| Livre ouvert pendant la synchro | Protégé, question si une autre liseuse a avancé | Idem | Aucun |
| Nouvelle version d'un livre | Position convertie par le serveur, annotations transférées | Idem ; ancien décalage dans deux cas rares | X2 comblé ; reste accepté (ADR) |
| Marquer « non lu » | Garde les annotations | Idem | Aucun (K1 comblé) |
| Livre « non lu » entrouvert | Reste « non lu » | « En cours » sur la Kobo seule | **Nouveau**, proposition 5 |
| Rouvrir un livre terminé | Reste « lu » | Idem | Aucun (K6 comblé) |
| Restauration du serveur : position | La plus avancée gagne | Idem | Comblé (123) ; cycle antérieur : proposition 13 |
| Restauration du serveur : statut | Corrigé après le code comparé (PR 177 et 179) | En cours (PR 326) | Voir « En cours ailleurs » ; spec : proposition 13 |
| Adoption de la réponse | Avant les téléchargements | Après | Écart gardé, toujours vrai |
| Fichier reçu | Taille et sha256 | Idem | Aucun (K10 comblé) |
| Fichier manqué : texte | « Échec de la synchronisation » | « n à télécharger » | Proposition 6 |
| Document retiré | Supprimé avec ses surlignages, sauf s'il est ouvert ; texte gardé dans `My Clippings.txt` | Supprimé avec ses annotations, sans copie | Connu, reader-hub 133 |
| État local illisible | Mis de côté, repris du serveur | Idem | Aucun |
| Format d'état | Binaire versionné, relit 1 à 5 | JSON, champs absents tolérés | Mineur |
| Coupure pendant une écriture | Fichier temporaire et `.bak` repris au démarrage | Fichier temporaire, `fsync`, renommage ; plan confirmé par un fichier | Aucun |
| Liens Readeck en attente | Comptés, gardés jusqu'à la réponse | Idem ; envoi aussitôt | Mineur |

### Synchro : déclencheurs, Wi-Fi, veille

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Démarrage | Pas de synchro | Synchro complète si la bibliothèque reader-hub est choisie | Voulu |
| Ouverture de la liste, marquer lu | Synchro | Synchro | Aucun |
| Ouverture d'un livre | Synchro courte, 20 s au plus, sauf si la dernière date d'une minute ou moins ; début et résultat affichés | Idem sans téléchargement, réutilise la synchro en cours ; seul « Wi-Fi connecté » s'affiche | **Nouveau**, proposition 4 |
| Fermeture d'un livre | Si on revient à la liste reader-hub | Toujours | Mineur, la veille rattrape |
| Livre ouvert, à la main | Entrée « Synchroniser avec reader-hub » | Ligne dans les barres, qui montre aussi l'état | Mineur |
| Lien ajouté à Readeck | Attend la prochaine synchro | Synchro aussitôt | Mineur |
| Veille | Si la dernière date d'1 h, s'il manque des fichiers ou s'il reste des envois, liens compris ; 20 s ou 60 s | À chaque veille ; 20 s, sans téléchargement | Voulu |
| Bandeau de veille | Si une synchro part, ou s'il reste un envoi ; écrans couverture, sombre, clair et vide | Toujours | Comblé (X6) ; reste mineur |
| Réveil dans un livre | Début et résultat affichés | Résultat seulement, rien hors réseau | Voulu (ADR) |
| Écran au réveil | Livre, liste reader-hub ou Accueil | L'écran quitté | Voulu (le réveil redémarre la X4 Pro) |
| Réveil sur une liste, puis livre ouvert | Question posée | Question posée | Comblé (X19, K19) |
| Modes Wi-Fi | Toujours allumé, Autorisé, Éteint | Idem | Aucun |
| Coupure sur inactivité | 3 min ; aussitôt après une synchro d'ouverture ou de réveil | 3 min dans tous les cas | Mineur |
| Attente du réseau | 10 s par réseau, 20 s en tout livre ouvert | 45 s (20 s à la veille) | Voulu |
| Batterie sous 20 % | Pas de synchro à la veille, au réveil ni à l'ouverture | Pas de garde-fou | Accepté |
| Pause | 4 h, survit à la veille et au redémarrage | 4 h, perdue au redémarrage | Comblé (X13, K17) |
| Batterie faible | Aucune alerte trouvée | Alerte sous 10 %, extinction sous 3 % | Accepté |
| Veille automatique | 10 min, réglable | 30 min dans le code, 5 min sur tes liseuses (repris de la première comparaison) | Mineur |

### Mises à jour et diagnostic

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Vérification | Après une synchro de liste réussie, une fois par 24 h au plus ; immédiate dans Réglages | Après une synchro complète réussie, une fois par 24 h au plus ; immédiate dans le menu | Comblé (X12, K18) ; échec retenté le lendemain sur la X4, à la synchro suivante sur la Kobo |
| Annonce | « màj · » | « màj · », bandeau et version dans le menu | Mineur |
| Erreurs | 401/403, 500, 502, 503 et fichier corrompu distingués | Idem | Comblé (X8) |
| Version qui ne démarre pas | Retour arrière sans message dédié ; plus annoncée, encore proposée dans Réglages | Retour arrière annoncé, plus proposée | En partie, rare |
| Journal | `sync.log` sur la carte, causes comprises, 64 Ko plus un ancien ; questions de position sur le port série | `info.log`, tout y est ; archivé au lancement au-delà de 256 Ko | Comblé (X11) ; reste mineur |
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
| Répliques de dialogue, style désactivé | Espacées | Collées | Seulement si le style est désactivé sur la X4 Pro |
| Césure et langue | Désactivée par défaut ; `fra` reconnu | Toujours active ; `fra` non reconnu, anglais sans langue | **Nouveau**, proposition 7 |
| Sélection d'un mot | Rechercher, Clip, Marque-page | Dictionnaire, Rechercher (dans le livre), Annoter ; appui très long : dictionnaire | Mots à accorder, proposition 1 |
| Appui long sur un surlignage | La même sélection, plus « Supprimer » | Supprimer, note ; pas de dictionnaire | **Nouveau**, proposition 2 |
| Notes en fenêtre | Oui | Oui | Aucun |
| Liens web | QR code, « Ajouter à Readeck » | Idem | Aucun |
| Dictionnaire : vitesse | Index lu sur la carte ; indexation au premier usage | Index trié lu sur disque, si réinstallé ; attente annulable | Comblé (K11) |
| Dictionnaire : apostrophes | Mot entier, puis sans élision | Idem | Comblé (X3, K4) |
| Dictionnaire : mot introuvable | « Non trouvé » | Mots proches, puis « Aucune définition trouvée. » | Mineur |
| Dictionnaires interrogés | Un, choisi par langue | Tous ceux de la langue | Mineur |
| Surlignages | Copie du texte dans `My Clippings.txt` ; 1024 par livre | Notes attachées, pas de copie | Inchangé (reader-hub 133) |
| Marque-pages | Menu ou sélection | Coin haut droit | Réglage de la X4 Pro |
| Recherche dans le livre | Absente | Complète | Accepté |
| Images | JPEG, PNG, GIF ; gris | WebP et SVG en plus, plein écran, couleur sur la Colour | Voulu en partie |
| Fin de livre | « Fin du livre », puis la liste | Retour direct à la liste | Comblé (X5) |
| Livre terminé rouvert | Reste « lu », dernière position ; au début s'il n'y en a pas | Reste « lu », dernière position ; dernière page s'il n'y en a pas | Comblé (K6), sauf sans position |
| Livre illisible | « Impossible d'ouvrir ce livre. », boîte | Même texte, bandeau | Comblé (X4, K5) |
| Langue des textes du lecteur | Français avec des trous en anglais | Français | **Nouveau**, proposition 1 |

### Hors du livre

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Accueil | Livres récents, puis entrées | La bibliothèque | Voulu |
| Groupes et collections | Deux listes déroulantes, avec le nombre | Dossiers, sans nombre | Voulu |
| Ordre du serveur | Suivi | Suivi, et retrouvé après un autre tri | Aucun |
| Collection disparue | Repli sur le groupe, puis tout | Idem | Aucun |
| Collection vidée à l'écran | Reste, avec un texte ; repli au retour sur l'écran | Repli aussitôt | Mineur |
| Dernière collection | Gardée, par identifiant | Gardée, par nom | Accepté (renommage) |
| Série | « Titre (Série #2) », nom et numéro cherchés | Même affichage, nom seul cherché | Proposition 3 |
| Auteur ou site d'un article | Site affiché ; les deux cherchés | Auteur affiché ; le site n'est cherché que sans auteur | Proposition 3 |
| Statut | Texte et % | Ronds, barre et % | Accepté |
| Recherche : portée | Groupe ou collection affichés, sans le dire | Dossier affiché, visible | Proposition 9 |
| Recherche : normalisation | Accents, ligatures, ponctuation | Idem, sauf saisie contenant `. ? * ( )…` | Accepté |
| Appui long | Ouvrir, marquer lu, marquer non lu | Ouvrir le dossier, rechercher l'auteur, marquer lu, marquer non lu | Proposition 8 |
| Listes vides | Trois textes | Les mêmes, « sur la liseuse » | Aucun |
| Tri sur l'appareil | Aucun | 12 critères et « Rang » ; oublié au redémarrage | Voulu ; oubli mineur |
| Couvertures dans la liste | Non | Oui | Voulu |
| Langue | Français ou anglais ; le français garde de l'anglais | Français | Proposition 1 |

### Tests, CI et règles

| Sujet | reader-xteink | reader-kobo | Écart |
|---|---|---|---|
| Format et lint | CI, requis | CI, requis ; mêmes tâches avant chaque commit | Mineur |
| Tests unitaires | 1725 en CI | 830 en Rust, 89 en Python, en CI | Aucun |
| Bout en bout avec reader-hub | 18 groupes, CI et requis, environ 11 min | 40 scénarios, CI et requis, environ 4 min | **Comblé** |
| Cas de synchro partagés | 15, CI et requis | Les mêmes | **Nouveau**, aucun |
| Autres scénarios | Notes, dictionnaires, menus, USB, surlignage : 8, en local | Notes et recherche dans un livre en CI ; partage USB par la boucle principale et les scripts | Proposition 11 |
| Scénarios orphelins | Contrôle en CI | Sans objet : une seule liste, `SCENARIOS` | Comblé |
| Vrai binaire émulé | Oui, avec mise à jour et retour arrière ; local | Non, paquet contrôlé seulement | Voulu, toujours vrai |
| Mémoire et vitesse | Comparaison avant et après, à la main | Presque rien | Voulu (non réexaminé) |
| Boucle principale | Indirectement | 44 tests en CI | Voulu (code d'upstream), toujours vrai |
| Essai sur appareil | Ce que les outils ne voient pas | Idem | **Comblé** |
| Version de reader-hub testée | `main` ; la branche, sur une PR du hub | Idem | **Comblé** |
| Notes de version | Liste des PR, vérifiée sur 2027.1.1 | Code prêt, pas encore exercé | K15, à la prochaine version |
| Version publiée | À jour des corrections | 32 commits de retard | **Nouveau**, voir la conclusion |

Durée médiane du job de bout en bout : 10,9 min pour reader-xteink (14,3 au plus), 4,2 min pour reader-kobo (6,8 au plus).

Comportements et endroit où ils sont testés. « CI » : contrôle requis. « Non trouvé » : recherche par mots, pas une preuve d'absence.

| Comportement | reader-xteink | reader-kobo |
|---|---|---|
| Synchro, file, hors ligne | Unitaire et bout en bout, CI | Idem |
| Question de position | Unitaire et bout en bout, CI | Idem |
| Position demandée à l'ouverture | Unitaire ; `readerhub-book-open`, `-reopen`, CI | Unitaire ; `question_on_opening`, CI |
| Restauration du serveur | Unitaire et cas partagés, CI | Idem |
| Réponse perdue, nouveau cycle | Cas partagés, CI | Idem |
| Nouvelle version : position | Cas partagés, CI | Cas partagés ; `new_version_while_open`, CI |
| Nouvelle version : annotations | Unitaire et `readerhub-annotations`, CI | Unitaire, CI |
| « Non lu » garde les annotations | **Non trouvé** | Unitaire et boucle principale, CI |
| Rouvrir un livre fini | **Non trouvé** | Unitaire, CI |
| Position inapplicable | Unitaire ; `readerhub-cache-unplaced`, CI | Unitaire, CI |
| Cache de lecture vidé | `readerhub-cache-clear`, CI | Non cherché |
| Veille et réveil | Unitaire et bout en bout, CI ; binaire émulé en local | Unitaire et bout en bout, CI |
| Veille : envois en attente affichés | `readerhub-sleep-paused`, CI | `sleep_gives_up` et voisins, CI |
| Reprise 4 h après une pause | Unitaire, CI | Unitaire, CI |
| Livre fini par la lecture | `readerhub-finish`, CI | `finish_archives`, CI |
| Retour à la liste en fin de livre | `readerhub-end-of-book`, CI | `finish_archives`, CI |
| Livre illisible | `readerhub-broken-book`, CI | Boucle principale, CI |
| Téléchargement faux ou échoué | **Non trouvé** | Unitaire, CI |
| Liens Readeck en attente | Unitaire, CI | Unitaire ; envoi par `link_saved_to_readeck`, CI |
| Vérification de mise à jour | Unitaire ; `readerhub-update`, `-ota-refused`, CI | Unitaire, CI |
| Installation et retour arrière | Parcours complet émulé, **local** | Par morceaux, CI |
| Collection disparue, dernière collection | Unitaire ; groupe `view`, CI | Boucle principale, CI |
| Recherche dans la bibliothèque | Règle et écran, CI | Règle seulement, CI |
| Recherche dans un livre | Fonction absente | `search_in_book`, CI |
| Série | `readerhub-series`, CI | Mise à jour de la série, unitaire, CI |
| Dictionnaire : apostrophes | Unitaire, CI ; écran en local | Unitaire, CI |
| Notes en fenêtre | Unitaire, CI ; scénario **local** | Unitaire ; `note_in_a_window`, CI |
| Appui long sur un surlignage | En partie en CI ; parcours **local** | Non cherché |
| Batterie faible | Non trouvé | Boucle principale, CI |

## Écarts « voulus » ou « acceptés »

Tous tiennent encore, sauf un : la X4 Pro n'est pas vraiment en français (proposition 1).

- **Deux cas rares acceptés sur la Kobo** (ancien décalage après une nouvelle version) : la X4 Pro ne les a pas, car elle garde une fraction du texte avec la version du fichier. Les accepter reste raisonnable.
- **Batterie sous 20 %** : le garde-fou de la X4 Pro couvre maintenant aussi l'ouverture d'un livre. Dans ce cas, aucun message à l'ouverture ; la veille le dit s'il reste un envoi.
- **Deux décisions de reader-kobo se trompent sur la X4 Pro**, sans effet sur ce qu'elles décident. `position-partie` dit qu'elle allonge sa file hors ligne : seulement quand le serveur est injoignable, pas sans Wi-Fi. Celle de la recherche évoque une comparaison par débuts de mots : pas sur l'écran reader-hub.

## Vu, sans issue proposée

**Synchro et mises à jour**

- X4 Pro, plantage en pleine lecture : la page lue n'est pas encore en file. Pour la perdre, il faut aussi revenir par la liste et qu'une autre liseuse ait écrit entre-temps.
- Format de position inconnu : la Kobo le refuse, la X4 Pro l'appliquerait comme le format actuel. À traiter avant tout format 2.
- Lien « Ajouter à Readeck » : envoyé aussitôt sur la Kobo, à la prochaine synchro sur la X4 Pro. Plusieurs refus : la X4 Pro n'affiche que le premier.
- Réponse incomplète : « Échec de la synchronisation » sur la X4 Pro, « Serveur injoignable » sur la Kobo.
- Première veille hors de portée : « En pause · 1 en attente » sur la X4 Pro, « Synchronisation interrompue » sur la Kobo.
- Wi-Fi après une synchro d'ouverture ou de réveil : coupé aussitôt sur la X4 Pro, après 3 min sur la Kobo. À revoir si la batterie de la Kobo baisse plus vite.
- Retour arrière d'une mise à jour : la Kobo dit ensuite « reader-kobo est à jour », ce qui est inexact ; la X4 Pro n'en parle pas.
- Retour à un ancien firmware sur la X4 Pro : l'état plus récent est mis de côté, la file d'envoi avec lui.

**Lecture**

- Mot introuvable : « Non trouvé » sur la X4 Pro ; la Kobo cherche des mots proches (environ 2 s sur la H₂O, estimé, annulable).
- Surlignage à cheval sur deux pages sur la Kobo : semble possible, mais le texte enregistré pourrait être dans le désordre. Doute, non vérifié.
- X4 Pro, zone tactile réglée sur « Retour » : mène à l'Accueil, pas à la liste reader-hub.
- X4 Pro, fichier disparu de la carte : toujours sans message.
- Note illisible : « Note indisponible » sur la X4 Pro ; la Kobo saute à la cible du lien.

**Hors du livre**

- Kobo : tri et vue de la bibliothèque reader-hub oubliés à chaque redémarrage. À reprendre si Gabriel les change.
- Tout premier affichage : première collection sur la X4 Pro, tout sur la Kobo.
- Série sans numéro : « T (Saga) » sur la X4 Pro, « T » sur la Kobo.
- Recherche vide : liste entière sur la X4 Pro, « Recherche non valide. » sur la Kobo.
- Tri de la Kobo par titre ou auteur : « É » après « Z ».

**Tests et CI**

- X4 Pro : deux échecs instables (`readerhub-cancel`, `readerhub-offline`), verts à la relance, cause non cherchée. À surveiller.
- Cas partagés : rien sur une page lue pendant l'envoi, un livre ouvert pendant la synchro, ni un redémarrage (décision du 01/01).
- Contrôle des versions (`release_check.py`) : toujours sans test côté Kobo, toujours hors CI côté X4 Pro.

## En cours ailleurs

Statut « lu » ou « non lu » après une restauration de reader-hub : reader-xteink PR 177 et 179, fusionnées le 2027-01-01 après le code comparé, donc absentes de la version 2027.1.1 ; reader-kobo issue 307, PR 326 encore en brouillon. La spec et les cas partagés : proposition 13.

## Non vérifié

- Aucun test, simulateur ni liseuse lancé ; la visibilité des textes anglais de la X4 Pro vient du code, sans capture.
- Les réglages réels de Gabriel : langue, zones tactiles, césure, écran de veille, mode Wi-Fi.
- Si les dictionnaires ont été réinstallés sur la Colour et la H₂O (K11).
- La part de ses articles qui ont un site et un auteur, de ses livres notés `fra` ou sans langue, de ses séries numérotées.
- L'effet sur la batterie de la synchro à l'ouverture d'un livre.
- La X4 Pro réveillée câble branché : si elle prend ce réveil pour un démarrage, sa synchro ne part pas.
- Lignes de « Lecture » reprises du premier document après un simple contrôle : style du livre, dialogues, images, barres, notes en fenêtre, lumière au bord.
- Les versions installées sur les liseuses.
- La cause des deux échecs instables de la X4 Pro, et la durée qu'ajouteraient les 8 scénarios locaux à sa CI.
- Les preuves d'échec avant correction des cas partagés (reader-xteink PR 176, reader-kobo PR 321) : reprises de ces PR.
