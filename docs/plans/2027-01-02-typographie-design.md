# Typographie et mise en page communes aux deux liseuses

État : règles et rendus approuvés par Gabriel le 2 janvier 2027. Les valeurs ci-dessous sont figées, et
jouées par les cas partagés de `dev/typography-cases/`.

## But

Ouvrir un livre et retrouver une page de livre imprimé, pareille sur la Kobo et sur la X4 Pro, sans
rien régler par livre. Les articles gardent une mise en page d'article.

Aujourd'hui, sur la Kobo, il faut choisir entre deux défauts :

- **avec le style du livre**, les titres et l'alinéa sont ceux d'un livre, mais la taille choisie
  n'est pas respectée (« La Huitième Couleur » la réduit à environ 0,83) ;
- **sans**, la taille est respectée, mais les paragraphes sont espacés sans alinéa, les titres sont
  ternes et les pictogrammes de séparation partent à gauche.

La référence est le livre papier (photos de Gabriel) : alinéa court, aucun blanc entre paragraphes,
texte justifié avec césures, répliques en alinéa comme le reste, blanc ou pictogramme centré entre
les scènes.

## Objectifs

- La taille, la police et l'interligne choisis par le lecteur sont toujours ceux du texte courant.
- Le même fichier donne les mêmes décisions sur les deux liseuses : alinéa ou non, blanc ou non,
  centré ou non, taille relative. Les coupures de lignes et de pages peuvent différer.
- Ce que l'éditeur a voulu d'exceptionnel reste visible : titre, séparation, lettre, citation,
  petites capitales.

## Hors du sujet

- Reproduire la maquette exacte de l'éditeur.
- Un réglage par livre.
- Réparer les fichiers mal faits : on corrige le fichier (fait le 2 janvier pour le « È » de La Mort).

## Approches

| Approche | Pour | Contre |
|---|---|---|
| A. Style de l'éditeur, sauf taille et police du texte courant | La plus simple | Le rendu change d'un livre à l'autre : les Lupin ont alinéa et blancs |
| B. Profil « livre » fixe, style ignoré | Uniforme | Il faut deviner titres, séparations, lettres et poèmes |
| **C. Notre profil pour le texte courant, l'éditeur pour les exceptions** | Uniforme, et garde l'éditeur là où il compte | Il faut reconnaître le texte courant |

**Choisie par Gabriel le 2 janvier 2027 : C.**

## Livre ou article

Un document est un **article** si le manifeste de reader-hub lui donne la source `readeck` ou
`miniflux`. Tout le reste est un **livre**, y compris un EPUB copié à la main. Le manifeste envoie déjà
la source ; la X4 Pro doit apprendre à la lire et à la garder.

## Unités et valeurs par défaut

