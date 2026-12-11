[简体中文](README.md) | [English](README.en.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Español](README.es.md) | **Français** | [Deutsch](README.de.md) | [Português](README.pt.md) | [Русский](README.ru.md) | [العربية](README.ar.md) | [हिन्दी](README.hi.md) | [Bahasa Indonesia](README.id.md) | [Tiếng Việt](README.vi.md) | [ไทย](README.th.md)

# mibui-fusion — Plateforme de supervision SNMP

**Une plateforme de supervision SNMP où MIB/OID sont des citoyens de première classe.**

Intégration et collecte des équipements, déploiement et livraison de configuration des composants de supervision en double canal (systemd / Docker), déploiement en cluster, graphe de relations et synthèse de santé — de l'import d'une MIB fournisseur jusqu'à l'affichage des graphiques dans Grafana, sans écrire à la main une seule ligne de configuration de collecte. Les 29 composants enregistrés sont tous déployables (Topology Exporter et Redfish Exporter utilisent le canal systemd et sont enregistrés comme en attente de calibration en production) ; topology et redfish-exporter fonctionnent via systemd (artefacts officiels enregistrés et vérifiés par des déploiements réels ; aucune image Docker officielle n'existe, clôturé selon la politique).

[![GitHub stars](https://img.shields.io/github/stars/Oumu33/snmp-mib-ui?style=flat-square&logo=github)](https://github.com/Oumu33/snmp-mib-ui)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![Components](https://img.shields.io/badge/Components-29-7c3aed?style=flat-square)
![Config engines](https://img.shields.io/badge/Config%20engines-3-059669?style=flat-square)

![Graphe de relations](docs/images/graph.png)

*Graphe de relations (la page centrale) : un graphe de composants généré automatiquement à partir des déploiements réels, des liaisons et de l'état de collecte. Qui collecte qui, qui écrit dans quel stockage, et quelles liaisons sont inconnues — visible en un coup d'œil. L'inconnu n'est jamais peint en vert.*

## Comment ça marche

![Architecture](docs/images/architecture.svg)

1. **Intégrer et sélectionner** : enregistrer les équipements et les identifiants, importer les MIB fournisseurs. La sélection des OID repose par défaut sur l'analyse directe de la MIB ; le mappage sémantique ne fait qu'enrichir, jamais bloquer.
2. **Mesurer d'abord, générer ensuite** : l'assistant de configuration teste chaque OID sur l'équipement réel ; seuls les OID qui renvoient des valeurs sont sélectionnés. Les OID défaillants sont explicitement conservés ou écartés — s'ils échouent au test, aucune configuration n'en est générée.
3. **Générer la configuration** : trois moteurs génèrent snmp.yml et la configuration de scrape de vmagent en paire, selon la sélection et les liaisons. La destination d'écriture est inscrite dans la configuration elle-même, pas cachée dans les options de déploiement.
4. **Fusionner, livrer, déployer** : les configurations sont fusionnées, jamais écrasées. Les 29 composants enregistrés se déploient via systemd / Docker ; l'Agent de l'hôte ne fait qu'écrire les fichiers, recharger et rendre compte, commande par commande.
5. **Graphiques et synthèse** : le constructeur de panneaux configure automatiquement les graphiques selon la sémantique et les livre à Grafana ; la plateforme sonde en continu les composants et les sources de données et synthétise la vue d'ensemble et le graphe de relations.

## Captures d'écran

### Vue d'ensemble de la plateforme

![Vue d'ensemble de la plateforme](docs/images/overview.png)

*Compteurs globaux, panneaux de santé et déploiements/anomalies récents sur un seul écran, le tout synthétisé à partir de sondes en direct, avec l'horodatage des données en haut.*

### Graphe de relations

![Graphe de relations](docs/images/graph.png)

*Couche composants / couche topologie des équipements / couche de superposition ; chaque arête correspond à une liaison ou une relation de collecte réelle.*

### Assistant de déploiement

![Assistant de déploiement](docs/images/deploy-wizard.png)

*Choisir les composants, les versions, les hôtes et le mode, puis confirmer le fichier de configuration dans l'éditeur rendu avant de passer commande.*

### Assistant de génération de configuration

![Assistant de génération de configuration](docs/images/config-gen.png)

*Huit étapes jusqu'à la génération : résumé, résultats de validation et aperçu complet de snmp.yml sur un seul écran ; la livraison vient après l'enregistrement de la version.*

### Déploiement en cluster

![Déploiement en cluster](docs/images/cluster.png)

*Choisir les hôtes, attribuer les rôles et commander sur un seul écran ; l'état du groupe ne suit que la vérification en direct, et le rollback n'est marqué qu'après de vrais contrôles d'arrêt et de vidage.*

### Constructeur de panneaux

![Constructeur de panneaux](docs/images/panel-builder.png)

*Choisir une source de données et des équipements, cocher quelques métriques, et obtenir sur place de vrais graphiques (agrégat / top 10 / liste / mur d'état), puis les livrer à Grafana.*

> Politique d'allègement de l'interface : la documentation d'utilisation vit dans ce README ; l'interface ne garde que les opérations elles-mêmes, sans murs de texte explicatif — les pages ne conservent que les libellés de champs, les titres d'étapes et les astuces ⓘ à ouvrir au clic.

## Déploiement

### Option 1 : Docker (recommandé)

Un conteneur sert à la fois l'interface et l'API sur le port 3001 ; les données vivent dans le volume nommé `mibui-data`.

L'image est publiée sur Alibaba Cloud Container Registry (pratique pour les pulls depuis la Chine). Choisissez la commande selon l'architecture de votre machine et exécutez-la directement (pas besoin de cloner le dépôt) :

**x86_64 (amd64, PC / serveur typique) :**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-amd64
```

**ARM64 (Raspberry Pi / serveur ARM / Apple Silicon) :**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-arm64
```

Users in China can use the Alibaba Cloud mirror (`registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui`), x86_64 / ARM64:

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-amd64
```

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-arm64
```


Remarque : `latest` / `v3.0.0` sont des manifestes multi-architectures ; Docker tirera aussi automatiquement la bonne architecture. Les tags versionnés par architecture fonctionnent de même : `v3.0.0-amd64`, `v3.0.0-arm64`.

Ou utilisez compose (enregistrez ce qui suit sous `docker-compose.yml`, puis `docker compose up -d`) :

```yaml
services:
  snmp-mib-ui:
    image: evans743/snmp-mib-ui:latest
    container_name: snmp-mib-ui
    restart: unless-stopped
    ports:
      - "3001:3001"
    volumes:
      - mibui-data:/app/data
    environment:
      TZ: Asia/Shanghai
volumes:
  mibui-data:
```

Pour construire localement : clonez ce dépôt, commentez la ligne `image:` dans `docker-compose.yml`, décommentez `build: .`, puis `docker compose up -d --build`.

Ouvrez `http://<host>:3001`. Le premier lancement exécute un assistant en deux étapes : définir la clé maître → créer le compte administrateur, puis se connecter. Les données persistent dans le volume `mibui-data` (`/app/data` dans le conteneur, incluant `platform.db`, la clé maître `master.key`, les sauvegardes et les artefacts de déploiement) ; redémarrer/mettre à niveau le conteneur conserve les données. `docker compose down` conserve le volume ; seul `docker compose down -v` l'efface.

Variables d'environnement optionnelles (dans la section `environment` de `docker-compose.yml`) :

- `MIBUI_VERIFY_VM_BASE_URL` : URL de base de VictoriaMetrics (source de preuves pour les verdicts de déploiement), par défaut `http://127.0.0.1:8428` ; si VM tourne sur l'hôte, utilisez `http://host.docker.internal:8428`.
- `TZ` : fuseau horaire ; par défaut le réglage de l'image, `Asia/Shanghai` dans l'exemple compose.

Pour changer le port, modifiez le côté gauche de `ports` dans `docker-compose.yml` (par ex. `"8080:3001"`).

### Option 2 : Construire depuis les sources

Requiert Go 1.26 et Node 22.

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o server ./cmd/server && cd ..
mkdir -p run && cp backend/server run/ && cp -r backend/migrations backend/seed run/
mkdir -p run/configs && cp deploy/server.docker.yaml run/configs/server.yaml
cp -r frontend/dist run/web
cd run && MIBUI_WEB_ROOT=$PWD/web ./server
```

Ouvrez `http://<host>:3001` et accomplissez les mêmes deux étapes de premier lancement. Les données vivent dans `data/` sous le répertoire d'exécution (`platform.db`, clé maître, sauvegardes, artefacts) — sauvegardez tout le répertoire. L'adresse d'écoute, les chemins de données, etc. se règlent dans `configs/server.yaml`.

## Documentation des fonctionnalités

<details>
<summary><b>Documentation des fonctionnalités (cliquer pour déplier toutes les sections)</b></summary>

### Sommaire

- [Graphe de relations (/)](#sec-graph)
- [Assistant de déploiement (/deploy-wizard)](#sec-deploy-wizard)
- [Liaison de composants en un clic (étape configuration de l'assistant de déploiement)](#sec-links)
- [Gestion des configurations (/config-management)](#sec-config-management)
- [Assistant de génération de configuration (/config) — trois moteurs, huit étapes](#sec-config-gen)
- [Vue d'ensemble de la plateforme (/overview)](#sec-overview)
- [Centre de déploiement (/deploy-center)](#sec-deploy-center)
- [Déploiement en cluster (/cluster-deploy)](#sec-cluster)
- [Déploiement en groupe Nightingale (clé de composant : nightingale)](#sec-nightingale)
- [Hôtes et détail de l'hôte (/hosts)](#sec-hosts)
- [Équipements (/devices)](#sec-devices)
- [Enregistrement des composants et versions (étape 2 de l'assistant de déploiement)](#sec-components)
- [Prometheus (clé de composant : prometheus)](#sec-prometheus)
- [Categraf (clé de composant : categraf)](#sec-categraf)
- [Pack de panneaux Grafana des composants de la plateforme (livré automatiquement avec grafana)](#sec-grafana-pack)
- [Identifiants (/credentials)](#sec-credentials)
- [Bibliothèque MIB et arbre OID (/mib-library, /mib-oid)](#sec-mib)
- [Ressources de modèles (retiré)](#sec-templates)
- [Qualité de collecte (/quality)](#sec-quality)
- [Journaux (/logs)](#sec-logs)
- [Centre d'événements (/events)](#sec-events)
- [Audit (/audit)](#sec-audit)
- [Centre de tâches et détail de tâche (/tasks)](#sec-tasks)
- [Premier lancement (/setup)](#sec-setup)
- [Réglages (/settings)](#sec-settings)
- [Sauvegarde et restauration (page réglages)](#sec-backup)
- [Outil de remplissage des empreintes de version (commande d'exploitation)](#sec-version-tool)
- [Sources de données (page « Sources de données » du groupe Exploitation)](#sec-datasources)
- [Constructeur de panneaux (page « Constructeur de panneaux » du groupe Exploitation)](#sec-panel-builder)
- [Quatre couleurs d'état](#sec-states)

Chaque section est repliée par défaut ; cliquez pour la lire en entier.

<a id="sec-graph"></a>
<details>
<summary><b>Graphe de relations (/)</b></summary>



- Cliquez sur un nœud / une arête / un groupe d'hôtes pour les détails ; gris = état inconnu, et l'inconnu n'est jamais peint en vert.
- Les arêtes viennent d'enregistrements réels : les relations de déploiement des instances et les liaisons stockées par la « liaison de composants en un clic » forment le graphe automatiquement. Quand un pair est désinstallé ou que son adresse change, l'arête et la liaison sont marquées périmées avec une raison, jamais conservées en silence.

</details>

<a id="sec-deploy-wizard"></a>
<details>
<summary><b>Assistant de déploiement (/deploy-wizard)</b></summary>



- Six étapes : choisir les composants → choisir les versions → choisir les hôtes → mode de déploiement → fichiers de configuration → aperçu et commande. L'exécution du déploiement est ouverte.
- L'étape des versions utilise le VersionPicker de toute la plateforme : sélection dans une liste déroulante, aucun numéro de version saisi à la main. Les options sont les versions verrouillées avec preuves dans le registre des versions (version + source officielle + sha256, alignées sur le registre prep) ; les ensembles vides sont montrés tels quels.
- L'étape de configuration montre la sortie complète de configgen, éditable via le canal de brouillon de la plateforme avec validation ; c'est la même ligne config_versions épinglée par la commande — le frontend n'assemble jamais sa propre copie.
- La clé d'idempotence de la commande est le hash du plan ; dry_run est un vrai contrôle préalable, execute est une vraie exécution.
- Mode modèle (case à cocher à l'étape hôtes) : ne choisir aucun hôte et générer une configuration « version modèle, non liée à un hôte » à partir des valeurs par défaut de la plateforme, pour prévisualiser/éditer d'abord le modèle. Les versions modèles ne peuvent pas être livrées directement ; l'activer efface les hôtes cochés, et cocher un hôte sort du mode modèle.
- Enregistrement des artefacts d'exécution : les composants systemd doivent enregistrer les artefacts locaux un par un (les chemins doivent être dans le répertoire d'artefacts de la plateforme) ; pour les composants en mode docker, l'image est l'artefact (vérifiée par rapport à l'empreinte verrouillée), aucun enregistrement nécessaire.
- Les commandes dry_run n'écrivent rien sur le disque (l'étape de configuration montre explicitement skipped) ; la réconciliation des hash sur disque apparaît dans le reçu de la commande execute.
- Étape composants : cocher un composant inclut automatiquement toutes les dépendances ; refuser les dépendances tout en les manquant est bloqué par l'API d'aperçu.
- Étape hôtes : seuls les hôtes intégrés sont sélectionnables ; les hôtes non intégrés/retirés sont bloqués.
- Étape mode : par composant, choisir systemd ou docker ; des modes différents signifient des plans différents. Les images Docker se déploient via compose par rapport à l'empreinte verrouillée. « Détecter Docker » sonde en direct et réécrit dans l'enregistrement de l'hôte, et les contrôles préalables au déploiement re-sondent.
- Étape aperçu/commande : les commandes d'installation portent la version fixée à l'étape de configuration — les composants non modifiés utilisent l'original généré, les modifiés utilisent le brouillon validé.
- L'étape composants est une grille de tuiles : tous les composants sur un écran (noms seulement), cliquez sur une tuile pour basculer ; les composants non enregistrés s'affichent comme des tuiles désactivées.
- Accélération du pull d'images (deux couches) : ① préfixe d'image (Réglages « Accélération du pull d'images », administrateur seulement) : le registre officiel est toujours le défaut et la source de vérité ; vous pouvez définir un préfixe de registre miroir, ou le laisser vide pour des pulls officiels directs. Avec un préfixe, les pulls essaient d'abord le préfixe et vérifient toujours par rapport à l'empreinte verrouillée (non-correspondance = rejet) ; si le préfixe échoue ou si l'empreinte ne correspond pas, retour automatique à la source officielle. La plateforme ne livre aucune adresse de miroir public intégrée. ② pré-chauffage de la commande : après la création d'une commande de déploiement execute, la plateforme pré-tire les images dont elle a besoin, par empreinte verrouillée, vers chaque hôte cible, de sorte que l'étape formelle de déploiement touche localement. Les résultats du pré-chauffage sont enregistrés dans les événements de tâche de la commande ; l'échec du pré-chauffage ne bloque pas la commande (l'étape formelle re-tire elle-même) ; les commandes de contrôle préalable dry_run ne pré-chauffent pas.

</details>

<a id="sec-links"></a>
<details>
<summary><b>Liaison de composants en un clic (étape configuration de l'assistant de déploiement)</b></summary>


- Les champs qui ont besoin d'une adresse de pair dans la configuration (le genre « prochain saut » dans le panneau droit de l'assistant) n'ont plus besoin d'être remplis à la main : sous le champ, « Lier un composant déployé » liste les pairs déjà déployés sur la plateforme (composant @ hôte + l'adresse complète qui sera écrite). Cochez-en un et cliquez sur « Enregistrer la liaison et réécrire la configuration » ; la plateforme assemble l'adresse à partir de l'hôte du pair et du port enregistré et réécrit la configuration en entier. Puis enregistrez le brouillon, validez et commandez comme d'habitude — sans toucher au fichier de configuration.
- Seuls les pairs en état de fonctionnement sont sélectionnables ; les pairs avec un état anormal ou des points de terminaison manquants (hôte sans IP de gestion, composant sans port enregistré) sont grisés avec des raisons. Champs à sélection multiple : écriture distante vmagent (plusieurs pairs, plusieurs options), storageNode de vminsert/vmselect (joints par virgule) ; le reste est à sélection unique.
- Les pairs liés sont listés sous le champ et peuvent être déliés un par un : après déliaison, la configuration est réécrite à partir des pairs restants ; tout délier restaure la valeur d'avant liaison.
- Les liaisons sont stockées et entrent automatiquement dans le graphe de relations (arêtes de liaison). Quand un pair change d'hôte/port ou est désinstallé, l'ancienne liaison est signalée « adresse changée / pair disparu » au lieu de pointer en silence vers l'ancienne adresse — re-cochez et enregistrez pour mettre la configuration à l'adresse actuelle.
- La liaison est par hôte unique : avec plusieurs hôtes sélectionnés dans l'assistant, déployez d'abord par hôte, puis liez dans un assistant à hôte unique.
- Champs actuellement liables : remote_write de vmagent/alloy (pairs vmauth, victoria-metrics, vminsert), sortie telegraf (victoria-metrics, vmauth), push promtail (loki, victoria-logs), storageNode de vminsert/vmselect (vmstorage).
- L'écriture distante vmagent est l'exception (liaison de type option) : vmagent n'honore que les options de démarrage et son analyseur de configuration de scrape rejette explicitement une section remote_write — la liaison est seulement stockée, le fichier de configuration est intact, et au déploiement docker la plateforme génère les options -remoteWrite.url à partir des liaisons dans les arguments du conteneur ; après avoir changé les liaisons, redéployez vmagent pour appliquer. L'état de liaison alimente le hash du plan, de sorte que re-commander après un changement de liaison n'est pas avalé par le rejeu idempotent. Sous le canal systemd, les options vmagent vivent dans le fichier d'unité ; cela suivra quand la génération d'unités rattrapera.
- Sous le canal docker, le -storageNode de vminsert/vmselect est de même rendu par la plateforme au moment du déploiement : la valeur liée si une liaison storageNode existe, sinon l'adresse joignable de l'hôte pair (<IP de gestion de l'hôte>:8400/8401) — plus le 127.0.0.1 injoignable dans le conteneur.

</details>

<a id="sec-config-management"></a>
<details>
<summary><b>Gestion des configurations (/config-management)</b></summary>


- Entrée autonome (groupe Exploitation) : les configurations de tous les composants déployés sont intégrées automatiquement, avec un inventaire complet au premier écran (hôte/composant/version actuelle/état de dérive/santé) ; les instances existantes peuvent être intégrées en un clic. Dérive « inconnue » signifie jamais livré ou non intégré (aucune version active à comparer). Les « cibles de liaison » dans la ligne sont les fichiers porteurs sur lesquels la vraie version est montée (cliquez pour gérer ; un porteur peut tenir plusieurs versions).
- Actions dans la ligne : voir l'historique des versions, livrer une version choisie, déclencher la réconciliation de dérive, adopter-et-confirmer (quand l'état de l'hôte diffère de la plateforme, voir d'abord le diff, puis décider de l'adopter comme version de plateforme ou d'écraser par livraison). La réconciliation de dérive ne compare que les hash des fichiers de l'hôte à la version active et marque — n'écrase jamais. L'adoption ramène le fichier actuel de l'hôte comme brouillon de plateforme qui devient la version active à la confirmation (bon pour le premier alignement après intégration).
- Cinq contrôles s'exécutent automatiquement avant la livraison : le hash du contenu correspond à l'objet validé, la version active n'a pas été changée par quelqu'un d'autre, confirmer les différences quand la base n'est pas la version active actuelle, double confirmation des changements de suppression de module/classe d'authentification, et la méthode d'application du composant est vérifiée. Tout échec bloque avec les raisons listées.
- Après la fin du canal de déploiement, l'état d'intégration est réécrit automatiquement — aucun enregistrement manuel.

</details>

<a id="sec-config-gen"></a>
<details>
<summary><b>Assistant de génération de configuration (/config) — trois moteurs, huit étapes</b></summary>



Les trois moteurs de collecte (SNMP, Telegraf, Categraf) partagent un assistant en huit étapes avec des étapes et des règles identiques ; seule la forme de la section d'écriture à l'étape 6 diffère :

1. **Choisir le moteur et les versions de composants** : choisissez le moteur (snmp / telegraf / categraf), puis le composant collecteur et la version (liste déroulante de versions = versions verrouillées dans le registre). Avec le moteur snmp, vmagent est coché automatiquement et verrouillé comme compagnon requis (snmp_exporter ne fait que traduire, vmagent fait le scrape) et ne peut pas être décoché.
2. **Choisir les équipements cibles** : sélection multiple d'équipements intégrés ; les équipements manquant les prérequis de génération sont grisés avec des raisons (pas d'identifiants, pas d'instance collecteur propriétaire, etc.) afin que les équipements défaillants ne glissent jamais dans la génération.
3. **Choisir les modules MIB** : les modules applicables sont listés à partir de l'union des catégories des équipements sélectionnés (applicabilité = registre sémantique × ensemble par défaut du type d'équipement ; lldp_neighbor est un spécial topologie, en opt-in ; le module ups ne s'applique qu'à device_type=ups ; les modules de niveau inventaire restent hors de l'ensemble de polling, mais snmp.yml les contient quand même en entier).
4. **Sélectionner les OID / colonnes de table** : le catalogue MIB est une projection du registre sémantique ; les modules hors table échouent fermés. Les tables sont sélectionnées par colonne, et ifName est toujours inclus. La sélection rapide par catégorie d'OID se trouve en haut (trafic d'interface / erreurs et pertes / état d'interface / CPU / capteurs de santé / système / inventaire / LLDP / UPS, alignée sur les familles sémantiques) ; cliquer une catégorie sélectionne/désélectionne toute la famille, synchronisée dans les deux sens avec la sélection par élément.
5. **Vérification en direct par élément** : chaque élément sélectionné est vraiment collecté (GET scalaire, walk de colonne de table plafonné à 20 lignes) ; seuls les éléments avec valeurs passent, les éléments défaillants sont écartés par défaut (ou explicitement conservés, marqués user_kept_after_failed_test) ; tout le test est journalisé en audit. Conditions de génération : chaque équipement×module a au moins 1 OID passé-ou-conservé et un ensemble de sélection enregistré ; des sélections en attente dans d'autres modules pour un équipement choisi bloquent tout cet équipement ; quand les instances collecteur propriétaires diffèrent entre équipements, le premier équipement gagne.
6. **Destination d'écriture et liaison** : « dans quel backend de supervision écrire » se décide ici, pas par les options de déploiement : choisissez la cible d'écriture dans la liste des sources de données (ou un pair déployé via la liaison en un clic), et la plateforme rend la section d'écriture dans la sortie — le moteur snmp rend le remoteWrite et les cibles de scrape de vmagent, telegraf rend [[outputs.*]], categraf rend [[writers]] ; sans sélection, il utilise le défaut du modèle (loopback mono-hôte). Les destinations de scrape et d'écriture sont toutes deux visibles et éditables dans la sortie.
7. **Générer la configuration** : par moteur, un brouillon config_versions est créé (status=generated, jamais directement active) : le moteur snmp génère snmp.yml + la configuration de scrape vmagent en paire (la validation de clôture de référence exige que l'instance exporter cible ait déjà le snmp.yml de ce module, donc snmp.yml d'abord) ; telegraf génère une configuration de collecte avec inputs.snmp ; categraf génère la section writers de la configuration principale plus la configuration externe du plugin porteur (conf/input.snmp/snmp.toml). Les brouillons peuvent être encore édités et validés dans l'assistant de déploiement.
8. **Livrer** : cinq contrôles avant livraison (hash du contenu, version active inchangée par d'autres, confirmation de différence hors base, double confirmation des changements de suppression/classe d'authentification, vérification de la méthode d'application), puis la porte de verrouillage de la matrice d'application. La configuration de scrape vmagent n'est pas écrasée en bloc — seules les sections de jobs gérées par la plateforme sont ajoutées/mises à jour (identifiées par job_name) ; tous les autres jobs existants sur la cible (y compris écrits à la main) sont conservés, le fichier sur place est sauvegardé avant livraison (5 derniers, en rotation), et la livraison ne compte comme appliquée qu'après validité YAML + rechargement réussi. Après application, le verdict du plan de données décide (chaque instance cible up + échantillons métier arrivant). Ordre de livraison (moteur snmp) : d'abord la configuration de scrape vmagent, attendre son application, puis snmp.yml ; la livraison inverse ou simultanée est bloquée. Les modules à cycle lent (échantillonnage ≥300s) obtiennent des fenêtres de verdict basées sur leur propre cycle, et la note de verdict dit « cycle lent en cours » — c'est une règle d'attente, pas un échec.

</details>

<a id="sec-overview"></a>
<details>
<summary><b>Vue d'ensemble de la plateforme (/overview)</b></summary>



- Un écran : compteurs en direct et listes d'anomalies pour hôtes/instances/commandes/dérive de configuration/sauvegardes, depuis GET /api/overview (agrégation réelle ; vide quand il n'y a pas de données, jamais fabriqué).
- La carte « dérive de configuration » saute à la page de gestion des configurations pour les détails.

</details>

<a id="sec-deploy-center"></a>
<details>
<summary><b>Centre de déploiement (/deploy-center)</b></summary>


- Le centre de déploiement ne fait que « progression + enregistrements » : la liste des commandes montre le numéro de commande, le type, la cible (hôte · composant), une barre de progression en direct (étapes x/y, se rafraîchissant automatiquement pendant le vol, même composant que la page cluster), le statut, et les heures de début/fin ; les actions de ligne sont seulement les détails d'étapes, réessayer l'étape échouée, et le rollback de toute la commande. Les commandes ne sont pas créées ici : mise à niveau/mise à jour de configuration/mise hors ligne passent par les actions au niveau instance dans l'enregistrement des hôtes, les installations par l'assistant de déploiement, et les sorties de configuration plus la réconciliation de dérive sont vues/lancées par hôte sur la page de détail de l'hôte.
- Livrer une version dont la matrice d'application est non vérifiée (pending_verify) renvoie 422.
- Rollback de toute la commande (« Rollback de toute la commande » sur la ligne de commande) : aperçu d'abord — par hôte et composant, la version/configuration à laquelle il reviendra et les raisons de ne pas revenir (pas de version précédente, changements ultérieurs, etc.) ; à la confirmation, une commande de rollback est créée et exécutée (POST /api/deploy-orders/:id/rollback). Une commande de rollback ne se rollback pas elle-même automatiquement.
- Mise à niveau avec configuration : lors de la création d'une commande « mise à niveau » d'instance dans l'enregistrement des hôtes, vous pouvez porter des choix de configuration — l'aperçu de mise à niveau liste les différences nouveau-contre-ancien modèle élément par élément ; cochez quelles différences reporter, les non cochées gardent les anciennes valeurs. Deux modes de comparaison : trois voies quand le rendu du modèle d'origine de la configuration actuelle peut être tracé (sépare les éditions manuelles des changements de modèle) ; deux voies sinon (liste chaque différence entre la configuration actuelle et le nouveau modèle, par défaut en gardant le contenu actuel). À la confirmation, la commande de mise à niveau est créée : la nouvelle configuration est écrite après l'échange du binaire et avant le démarrage de la nouvelle version, et ne devient active qu'après le passage des trois étapes de verdict ; tout échec d'étape réécrit d'abord l'ancienne configuration, puis restaure l'ancien binaire ; si la restauration échoue, une commande de rollback de toute la commande est créée automatiquement.
- Porte de sauvegarde pré-action : les commandes d'installation, de rollback de toute la commande, de cycle de vie et de mise à jour de configuration prennent une sauvegarde de plateforme (type « pre-action ») avant la création de la commande execute ; l'échec de sauvegarde rejette la commande purement et simplement (503 pre_action_backup_failed) — ne jamais exécuter dans un état défaillant. dry_run ne la déclenche pas.
- Mutex en vol de même instance : si le même composant sur le même hôte a déjà une commande d'installation/mise à niveau/désinstallation en vol (pas encore terminale), créer une nouvelle commande pour le même emplacement est rejeté (409 order_inflight_conflict, nommant la commande en vol) — les composants dépendants sont aussi dans la surface du mutex (par ex. pendant qu'une commande promtail est en vol, sa dépendance loki ne peut pas être retirée d'abord). Créez la commande après la fin de celle en vol ; resoumettre le même plan passe toujours par le rejeu idempotent et n'est pas un conflit ; les commandes dry_run ne participent pas.
- Repli modèle pour les premières installations sans configuration : quand une commande d'installation ne porte aucune version de configuration, les composants avec un modèle d'assistant obtiennent une configuration par défaut rendue par la plateforme, écrite et livrée (pour que les conteneurs ne bouclent pas en crash sur un fichier de configuration manquant). Si le fichier existe déjà sur l'hôte : identique octet par octet au modèle actuel → accepté comme présent ; un ancien rendu de modèle de plateforme non activé sous la gestion des versions de configuration → rafraîchi automatiquement au modèle actuel (reçu d'étape marqué template_refreshed) ; les configurations fournies par l'opérateur et les fichiers sous une version active ne sont jamais écrasés.
- Désinstallation/mise hors ligne (retrait) : le retrait d'instance passe par une commande de cycle de vie ; après le retrait, l'intégration de configuration sort en synchronie (marqué retiré dans la liste de gestion des configurations, plus dans la réconciliation de dérive).
- Rapport de déploiement : après l'achèvement de chaque commande, son rapport de déploiement (composant/hôte/version/résumé du résultat) peut être exporté depuis le centre de déploiement.
- Les chemins d'artefacts pour les commandes de cycle de vie sont requis au moment execute ; sha256 est calculé à la création de la commande et réconcilié avec l'empreinte verrouillée dans le registre des versions.
- Zone de recyclage (destinations de rollback) : le rollback de tout le groupe s'exécute par groupe sur la page de déploiement en cluster (avec le contexte de verdict de tout le groupe) ; la désinstallation/le retrait passe par « Hors ligne » sur la ligne d'instance dans l'enregistrement des hôtes (avec effacement optionnel des données aussi) ; le rollback de version de configuration s'exécute par version sur la page de gestion des configurations.
- L'aperçu du plan et la commande d'installation se font dans l'assistant de déploiement ; l'aperçu du plan n'est pas persisté, et cette page n'a pas de liste de plans historiques.
- Actions au niveau instance (lignes dépliées dans l'enregistrement des hôtes et le tableau des instances du détail de l'hôte) : chaque ligne a « Mise à niveau », « Mise à jour de configuration » et « Hors ligne » — la mise à niveau choisit une version cible dans le registre (désactivée avec une note « déjà la dernière » quand aucune version supérieure n'existe) ; la mise à jour de configuration choisit la cible de configuration et la version de cette instance à livrer ; hors ligne est une commande de désinstallation (avec effacement optionnel des données). Les trois créent des commandes via le moteur de commandes, puis sautent au centre de déploiement pour la progression.

</details>

<a id="sec-cluster"></a>
<details>
<summary><b>Déploiement en cluster (/cluster-deploy)</b></summary>



- Assistant par étapes pour construire un cluster (trois étapes, chacune revisitable, état préservé) : étape 1 choisir les hôtes (aucun hôte coché = impossible de continuer) ; étape 2 attribuer les rôles (composition par lignes de rôle : vmstorage/vminsert/vmselect/vmauth, cocher les rôles par hôte ; vmauth est obligatoire et coché par défaut sur le premier hôte ; conflits de ports signalés sur place) ; étape 3 régler les paramètres et confirmer la commande (nom du groupe, une version verrouillée pour tout le cluster, mode de déploiement/exécution, compte/mot de passe vmauth, confirmation d'échelle ; nombre de shards = nombre d'hôtes de stockage, facteur de réplication dérivé automatiquement — 2 quand les hôtes de stockage ≥2, 1 pour un seul hôte). Il n'y a pas d'étape modèle/profil : ce que vous voyez est ce qui est commandé ; après la commande, les commandes par nœud s'exécutent en un lot.
- vmauth est obligatoire : il atterrit avec le cluster en déploiement de tout le cluster ; il peut aussi être déployé seul comme instance normale pour que vmagent/vmalert le choisissent comme entrée remoteWrite. Après le déploiement de tout le cluster, vmauth s'enregistre automatiquement comme source de données, et le verdict du cluster ne passe au vert qu'après le passage d'écritures réelles et de requêtes réelles à travers lui.
- Tout le cluster, une commande : livraison de groupe = sous-commandes par nœud exécutées en un lot ; si un nœud du groupe échoue, tout le groupe n'est pas livré. Le rollback est une action « Rollback de tout le groupe » dans la liste des groupes (membres retirés un par un, données conservées). Après le déploiement, la plateforme exécute automatiquement un verdict de tout le cluster (ligne de groupe marquée « auto ») ; il peut aussi être ré-exécuté manuellement.
- Verdict du cluster = quorum en ligne + couverture complète des shards + facteur de réplication atteint ; si l'état d'un nœud est inconnu, tout le groupe n'est pas jugé sain (l'inconnu n'est jamais vert). Arrêter un nœud de stockage fait passer le verdict au non-vert et nomme les shards non couverts ; il revient au vert après récupération.
- Extension : les anciennes données ne se rééquilibrent pas automatiquement après l'ajout de nœuds de stockage ; l'extension a besoin d'une fenêtre manuelle. Avant la livraison, il y a une étape de « confirmation d'annotation d'extension » ; sans confirmation, l'API bloque avec 422.
- Isolation par groupe : chaque groupe a une base d'isolation (premier groupe 0, puis incrémentée) ; les ports se décalent par base (+100/groupe), les noms de conteneurs/répertoires/unités portent un suffixe de groupe, de sorte que plusieurs clusters peuvent coexister sur un hôte ; les groupes existants gardent la base 0, inchangée.
- Prérequis : les composants de cluster dans le registre (vmstorage/vminsert/vmselect/vmauth) doivent d'abord être entièrement enregistrés dans le registre des composants (seed) ; la page bloque avec une invite si l'un manque.
- Règles de paramètres : le facteur de réplication (-replicationFactor) se règle côté vminsert, ≤ nombre de shards ; nombre de shards = nombre de nœuds au rôle stockage, calculé automatiquement ; co-localisation = plusieurs rôles sur un hôte.
- Règles de champs de formulaire : version du cluster = les quatre composants verrouillés sur une version, choisie une fois ; canal de déploiement = un canal pour tout le groupe (docker ou systemd) ; mode d'exécution execute = livraison réelle, dry_run = contrôle préalable réel + lecture seule (rien n'atterrit sur les hôtes).
- Mise à niveau roulante de tout le cluster : « Mettre à niveau tout le groupe… » sur la ligne de groupe, choisissez une version cible, et tout le cluster roule nœud par nœud verrouillé sur une version (le nœud contenant l'entrée vmauth roule en dernier ; dans un nœud stockage→insert→select→auth). Chaque nœud doit passer la sonde avant d'avancer ; tout échec de nœud arrête le roulement et montre l'état de versions mixtes tel quel. Après un roulement arrêté ou terminé, « Rétrograder à la version d'avant mise à niveau » fait rouler tout le cluster en arrière à partir de l'instantané d'avant roulement. Un tour de verdict s'exécute automatiquement après la fin de la mise à niveau.

</details>

<a id="sec-nightingale"></a>
<details>
<summary><b>Déploiement en groupe Nightingale (clé de composant : nightingale)</b></summary>


- Nightingale n'utilise pas l'installation simple : les groupes doivent être créés via le point de terminaison de groupe (une commande d'installation nue est bloquée avec une invite à utiliser la création de groupe) — MySQL + Redis + Nightingale lui-même, trois services en une commande, vivant et mourant ensemble, rollback de tout le groupe.
- Paramètres du groupe : hôte cible, version, mode d'exécution (dry_run/execute), mot de passe administrateur (requis, ≥8 caractères, mot de passe par défaut officiel interdit — l'administrateur est créé avec ce mot de passe au premier lancement avec sémantique de changement forcé), mot de passe MySQL (optionnel ; généré par la plateforme et stocké comme profil d'identifiants), source de données VM (choisie explicitement dans la liste des sources de données, utilisée pour enregistrer la source de données de métriques de Nightingale dans le groupe).
- Les tables se créent automatiquement au premier lancement ; après le déploiement, la source de données VM s'enregistre automatiquement dans Nightingale (sélectionnable là directement pour les graphiques et les alertes). Le nom de groupe par défaut est host-<numéro d'hôte> ; créer un autre groupe sur le même hôte entre en collision sur le nom — changez le nom du groupe et réessayez.
- Le retrait passe par le rollback de tout le groupe : les trois services se retirent un par un et sont vérifiés arrêtés et vides avant que la marque « rollback effectué » n'atterrisse.

</details>

<a id="sec-hosts"></a>
<details>
<summary><b>Hôtes et détail de l'hôte (/hosts)</b></summary>


- L'intégration des hôtes, l'installation de Docker et l'état vivent ici ; les listes de commandes d'installation de Docker vont aux journaux de tâches et à l'audit.
- L'état des instances se rend tel que synthétisé à partir de quatre sources, tel quel ; l'audit peut être filtré par type d'objet host.
- La page des hôtes ne stocke que des références d'identifiants ; les profils d'identifiants sont gérés sur la page « Identifiants ».
- L'installation de Docker est une tâche de plusieurs minutes : après le retour du numéro de tâche, surveillez la progression et la queue du journal dans le centre de tâches ; creusez dans les étapes et les reçus via le centre de tâches par numéro de commande de déploiement.

</details>

<a id="sec-devices"></a>
<details>
<summary><b>Équipements (/devices)</b></summary>


- Import CSV : les lignes en erreur sont montrées une par une, jamais un échec silencieux de tout le lot.
- L'intervalle de collecte au niveau équipement est un défaut ; les intervalles réels tombent dans les niveaux trafic/état/santé/voisin aux couches ensemble de sélection et module.
- Limite : les actions d'équipement par lot POST /api/devices/batch n'ont pas de panneau sur cette page.
- La présentation actuelle est la liste minimale d'équipements ; pagination/filtrage/export CSV ne sont pas sur cette page.
- Activation SNMP en un clic via SSH (action de ligne « Activer via SSH ») : créez d'abord un identifiant SSH sur la page des identifiants (clé privée device_config_ssh / ssh_password), choisissez l'identifiant dans le tiroir et liez l'équipement → « Détecter la marque et l'état SNMP » (la sonde en lecture seule identifie automatiquement la marque ; empreinte de l'hôte enregistrée à la première vue, strictement comparée ensuite) → remplissez la communauté v2c ou l'utilisateur/authentification/chiffrement v3 plus le nom/emplacement/contact système → « Prévisualiser les commandes complètes » et vérifiez-les une par une (changer les paramètres exige une re-prévisualisation) → « Activer en un clic » (code de confirmation à haut risque) → écho par commande, arrêt sur erreur sans réessai, enfin un vrai GET SNMP sysDescr avec les nouveaux paramètres — seul un passage compte comme activé. Dix marques : Linux générique (net-snmp, installe automatiquement le paquet s'il manque, vérifié sur matériel réel), Huawei/Cisco/H3C/Juniper/Arista/Fortinet/MikroTik/Dell/HPE (commandes vérifiées ligne par ligne par rapport aux références de commandes officielles des fournisseurs ; les marques sans vérification sur matériel réel sont marquées « en attente de calibration en production » dans l'interface — vérifiez les commandes complètes sur un équipement de test avant l'usage en production). L'audit n'enregistre que les IDs d'identifiants et les hash de commandes, jamais les mots de passe.

</details>

<a id="sec-components"></a>
<details>
<summary><b>Enregistrement des composants et versions (étape 2 de l'assistant de déploiement « Enregistrement des versions »)</b></summary>


- La bibliothèque de composants a quitté la navigation de premier niveau : l'enregistrement des composants/versions/artefacts et la gestion des versions vivent dans le tiroir « Enregistrement des versions » à côté de l'étape 2 « Choisir les versions » dans l'assistant de déploiement ; l'ancienne adresse /components redirige vers l'assistant et ouvre ce tiroir. La vue d'enregistrement ne présente que l'enregistrement et les versions ; elle ne déploie pas directement.
- Politique de canal Alertmanager : actuellement e-mail / Webhook seulement (plafond de phase 1, autres canaux non intégrés) ; le titre du tiroir de composant n'énonce que son but, la politique de planification n'est enregistrée qu'ici.
- La gestion des versions suit VS-1 : changer la version par défaut = exactement un basculement + audit. La couverture du canal Docker et les empreintes d'images officielles sont dans le registre interne.

</details>

<a id="sec-prometheus"></a>
<details>
<summary><b>Prometheus (clé de composant : prometheus)</b></summary>


- Un composant d'extension de la plateforme, distinct de la configuration de scrape de vmagent : son propre fichier de configuration est prometheus-server.yml (la configuration de scrape de vmagent est prometheus.yml — pas de collision de nom) ; version par défaut v3.16.0, déployable via docker et systemd.
- Usage : dans l'assistant de déploiement, cochez prometheus comme n'importe quel composant → choisissez la version → choisissez les hôtes → choisissez le canal → éditez sa configuration à l'étape 5 (global/scrape_configs/remote_write/rule_files et autres sections de premier niveau) → enregistrez le brouillon et validez (il a une validation de configuration dédiée : les champs de premier niveau ou formes de section erronés sont nommés avec numéros de ligne) → créez la commande et livrez.
- Point de terminaison de santé /-/healthy (9090) ; après le déploiement, il s'enregistre automatiquement comme source de données (type Prometheus) et peut être choisi par la liaison grafana comme source de données de métriques ; vmagent peut écrire à distance dedans, après quoi la sonde sur la page des sources de données devrait montrer up.
- Remarque : les changements de configuration passent par des commandes de mise à jour de configuration (sauvegarde automatique avant commande ; l'échec de sauvegarde rejette la commande) ; les fichiers de règles référencés par rule_files doivent exister au chemin atterri sur l'hôte cible — c'est à vous.

</details>

<a id="sec-categraf"></a>
<details>
<summary><b>Categraf (clé de composant : categraf)</b></summary>


- Un composant formel : sélectionnable dans l'assistant de déploiement, canaux docker / systemd sur la même chaîne que les autres composants ; intervalle de collecte par défaut 60 secondes.
- L'étape de configuration de l'assistant écrit la configuration principale config.toml (modèle de plateforme) : [global] prend le nom d'hôte choisi, providers=["local"] ; [[writers]] par défaut le premier hôte :8428 — changez-le pour la vraie cible d'écriture ; la section [http] active l'écoute sur :20090, point de terminaison de santé /metrics (la règle de santé est enregistrée comme à vérifier jusqu'à ce que la sonde en direct la remplisse ; la plateforme ne prétend pas qu'elle est vérifiée).
- Les sections ibex et heartbeat de Nightingale ont besoin de l'adresse du serveur n9e, que la plateforme ne code pas en dur : les deux sections sont désactivées et l'adresse vide dans le modèle ; remplissez-les au besoin.
- La configuration du plugin SNMP est toujours produite par équipement sur la page « Génération de configuration » (conf/input.snmp/snmp.toml), une ligne séparée du déploiement du composant lui-même : sous systemd, la configuration du plugin atterrit dans le même répertoire que la configuration principale et se charge via le provider local ; sous docker, seul le fichier de configuration principale est monté aujourd'hui, et la configuration du plugin doit être placée dans le /etc/categraf/input.snmp/ du conteneur séparément (lacune connue).
- Les lignes de version (v0.5.24/v0.5.23/v0.5.22/v0.5.19) étaient toutes en attente de vérification à l'enregistrement ; les commandes ne s'ouvrent qu'après que digestfill a rempli les empreintes d'image/actif.

</details>

<a id="sec-grafana-pack"></a>
<details>
<summary><b>Pack de panneaux Grafana des composants de la plateforme (livré automatiquement lors du déploiement de grafana)</b></summary>


- Quand grafana est déployé avec une source de données de métriques liée, la plateforme génère le pack de panneaux « Composants de la plateforme » à côté du provisioning de la source de données, atterrissant dans le dossier Grafana « Composants de la plateforme » (livraison par provider de fichiers). Les panneaux d'équipements utilisent le canal de panneaux d'équipements de la page MIB ; les deux ne se mélangent jamais.
- Quels panneaux sont inclus dépend de deux choses : la forme du backend derrière la source de données de métriques (VictoriaMetrics mono-nœud / cluster VM / Prometheus) plus les composants fonctionnant sur le même hôte ou dans la même commande que grafana (vmagent/vmalert/prometheus) — composants manquants signifient panneaux manquants.
- Les panneaux référencent la source de données via la variable de tableau de bord DS_METRICS, jamais un uid ou une adresse codé en dur ; les uid portent le préfixe fixe mibui-plat-, et redéployer écrase le même uid. Les anciens fichiers dans le répertoire des panneaux sont effacés avant livraison, de sorte que les changements de composition (composant hors ligne, changement de forme du backend) ne laissent pas de panneaux périmés.
- Grafana sans source de données de métriques liée : tout le pack est sauté, la raison est écrite dans le détail de la commande de déploiement, et la commande n'est pas bloquée. Pour que les panneaux tracent des courbes, les /metrics propres de ces composants doivent déjà être scrapés dans la source de données choisie.

</details>

<a id="sec-credentials"></a>
<details>
<summary><b>Identifiants (/credentials)</b></summary>


- Profils nommés ; clair en entrée, chiffré au repos, masqué en sortie ; changez un profil une fois et chaque référence suit.
- Rotation (ligne de profil « Rotation ») : rotation à état en trois étapes — d'abord tester la connectivité avec le nouveau mot de passe contre les équipements/instances référençant le profil ; ne basculer les références qu'après le passage du test, en gardant l'ancien mot de passe 24h pour un rollback en un clic ; si le test échoue, rien ne bascule et les objets en échec sont nommés. Toute la rotation est auditée. Les éditions simples (hors rotation) prennent effet immédiatement sans test — utilisez la rotation pour les identifiants importants.
- Les identifiants SNMP sont en lecture seule dans toute la plateforme ; les mots de passe v3 sont des charges utiles d'emplacements secrets (#auth/#priv n'enregistrent que les emplacements de clé).
- Les communautés d'écriture / permissions d'écriture ne peuvent pas être profilées ; une chaîne de communauté est un matériau en lecture seule et n'est jamais réaffichée après profilage.
- Lors de l'édition d'un profil, laisser secret/mot de passe vide garde la valeur actuelle ; les clés privées SSH prennent le texte PEM OpenSSH complet ; les mots de passe SSH sont un pis-aller — préférez les clés privées ; les identifiants api_token ne supportent pas la rotation à état, éditez le profil directement.
- Inspection des identifiants = un seul GET sysUpTime.0 à chaque équipement référençant le profil ; les changements de classification sont audités.

</details>

<a id="sec-mib"></a>
<details>
<summary><b>Bibliothèque MIB et arbre OID (/mib-library, /mib-oid)</b></summary>


- Les paquets MIB doivent passer trois validations — syntaxe, complétude des IMPORTS, définitions d'objets ; les paquets échoués n'entrent jamais dans l'arbre OID. L'arbre OID ne projette que les paquets vérifiés et les seeds prédéfinis ; la provenance de sélection est vendor_mib | rfc | measured.
- Import de bibliothèque MIB : fichiers libres via POST /api/mib-packages, paquets zip via POST /api/mib-packages/import ; marques vérifiées par plage de numéro d'entreprise (Huawei 2011 / H3C 25506 / Cisco 9).
- La liste noire garde contre les tables énormes / walks de tout l'arbre (les racines de sous-arbre à mib-2 et en dessous sont toujours bloquées) ; les tests en direct à point unique utilisent les identifiants du profil d'équipement (pas de remplissage manuel), et les classifications d'échec pour OID erronés/coups de liste noire sont enregistrées telles quelles.
- Téléverser un paquet MIB = re-téléverser une nouvelle version à la mise à niveau ; les anciennes versions sont conservées. L'arbre OID est construit à partir des résultats de compilation, distinguant scalaires/tables avec INDEX montré segment par segment ; le suffixe d'instance scalaire .0 est toujours présent.
- Avec une bibliothèque MIB vide, importez des fichiers ci-dessus (.mib/.my/.txt ou .zip), ou enregistrez un répertoire via « Scanner la source » — le scan prévisualise d'abord et n'ingère qu'après confirmation ; cliquez sur une carte de paquet de version pour les détails au niveau fichier et les lacunes.

</details>

<a id="sec-templates"></a>
<details>
<summary><b>Ressources de modèles (retiré)</b></summary>

- La page ne faisait qu'enregistrer, jamais rendre, avec zéro référence au système de modèles de génération de configuration/assistant ; l'entrée de barre latérale et la page sont supprimées. Les tables de registre backend et les API restent telles quelles (0 lignes) ; la restaurer nécessite un nouveau projet.

</details>

<a id="sec-quality"></a>
<details>
<summary><b>Qualité de collecte (/quality)</b></summary>


- Câblé à GET /api/quality/silent-devices et POST /api/health/synthesis/run ; le silence est jugé comme la synthèse à quatre sources « source 4 fraîcheur des données » = down.
- Règle : consommer le dernier tour de synthèse à quatre sources, pas de jugement séparé ; une liste vide ≠ pas de silence — sans enregistrement de synthèse, available=false et un tour de synthèse de santé doit d'abord s'exécuter.
- Instance de composant silencieuse = déployée avec le plan de données source-3 down (up=0 en continu au-delà des cycles seuils) ; les indices de séries manquantes réutilisent le sélecteur déjà prouvé pendant la synthèse (Detail.selector + samples=0), pas de second jugement par requête.
- Limites : cas spécial de chute du nombre d'échantillons >30%, cas spécial de retour en arrière sysUpTime avec classification d'échec structurée, et planification périodique en arrière-plan ne sont pas encore câblés.

</details>

<a id="sec-logs"></a>
<details>
<summary><b>Journaux (/logs)</b></summary>


- Câblé à L1 POST /api/logs/search (plateforme / déploiement / tâche, fenêtre temporelle ≤90 jours, niveau, AND multi-termes, page_size ≤500, curseur keyset) ; garde-fous de scan plateforme≤20000 / déploiement≤2000 / tâche≤20000.
- Limite (WP-08) : le sharding mensuel syslog des équipements et FTS5 ne sont pas encore câblés ; les filtres device_id / group_id / severity_max / facility / program ne sont pas supportés pour le moment.

</details>

<a id="sec-events"></a>
<details>
<summary><b>Centre d'événements (/events)</b></summary>


- Filtrage et pagination en lecture seule ; l'API marquer-comme-lu est hors du contrat actuel. Les champs de filtre correspondent aux paramètres API : kind (type d'événement, par ex. deploy_failed), severity (info/warn/error), read, from/to (fenêtre temporelle).
- Le côté lecture ne lit que platform_events (déploiement/sauvegarde/santé et autres événements de plateforme), strictement séparés des rapports de remplissage Agent (agent_events), des flux de tâches (task_events) et des Traps SNMP. Câblage des producteurs : moteur de déploiement (une ligne par échec réel de commande), sauvegarde (une ligne chacune pour succès/échec), synthèse de santé (une ligne par tour terminé).

</details>

<a id="sec-audit"></a>
<details>
<summary><b>Audit (/audit)</b></summary>


- Les journaux d'audit sont en ajout seulement : l'API de requête n'a pas d'entrée update/delete, et cette page n'a pas d'entrée d'édition.
- Portée enregistrée : création de commandes et transitions d'état, livraison et adoption de configuration, profilage/rotation/inspection d'identifiants, retrait d'instance et rollback de tout le groupe, confirmations d'opérations à haut risque, armement de sauvegarde et restauration, connexion et changements de compte — toutes les opérations d'écriture entièrement auditées (qui, quand, sur quel objet, ce qui a été fait, résultat).
- Usage : filtrez par type d'objet (par ex. host / deploy_order / credential) et action, paginez en arrière dans le temps ; exportez le résultat du filtre actuel pour conservation ou livraison d'audit. L'audit est une surface de preuves en lecture seule : aucune opération métier sur la page ne réécrit les lignes d'audit existantes.

</details>

<a id="sec-tasks"></a>
<details>
<summary><b>Centre de tâches et détail de tâche (/tasks)</b></summary>


- Les tâches sont mises en file par le moteur d'exécution ; au redémarrage de l'exécuteur, la réconciliation de démarrage juge les tâches restantes jusqu'aux états terminaux ; source d'événements task_events (seq monotone), la reconnexion remplit par last_seq.

</details>

<a id="sec-setup"></a>
<details>
<summary><b>Premier lancement (/setup)</b></summary>


- Deux étapes : définir la clé maître de la plateforme → créer le compte administrateur. Les autres fonctionnalités sont indisponibles jusqu'à l'achèvement des deux ; ensuite cette entrée d'assistant se ferme définitivement et vous atterrissez sur la vue d'ensemble.
- Le texte clair de la clé maître n'est montré qu'une fois : exportez-la et enregistrez-la immédiatement, stockée séparément des sauvegardes ; la perdre rend les identifiants irrécupérables.

</details>

<a id="sec-settings"></a>
<details>
<summary><b>Réglages (/settings)</b></summary>


- Opérations d'écriture câblées : créer une sauvegarde POST /api/backups, armement de restauration POST /api/backups/:id/restore (arrêter-et-échanger les fichiers), création/édition/désactivation de compte POST/PUT/DELETE /api/users.
- Code de confirmation d'opération à haut risque (la carte « Code de confirmation d'opération à haut risque » sur la page des réglages) : en mode sans connexion, les opérations à haut risque telles que le retrait, le rollback de tout le groupe, le rollback de configuration et la restauration de sauvegarde exigent un code de confirmation secondaire (gardant contre les appels erronés par script). Le code est configuré côté serveur par le déployeur (MIBUI_DANGER_CONFIRM_CODE) ; le saisir sur la page des réglages ne le garde que dans cette session de page (effacé à la fermeture), et il est joint automatiquement lors de l'exécution d'opérations à haut risque.
- Règle de restauration de sauvegarde : restauration = arrêter-et-échanger les fichiers. L'API vérifie sha256, prend automatiquement une sauvegarde pré-restauration, génère le script de restauration et définit l'état de restauration en attente ; l'échange de fichiers et le redémarrage sont faits par le script pendant l'arrêt. Le fichier de clé maître n'est pas emballé dans les sauvegardes (le déchiffrement des identifiants après restauration dépend de la clé maître d'origine, qui doit être gardée séparément des sauvegardes).
- Sauvegardes planifiées (carte « Sauvegarde planifiée et répertoire de sauvegarde » de la page des réglages) : instantanés de la DB de plateforme à intervalles, ne gardant que les N derniers ; avec « sauvegarde automatique avant les actions majeures » activé, une sauvegarde est prise automatiquement avant la commande de déploiement / le rollback de toute la commande / l'exécution de désinstallation ; restauration en un clic = après armement, la plateforme échange automatiquement la DB au prochain démarrage (pré-sauvegarde automatique d'abord), et l'armement peut être révoqué (DELETE /api/backup-restore/pending). Trois règles de sauvegarde : les sauvegardes planifiées et pré-action ne gardent que les N dernières, les plus anciennes s'effacent automatiquement ; les sauvegardes manuelles et pré-restauration ne sont jamais effacées automatiquement. Les réglages de sauvegarde eux-mêmes vivent dans la DB de plateforme, donc restaurer une ancienne sauvegarde restaure aussi les réglages de ce moment-là.
- Limites : l'enregistrement des réglages globaux SPEC B15 (seuils/concurrence/rétention/health_policies) et l'export/rotation autonome de la clé maître ne sont pas encore câblés.

</details>

<a id="sec-backup"></a>
<details>
<summary><b>Sauvegarde et restauration (page réglages)</b></summary>


- Trois sortes de sauvegarde : **sauvegardes planifiées** (carte « Sauvegarde planifiée et répertoire de sauvegarde » de la page des réglages, instantanés de la DB de plateforme à intervalles), **sauvegardes pré-action** (prises automatiquement avant les actions majeures telles que l'installation / le rollback de toute la commande / la désinstallation / la commande de mise à jour de configuration ; l'échec de sauvegarde rejette la commande, voir Centre de déploiement), **sauvegardes manuelles** (« Créer une sauvegarde » dans la liste des sauvegardes). Plus la **sauvegarde pré-restauration** : prise automatiquement quand l'armement de restauration s'exécute.
- Rétention : les sauvegardes planifiées et pré-action ne gardent chacune que les N dernières (changeable dans la carte des réglages ; valeur actuelle de la plateforme 1), les plus anciennes s'effacent automatiquement ; les sauvegardes manuelles et pré-restauration ne sont jamais effacées automatiquement — effacez-les manuellement dans la liste des sauvegardes.
- Restauration = armer l'échange de DB : cliquer « Restaurer » sur une ligne de sauvegarde l'arme — l'API vérifie le sha256 de la sauvegarde, prend automatiquement une sauvegarde pré-restauration, génère le script de restauration et définit l'état « restauration en attente » ; l'échange réel de fichiers se produit au prochain démarrage de la plateforme pendant l'arrêt (arrêter-et-échanger), après quoi la plateforme est dans l'état du moment de la sauvegarde. L'armement peut être révoqué (DELETE /api/backup-restore/pending) ; après révocation, le prochain démarrage entre dans la DB existante comme d'habitude. Toute la restauration est auditée et enregistrée comme événements de plateforme.
- La clé maître n'est pas emballée dans les sauvegardes : les sauvegardes ne contiennent que la DB de plateforme ; le déchiffrement des identifiants après restauration dépend du fichier de clé maître d'origine, qui doit être gardé séparément des sauvegardes (voir « Premier lancement »). Les réglages de sauvegarde vivent dans la DB de plateforme, donc restaurer une ancienne sauvegarde restaure aussi les réglages de sauvegarde de ce moment-là.

</details>

<a id="sec-version-tool"></a>
<details>
<summary><b>Outil de remplissage des empreintes de version (commande d'exploitation)</b></summary>


- Les lignes digest_pending dans les versions de composants peuvent être remplies hors ligne avec l'outil : backend/cmd/digestfill calcule sha256 à partir des sources officielles et l'enregistre (seules les empreintes réellement calculées par l'outil sont écrites ; s'il ne peut pas calculer, la ligne reste en attente — jamais fabriquée).

</details>

<a id="sec-datasources"></a>
<details>
<summary><b>Sources de données (page « Sources de données » du groupe Exploitation)</b></summary>


- Les sources de données sont des entités de première classe : nom, type (VictoriaMetrics/Prometheus/VictoriaLogs/Loki), adresse de requête, adresse d'écriture, authentification, notes. Deux origines :
  - **Enregistrement externe** : « Ajouter une source de données » sur la page des sources de données enregistre une source de données externe existante ; pour les types métriques, une adresse d'écriture vide se dérive de l'adresse de requête + /api/v1/write. Elle est sondée une fois immédiatement après l'enregistrement.
  - **Déployée par la plateforme** : vmauth, VictoriaMetrics mono-nœud, vmselect, vminsert, Prometheus, VictoriaLogs et Loki déployés par la plateforme s'enregistrent automatiquement après le déploiement (origine marquée « déployée par la plateforme »), avec des adresses suivant les points de terminaison des instances ; de telles lignes ne peuvent avoir que les notes éditées et ne peuvent pas être supprimées ici (retirées automatiquement avec la désinstallation de l'instance).
- L'état ne dérive que de la sonde : disponible (requête en temps réel/point de terminaison de santé sondé à travers), non confirmé (pas encore sondé, ou le point de terminaison exige une authentification — la sonde ne porte aucun identifiant, l'état reste gris), injoignable (sonde échouée, raison notée). La plateforme synchronise + sonde toutes les 2 minutes ; la page offre « Synchroniser et sonder » manuel ou « Sonder » par ligne.
- Usage : la cible d'écriture de vmagent, la source de données de vmalert, et les sources de données de métriques/journaux de grafana se choisissent toutes dans cette même liste (la « liaison de source de données » dans l'étape de configuration de l'assistant de déploiement). Si aucune source de données appropriée n'existe dans le sélecteur, cliquez « Ajouter une source de données » pour enregistrer une externe existante sur place ; elle se sélectionne automatiquement et enregistre la liaison, pas besoin de quitter l'assistant.
- vmagent n'obtient plus victoria-metrics complété de force : déployer vmagent n'installe que lui-même ; la cible d'écriture se choisit dans les sources de données à l'étape de configuration, ou le défaut du modèle (loopback mono-hôte) s'applique, et les liaisons peuvent être ajoutées plus tard en gestion des configurations suivies d'un redéploiement.
- Limites : une source de données occupée par des liaisons de composants ne peut pas être supprimée (déliez d'abord) ; remoteWrite/remoteRead de vmalert ne suivent pas les liaisons de sources de données (en forme cluster, la réécriture d'état utilise le plan d'écriture, un pair différent du plan de requête) ; les liaisons de sources de données grafana prennent effet via les fichiers de provisioning écrits au moment du déploiement de grafana — après avoir changé les liaisons, redéployez grafana.

</details>

<a id="sec-panel-builder"></a>
<details>
<summary><b>Constructeur de panneaux (page « Constructeur de panneaux » du groupe Exploitation)</b></summary>



- Usage : nommez la construction → choisissez une source de données de métriques enregistrée → sélectionnez les données → « Générer les panneaux » → « Aperçu » pour voir les graphiques → « Enregistrer la construction » → sous « Livrer à Grafana », choisissez l'instance grafana cible et l'identifiant, lisez et sélectionnez sa source de données → « Livrer ». Les constructions peuvent être ré-éditées et re-livrées, écrasant le même tableau de bord par le même uid sans doublons.
- Deux façons de sélectionner les données : ① métriques de composants — la liste de métriques est requêtée en direct depuis la source de données choisie, groupée par job (les noms de jobs de scrape de la plateforme sont les noms de composants) ; cochez simplement les noms de métriques. ② métriques d'équipements SNMP — choisissez un équipement, puis cochez les OID dans la table de mappage de panneaux MIB (la même table et construction que le générateur de panneaux d'équipements panelgen).
- PromQL est assemblé par la plateforme : métriques simples comme `metric{job="component"}` ; compteurs (`*_total`/`*_count`) enveloppés automatiquement dans `rate(...[4m])` (fenêtre dérivée de l'intervalle de scrape de 60 secondes) ; panneaux SNMP assemblés par forme de table de mappage (classe taux rate×8, classe état valeurs brutes avec noms d'énumérations traduits). Chaque panneau dans la liste montre son PromQL final.
- Aperçu : la plateforme exécute query_range directement contre la source de données ; les panneaux sans données ou avec une source de données non sondable énoncent la raison par panneau — pas de graphiques vides. Avant la livraison, la plateforme exécute encore une requête instantanée par panneau ; tout panneau sans données bloque toute la commande par nom — les graphiques vides ne partent jamais.
- Limites : l'aperçu et les contrôles de données avant livraison ne portent aucun identifiant de source de données (même règle que la sonde) — si le point de terminaison de la source de données exige une authentification, les erreurs sont rapportées telles quelles ; la livraison passe par l'API Grafana cible avec un identifiant choisi dans le coffre d'identifiants (clé API ou « utilisateur:mot de passe »). Les panneaux SNMP exigent que les données d'équipements soient déjà dans la source de données choisie (vmagent scrapant snmp-exporter et l'écrivant) ; sinon l'aperçu ne montre aucune donnée et la livraison est bloquée — comportement attendu, pas une faute. Le pack de panneaux d'équipements (livraison de panneaux d'équipements sur la page MIB) est un canal existant séparé coexistant avec le constructeur.
- Règle de titre : les titres de panneaux Grafana ne portent que le nom sémantique (le nom de signification métier de la métrique), jamais les noms d'équipements/objets — les noms d'objets vont dans les légendes et les descriptions de panneaux ; la seule exception est les panneaux à objet unique, titrés « nom sémantique · nom d'objet » (nom sémantique d'abord). Les titres et descriptions de tableaux de bord portent la liste d'objets sélectionnés. L'aperçu dans la plateforme est en deux lignes (petit nom d'objet gris + nom sémantique lumineux), ce qui ne conflit pas avec la règle côté Grafana.
- Présentation multi-équipements : la même métrique sur plusieurs équipements fusionne en un graphique (la légende distingue les équipements), jamais un graphique par équipement ; avec beaucoup d'équipements, le graphique ne trace que les courbes TopN, le reste est listé dans la description du panneau, et le forage mono-équipement utilise le canal de panneaux d'équipements.

</details>

<a id="sec-states"></a>
<details>
<summary><b>Quatre couleurs d'état</b></summary>


- OK (vert) / avertissement (jaune) / anormal (rouge) / inconnu (gris) ; la légende n'est pavée sur aucune page — survolez n'importe quel badge d'état pour voir la référence des quatre couleurs. L'inconnu est toujours gris ; la plateforme ne peint jamais l'inconnu en vert.

</details>

</details>