- Dans ce document, **1 em est la taille de police choisie par le lecteur** (la taille affichée, si la
  police n'existe pas dans la taille choisie), en pixels : la taille nominale, pas la hauteur des ascendantes ni l'interligne.
- Une longueur de l'éditeur est calculée selon CSS (en `em`, sur la taille du paragraphe), puis divisée
  par la taille de référence du chapitre. Une longueur absolue compte 16 px ou 12 pt pour 1 em du
  lecteur, sans cette division.
- Une marge que l'éditeur ne déclare pas vaut celle de CSS, la même sur les deux liseuses : 1 em en
  haut et en bas pour `p`, `blockquote`, `ul`, `ol` et `dl` (0 pour une liste dans une liste), 0 pour `div`
  et `section`. La Kobo met aujourd'hui 1,12 em entre les paragraphes, la X4 Pro 0. Exception à CSS : 0 aussi pour
  `pre`, comme aujourd'hui sur les deux.
- De même pour les titres, de `h1` à `h6` : taille 2, 1,5, 1,17, 1, 0,83 et 0,67 em ; marges du haut et du
  bas 0,67, 0,83, 1, 1,33, 1,67 et 2,33 em, sur la taille du titre.

## Reconnaître le texte courant d'un livre

Par chapitre (fichier de la spine), avant la mise en page, deux mesures pondérées par le nombre de
caractères, hors titres, listes, tableaux, code et notes :

1. **Taille de référence** : la taille calculée qui porte le plus de caractères. Si elle en porte moins
   de 500, elle est ramenée à 1 em quand elle le dépasse : une page qui n'a qu'un titre (« Première
   partie ») garde ainsi son grand titre, et un texte court mais petit revient à la taille du lecteur.
2. **Paragraphe dominant** : parmi les paragraphes non centrés, non alignés à droite et hors citation,
   on groupe ceux qui ont les mêmes marges (haut, bas, côtés, arrondies à 0,1 em), quel que soit leur
   retrait. Le groupe qui porte le plus de caractères donne les marges dominantes, arrondies à 0,1 em. Le chapitre est
   **avec alinéa** si au moins un quart des caractères du groupe ont un retrait positif.

Un groupe de moins de 500 caractères ne compte pas. Un chapitre sans paragraphe dominant (page de
titre, dédicace, chapitre tout en images) garde le style de l'éditeur, avec la taille de référence et
les bornes ci-dessous, mais sans le seuil de 0,5 em : ses blancs restent. Un retrait positif y vaut quand même 1,2 em, pour que l'alinéa ne change pas d'un
chapitre court à l'autre.

La mesure porte sur les 65 536 premiers octets du fichier XHTML décompressé, sur les deux liseuses. Un
bloc compte si sa balise fermante, `>` compris, finit au plus tard à cette limite, sinon il est ignoré en entier. Mesuré le 2 janvier 2027
sur la X4 Pro émulée : environ 2 ms par Ko, soit 130 ms au plus par chapitre, et 4 Ko de mémoire, rendus
avant la mise en page. Sur les quatre chapitres essayés, les 8 premiers Ko donnaient déjà le résultat du
chapitre entier. Le temps reste à confirmer sur une vraie liseuse.

Détails communs :

- **Caractères** : points de code du texte décodé, hors espaces et texte masqué.
- **Paragraphe** : bloc qui porte du texte et ne contient pas d'autre bloc (`p`, `div`).
- **Marges de côté** : celles du paragraphe et des blocs qui l'entourent, espacement intérieur (`padding`)
  compris, sans `html` ni `body`, dont les marges sont ignorées, en haut et en bas aussi. Une marge `auto` vaut 0, et la
  largeur (`width`, `max-width`) d'un paragraphe, d'un titre ou d'un bloc qui les entoure est ignorée. Un pourcentage se prend sur la largeur de
  la ligne, entre les marges du lecteur.
- **Image seule dans un bloc d'un livre** : centrée si le bloc l'est, par des marges `auto` ou en pourcentage.
- **Note** : bloc dont `epub:type` ou `role` contient « note ». Un `aside` sans cela n'en est pas une.
- **Tailles nommées**, table de CSS : `xx-small` 0,6, `x-small` 0,75, `small` 0,89, `medium` 1, `large` 1,2,
  `x-large` 1,5, `xx-large` 2 ; `smaller` 0,83 et `larger` 1,2 fois la taille du parent.
- **Défaut de CSS** pour `blockquote`, `ul` et `ol` : 40 px de côté, soit 2 em une fois bornés.

## Règles pour un livre

| Élément | Règle |
|---|---|
| Taille | Celle de l'éditeur divisée par la taille de référence, bornée entre 0,7 et 2. Le texte courant est donc à la taille du lecteur |
| Police, interligne | Ceux du lecteur. La police à chasse fixe du code reste |
| Alinéa | 1,2 em si le paragraphe a un retrait positif. Aucun si l'éditeur n'en met pas à ce paragraphe. Un retrait négatif est gardé, au plus 2 em, et la marge gauche vaut alors au moins ce retrait : la première ligne ne sort pas de la page |
| Blanc entre paragraphes | Pour chaque paragraphe, marge du haut et marge du bas séparément : celle de l'éditeur moins la dominante ; sous 0,5 em, aucune ; au plus 2 em. Puis fusion CSS habituelle entre voisins. Les blancs de scène restent, ceux des Lupin disparaissent |
| Bloc qui entoure des paragraphes (`div`, `section`) | Ses marges et espacements verticaux ont le même seuil et la même borne, sans soustraction |
| Marges de côté | Celles de l'éditeur, hors citations et listes, moins celles du paragraphe dominant : entre 0 et 2 em par côté. S'y ajoutent celles de chaque citation et de chaque liste qui entourent le paragraphe |
| Alignement | Centré et à droite : l'éditeur. Sinon le réglage du lecteur, justifié avec césures par défaut |
| Titres | Style de l'éditeur, dans les bornes de taille, jamais justifiés ni coupés par une césure, sans alinéa. Un titre fait de plusieurs blocs (`<h2><p>…`) reste un titre : entre ses lignes, les marges de l'éditeur, sans rien en retirer ni y ajouter. Gras et à gauche si l'éditeur ne déclare rien, comme en CSS. Marges du haut et du bas de l'éditeur, sans seuil ni borne ; celles de côté suivent la règle ci-dessus |
| Citation | Ses paragraphes suivent les règles ci-dessus ; ses propres marges de côté restent, sans rien en retirer, au plus 2 em par citation |
| Liste | De chaque côté, retrait de l'éditeur, entre 0 et 2 em par niveau. Au premier niveau, on en retire d'abord ce qui reste de la marge dominante après la règle des marges de côté : rien si le paragraphe ou un bloc (hors citation) qui entoure la liste la porte déjà, toute la marge si aucun ne la porte ; blancs de l'éditeur, sans alinéa ajouté |
| Code | Aligné à gauche, sans césure, dans les bornes de taille ; le reste comme aujourd'hui |
| Tableau, note | Comme aujourd'hui, dans les bornes de taille. Les marges de côté des blocs qui l'entourent suivent la règle des marges de côté, pour rester aligné avec le texte |
| Répliques | Des paragraphes comme les autres |
| Petites capitales, italique, gras, exposants, texte masqué, saut de page | L'éditeur |

**Chapitre sans alinéa** (livre technique ou pratique, parfois une préface) : 0,6 em de blanc entre
paragraphes, ou plus si la règle du blanc donne plus (séparation de scène). C'est une marge du paragraphe, en
haut et en bas : elle vaut aussi entre un paragraphe et le code ou le tableau qui le suit. Un paragraphe isolé que
l'éditeur met en retrait garde son alinéa de 1,2 em.

**Réplique** : paragraphe qui commence par un tiret (`—`, `–`, `―`, ou `-` suivi d'une espace), juste après un
paragraphe qui commence par un tiret ou un guillemet (`«`, `“`, `„`, `"`). Les 0,6 em ne s'appliquent pas entre
les deux, dans un livre comme dans un article ; un blanc de scène de l'éditeur reste, dans un livre.

Ces règles l'emportent aussi sur un `!important` de l'éditeur.

## Règles pour un article

Le style contenu dans le fichier est ignoré, attribut `align` compris, sauf ce qui porte du sens (italique, gras, exposants,
texte masqué), avec la règle déjà commune aux deux liseuses. Les articles déjà stockés sont donc
traités comme les nouveaux, sans changement dans reader-hub.

| Élément | Règle |
|---|---|
| Paragraphe | Pas d'alinéa, 0,6 em de blanc sauf devant une réplique, alignement et césures du lecteur |
| Police | Celle du réglage « Police des articles » (voir « Réglages ») |
| Informations en tête (`ul.info`) | Une ligne par élément, 0,85 em, sans puce, retrait, cadre ni blanc entre les lignes ; 0,6 em du lecteur autour |
| Titres | 1,5 em, 1,3 em, 1,15 em, puis 1 em ; en gras ; 1,2 em du lecteur de blanc avant, 0,5 em après (0,6 devant un paragraphe, par fusion des marges) ; à gauche ; aucun blanc entre les lignes d'un titre fait de plusieurs blocs |
| Liste | Retrait de 1,5 em, 0,3 em entre éléments, 0,6 em autour |
| Citation | Retrait de 1 em à gauche, 0,6 em autour, sans cadre ni fond |
| Code | Chasse fixe, 0,85 em, aligné à gauche, sans césure ni fond, 0,6 em autour |
| Image | Centrée, 1 px CSS = ppp / 96 pixels écran, largeur bornée à la page, sans cadre ; légende à 0,85 em dessous |

## Réglages

Les réglages actuels restent sur les deux liseuses dans un premier temps, comme repli (décision de
Gabriel, 2 janvier 2027) :

- « Style du livre » (Kobo) et « Style intégré » (X4 Pro) passent de deux à trois valeurs :
  **Automatique**, les règles de ce document, nouvelle valeur par défaut ; **Oui** et **Non**, les deux
  comportements d'aujourd'hui, inchangés sauf la police des articles ci-dessous. Le choix vaut aussi pour les articles.
- À l'installation, toutes les liseuses passent une fois à Automatique, quel que soit le choix enregistré.
- Retrait et espacement (X4 Pro) n'agissent que sur Oui et Non.

Leur retrait est une étape à part, que Gabriel décidera après usage. Les deux liseuses n'auraient alors
plus que taille, interligne, marges, police des livres, police des articles et alignement.

Les lettrines et le réglage des polices de l'éditeur (X4 Pro) restent comme aujourd'hui dans cette
version ; ce réglage est coupé pour les rendus, afin de comparer la même chose.

Un réglage s'ajoute sur les deux liseuses, **« Police des articles »** (décision de Gabriel, 2 janvier 2027 :
une police à empattement pour les livres, une plus discrète pour les articles) :

- **Noto Sans** par défaut. Le réglage actuel ne sert plus qu'aux livres ; sa valeur ne change pas à l'installation.
- La liste des polices est la même pour les deux réglages, et Noto Sans y est toujours. Sur la Kobo, elle est livrée
  avec l'application mais absente du menu d'aujourd'hui : elle s'y ajoute.
- Partout où le réglage actuel se change (page web de la X4 Pro comprise), les deux figurent, chacun sous son nom.
- Il vaut pour tout article (source `readeck` ou `miniflux`), quel que soit le réglage de style ci-dessus. Avec Oui, une
  police déclarée par le fichier garde la priorité qu'elle a aujourd'hui.
- Changer la police pendant la lecture d'un article modifie ce réglage ; pendant la lecture d'un livre,
  celui des livres.
- Si la police choisie n'est plus sur la liseuse, l'article s'affiche en Noto Sans. Le choix enregistré est
  gardé ou effacé comme aujourd'hui sur chaque liseuse.
- La taille, l'interligne et les marges restent communs aux livres et aux articles.
- Si la police n'existe pas dans la taille choisie (X4 Pro : Noto Sans en 12, 14, 16 et 18 pt seulement), le
  document s'affiche dans la taille disponible la plus proche, la plus petite à égalité. Le réglage ne
  change que si le lecteur choisit lui-même une taille : ouvrir un article ne modifie pas celle des livres.
- Sur la X4 Pro, seule Noto Sans est dans le firmware : une police à empattement pour les livres, comme Noto
  Serif, est un fichier sur la carte SD. Le temps de rechargement entre un livre et un article est à
  mesurer sur la liseuse.
- Aucun cas partagé ne le couvre, car la police n'y est pas mesurée : chaque liseuse a son propre test.

## Déroulement

1. Prototype jetable et rendus dans chaque dépôt, sur les mêmes fichiers et les mêmes passages.
   La Kobo ouvre la voie ; la X4 Pro mesure en parallèle le coût de la reconnaissance en mémoire et en temps.
2. Rendus côte à côte, avant et après. **Gabriel valide sur l'ordinateur.** Rien n'est installé avant.
   Fait le 2 janvier 2027.
3. Valeurs figées ici, puis cas partagés dans `dev/typography-cases/` : de petits chapitres, et pour
   chaque paragraphe le retrait, le blanc, l'alignement et la taille attendus en em. Chaque liseuse a
   un test qui les joue, comme pour `dev/sync-cases/`.
4. Code définitif, tests, relecture indépendante et CI dans chaque dépôt.
5. Avec l'accord de Gabriel, installation et essai court sur chaque liseuse, puis fusion.

Passages à rendre : La Mort, une séparation de scène et un début de chapitre de « La Huitième
Couleur » ; une page centrée de « Au Guet ! » ; un début de chapitre et un dialogue de « Arsène Lupin
gentleman-cambrioleur » ; une page de « Alfie » ; une page avec titre et code de « Lean TDD » ; un
article Readeck et un article Miniflux.

## Risques

- **Coût sur la X4 Pro.** Faible dans l'émulateur. Repli s'il est trop élevé sur la liseuse : reader-hub calcule la taille de
  référence et le paragraphe dominant, et les envoie.
- **Chapitre atypique** : une longue lettre en retrait devient le style dominant de son chapitre, et une
  préface sans alinéa a des blancs dans un roman qui n'en a pas. Accepté plutôt que de parcourir tout le
  livre, à revoir si un livre réel le montre.
- **Positions de lecture** : la mise en page change, pas le texte. Les positions, notes et surlignages
  doivent rester au même endroit ; à vérifier dans les tests des deux dépôts.

## Écarts acceptés entre les deux liseuses

Cas rares, sans cas partagé :

- **Bloc de texte flottant** (encart, `float: right; width: 40%`) : la Kobo garde sa largeur et ses
  marges de côté (au plus 2 em), et le texte coule à côté. La X4 Pro ne gère `float` que pour les lettrines : l'encart y prend toute la ligne.
- **Image seule dans un bloc à largeur réduite** (`width: 60%`) : la Kobo suit cette largeur, la X4 Pro ne la lit pas.
- **Image seule dans un bloc non centré** : la Kobo la laisse où l'éditeur la met (marges de côté d'au plus 2 em si le
  bloc n'a pas de largeur), la X4 Pro la centre toujours.
- **Marges du haut et du bas du code d'un livre** : au plus 2 em sur la Kobo, celles de l'éditeur sur la X4 Pro.
- **Marges de côté d'un tableau ou d'une note** : la Kobo borne ensemble les siennes et celles des blocs autour ; la
  X4 Pro garde les siennes telles quelles. Sur la Kobo, les marges `auto` et la largeur d'un tableau restent celles de
  l'éditeur.

## Plus tard

- Retirer « Style du livre », « Style intégré », retrait et espacement, sur décision de Gabriel.
- Séparation de scène sans style de l'éditeur (`***` non centré).
- Aligner les deux liseuses sur les lettrines et les polices décoratives de l'éditeur.
- Code à chasse fixe sur la X4 Pro : son firmware n'a pas de police à chasse fixe, le code y reste dans la
  police du lecteur. En ajouter une prend de la mémoire flash. Remis à plus tard par Gabriel le 2 janvier 2027 :
  [reader-xteink#197](https://github.com/Crocmagnon/reader-xteink/issues/197).
- Poèmes et théâtre, au-delà des marges gardées.
- Attribut `align` dans un livre : comme aujourd'hui sur chaque liseuse. Aucun des livres de référence n'en a.
- Citation mise en retrait par sa seule largeur (`width: 80%; margin: 1em auto`) : elle perd ce retrait.
- `rem` sur la X4 Pro quand `html` a sa propre taille (`font-size: 62.5%`) : la taille de référence ne le compense
  que si le texte courant est lui aussi en `rem` et porte au moins 500 caractères. Sinon, ce qui est en `rem` sort trop grand.
