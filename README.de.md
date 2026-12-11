[简体中文](README.md) | [English](README.en.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Español](README.es.md) | [Français](README.fr.md) | **Deutsch** | [Português](README.pt.md) | [Русский](README.ru.md) | [العربية](README.ar.md) | [हिन्दी](README.hi.md) | [Bahasa Indonesia](README.id.md) | [Tiếng Việt](README.vi.md) | [ไทย](README.th.md)

# mibui-fusion — SNMP Monitoring Platform

**Eine SNMP-Überwachungsplattform, in der MIB/OID Bürger erster Klasse sind.**

Anbindung und Erfassung von Geräten, Bereitstellung und Konfigurationsauslieferung für Überwachungskomponenten über zwei Kanäle (systemd / Docker), Cluster-Bereitstellung, ein Beziehungsgraph und Gesundheitszusammenführung — vom Import einer Hersteller-MIB bis zu den Diagrammen in Grafana, ohne eine einzige Zeile Erfassungskonfiguration von Hand zu schreiben. Alle 29 registrierten Komponenten sind bereitstellbar (Topology Exporter und Redfish Exporter nutzen den systemd-Kanal und sind als ausstehend für die Produktionskalibrierung registriert); topology und redfish-exporter laufen über systemd (offizielle Artefakte registriert und mit echten Bereitstellungen verifiziert; es existiert kein offizielles Docker-Image, gemäß Richtlinie geschlossen).

[![GitHub stars](https://img.shields.io/github/stars/Oumu33/snmp-mib-ui?style=flat-square&logo=github)](https://github.com/Oumu33/snmp-mib-ui)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![Components](https://img.shields.io/badge/Components-29-7c3aed?style=flat-square)
![Config engines](https://img.shields.io/badge/Config%20engines-3-059669?style=flat-square)

![Beziehungsgraph](docs/images/graph.png)

*Beziehungsgraph (die Kernseite): ein Komponentengraph, der automatisch aus echten Bereitstellungen, Verknüpfungen und Erfassungszustand erzeugt wird. Wer wen erfasst, wer in welchen Speicher schreibt und welche Verknüpfungen unbekannt sind — auf einen Blick sichtbar. Unbekannt wird niemals grün gefärbt.*

## Funktionsweise

![Architektur](docs/images/architecture.svg)

1. **Anbinden und auswählen**: Geräte und Zugangsdaten registrieren, Hersteller-MIBs importieren. Die OID-Auswahl erfolgt standardmäßig durch direktes MIB-Parsing; semantische Zuordnung verbessert nur, sie ist niemals eine Hürde.
2. **Erst messen, dann erzeugen**: Der Konfigurationsassistent testet jede OID gegen das echte Gerät; nur OIDs, die Werte zurückgeben, werden ausgewählt. Fehlerhafte OIDs werden ausdrücklich behalten oder verworfen — bestehen sie den Test nicht, wird aus ihnen keine Konfiguration erzeugt.
3. **Konfiguration erzeugen**: Drei Engines erzeugen snmp.yml und die vmagent-Scrape-Konfiguration als Paar, auf Basis von Auswahl und Verknüpfungen. Das Schreibziel steht in der Konfiguration selbst, nicht versteckt in Bereitstellungs-Flags.
4. **Zusammenführen, ausliefern, bereitstellen**: Konfigurationen werden zusammengeführt, niemals überschrieben. Die 29 registrierten Komponenten werden über systemd / Docker bereitgestellt; der Host-Agent schreibt nur Dateien, lädt neu und meldet pro Auftrag.
5. **Diagramme und Zusammenführung**: Der Panel-Builder konfiguriert Diagramme automatisch nach Semantik und liefert sie an Grafana aus; die Plattform prüft kontinuierlich Komponenten und Datenquellen und führt Übersicht und Beziehungsgraph zusammen.

## Screenshots

### Plattformübersicht

![Plattformübersicht](docs/images/overview.png)

*Globale Zähler, Gesundheitspanels und aktuelle Bereitstellungen/Anomalien auf einem Bildschirm, alles aus Live-Prüfungen zusammengeführt, mit dem Datenzeitstempel oben.*

### Beziehungsgraph

![Beziehungsgraph](docs/images/graph.png)

*Komponentenebene / Geräte-Topologieebene / Überlagerungsebene; jede Kante entspricht einer echten Verknüpfung oder Erfassungsbeziehung.*

### Bereitstellungsassistent

![Bereitstellungsassistent](docs/images/deploy-wizard.png)

*Komponenten, Versionen, Hosts und Modus auswählen und dann die Konfigurationsdatei im gerenderten Editor bestätigen, bevor der Auftrag erteilt wird.*

### Assistent zur Konfigurationserzeugung

![Assistent zur Konfigurationserzeugung](docs/images/config-gen.png)

*Acht Schritte bis zur Erzeugung: Zusammenfassung, Validierungsergebnisse und die vollständige snmp.yml-Vorschau auf einem Bildschirm; die Auslieferung erfolgt nach dem Speichern der Version.*

### Cluster-Bereitstellung

![Cluster-Bereitstellung](docs/images/cluster.png)

*Hosts auswählen, Rollen zuweisen und auf einem Bildschirm beauftragen; der Gruppenzustand folgt nur der Live-Verifizierung, und ein Rollback wird erst nach echten Stopp- und Leerprüfungen markiert.*

### Panel-Builder

![Panel-Builder](docs/images/panel-builder.png)

*Eine Datenquelle und Geräte auswählen, einige Metriken ankreuzen und sofort echte Diagramme erhalten (Aggregat / Top 10 / Liste / Statuswand) und sie dann an Grafana ausliefern.*

> Richtlinie zur UI-Entschlackung: Die Anleitungsdokumentation befindet sich in dieser README; die UI behält nur die Operationen selbst, ohne Textwände mit Erklärungen — Seiten behalten nur Feldbeschriftungen, Schritttitel und per Klick öffnende ⓘ-Tipps.

## Bereitstellung

### Option 1: Docker (empfohlen)

Ein Container stellt UI und API auf Port 3001 bereit; die Daten liegen im benannten Volume `mibui-data`.

Das Image wird in der Alibaba Cloud Container Registry veröffentlicht (freundlich für Pulls aus China). Wählen Sie den Befehl für Ihre Maschinenarchitektur und führen Sie ihn direkt aus (kein Klonen des Repos erforderlich):

**x86_64 (amd64, typischer PC / Server):**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-amd64
```

**ARM64 (Raspberry Pi / ARM-Server / Apple Silicon):**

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


Hinweis: `latest` / `v3.0.0` sind Multi-Architektur-Manifeste; Docker zieht auch automatisch die richtige Architektur. Versionierte Tags pro Architektur funktionieren genauso: `v3.0.0-amd64`, `v3.0.0-arm64`.

Oder verwenden Sie compose (speichern Sie Folgendes als `docker-compose.yml` und führen Sie dann `docker compose up -d` aus):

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

Zum lokalen Bauen: Klonen Sie dieses Repo, kommentieren Sie die Zeile `image:` in `docker-compose.yml` aus, kommentieren Sie `build: .` ein und führen Sie dann `docker compose up -d --build` aus.

Öffnen Sie `http://<host>:3001`. Beim ersten Start läuft ein Assistent mit zwei Schritten: Masterschlüssel festlegen → Admin-Konto erstellen, dann anmelden. Daten bleiben im Volume `mibui-data` erhalten (`/app/data` im Container, einschließlich `platform.db`, dem Masterschlüssel `master.key`, Backups und Bereitstellungsartefakten); Neustart/Upgrade des Containers erhält die Daten. `docker compose down` erhält das Volume; nur `docker compose down -v` löscht es.

Optionale Umgebungsvariablen (im Abschnitt `environment` von `docker-compose.yml`):

- `MIBUI_VERIFY_VM_BASE_URL`: Basis-URL von VictoriaMetrics (Beweisquelle für Bereitstellungsurteile), Standard `http://127.0.0.1:8428`; wenn VM auf dem Host läuft, verwenden Sie `http://host.docker.internal:8428`.
- `TZ`: Zeitzone; Standard ist die Image-Einstellung, `Asia/Shanghai` im compose-Beispiel.

Um den Port zu ändern, bearbeiten Sie die linke Seite von `ports` in `docker-compose.yml` (z. B. `"8080:3001"`).

### Option 2: Aus dem Quellcode bauen

Erfordert Go 1.26 und Node 22.

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o server ./cmd/server && cd ..
mkdir -p run && cp backend/server run/ && cp -r backend/migrations backend/seed run/
mkdir -p run/configs && cp deploy/server.docker.yaml run/configs/server.yaml
cp -r frontend/dist run/web
cd run && MIBUI_WEB_ROOT=$PWD/web ./server
```

Öffnen Sie `http://<host>:3001` und schließen Sie dieselben zwei Schritte beim ersten Start ab. Die Daten liegen in `data/` unter dem Ausführungsverzeichnis (`platform.db`, Masterschlüssel, Backups, Artefakte) — sichern Sie das gesamte Verzeichnis. Listen-Adresse, Datenpfade usw. werden in `configs/server.yaml` festgelegt.

## Funktionsdokumentation

<details>
<summary><b>Funktionsdokumentation (klicken, um alle Abschnitte zu erweitern)</b></summary>

### Inhalt

- [Beziehungsgraph (/)](#sec-graph)
- [Bereitstellungsassistent (/deploy-wizard)](#sec-deploy-wizard)
- [Komponentenverknüpfung mit einem Klick (Konfigurationsschritt des Bereitstellungsassistenten)](#sec-links)
- [Konfigurationsverwaltung (/config-management)](#sec-config-management)
- [Assistent zur Konfigurationserzeugung (/config) — drei Engines, acht Schritte](#sec-config-gen)
- [Plattformübersicht (/overview)](#sec-overview)
- [Bereitstellungszentrum (/deploy-center)](#sec-deploy-center)
- [Cluster-Bereitstellung (/cluster-deploy)](#sec-cluster)
- [Nightingale-Gruppenbereitstellung (Komponentenschlüssel: nightingale)](#sec-nightingale)
- [Hosts und Host-Detail (/hosts)](#sec-hosts)
- [Geräte (/devices)](#sec-devices)
- [Komponenten- und Versionsregistrierung (Schritt 2 des Bereitstellungsassistenten)](#sec-components)
- [Prometheus (Komponentenschlüssel: prometheus)](#sec-prometheus)
- [Categraf (Komponentenschlüssel: categraf)](#sec-categraf)
- [Grafana-Panelpaket für Plattformkomponenten (wird automatisch mit grafana ausgeliefert)](#sec-grafana-pack)
- [Zugangsdaten (/credentials)](#sec-credentials)
- [MIB-Bibliothek und OID-Baum (/mib-library, /mib-oid)](#sec-mib)
- [Vorlagen-Assets (zurückgezogen)](#sec-templates)
- [Erfassungsqualität (/quality)](#sec-quality)
- [Protokolle (/logs)](#sec-logs)
- [Ereigniszentrum (/events)](#sec-events)
- [Audit (/audit)](#sec-audit)
- [Aufgabenzentrum und Aufgabendetail (/tasks)](#sec-tasks)
- [Erster Start (/setup)](#sec-setup)
- [Einstellungen (/settings)](#sec-settings)
- [Backup und Wiederherstellung (Einstellungsseite)](#sec-backup)
- [Werkzeug zum Nachfüllen von Versions-Digests (Ops-Befehl)](#sec-version-tool)
- [Datenquellen (Seite „Datenquellen“ der Ops-Gruppe)](#sec-datasources)
- [Panel-Builder (Seite „Panel-Builder“ der Ops-Gruppe)](#sec-panel-builder)
- [Vier Statusfarben](#sec-states)

Jeder Abschnitt ist standardmäßig eingeklappt; klicken Sie, um ihn vollständig zu lesen.

<a id="sec-graph"></a>
<details>
<summary><b>Beziehungsgraph (/)</b></summary>



- Klicken Sie auf einen Knoten / eine Kante / eine Host-Gruppe für Details; Grau = unbekannter Zustand, und Unbekannt wird niemals grün gefärbt.
- Kanten stammen aus echten Registrierungen: Instanz-Bereitstellungsbeziehungen und durch „Komponentenverknüpfung mit einem Klick“ gespeicherte Verknüpfungen bilden den Graphen automatisch. Wenn ein Peer deinstalliert wird oder sich seine Adresse ändert, werden Kante und Verknüpfung mit einem Grund als veraltet markiert, niemals stillschweigend behalten.

</details>

<a id="sec-deploy-wizard"></a>
<details>
<summary><b>Bereitstellungsassistent (/deploy-wizard)</b></summary>



- Sechs Schritte: Komponenten auswählen → Versionen auswählen → Hosts auswählen → Bereitstellungsmodus → Konfigurationsdateien → Vorschau und Auftrag. Die Bereitstellungsausführung ist offen.
- Der Versionsschritt verwendet den plattformweiten VersionPicker: Auswahl aus einem Dropdown, keine handgetippten Versionsnummern. Optionen sind Versionen, die mit Beweisen im Versionsregister gesperrt sind (Version + offizielle Quelle + sha256, abgestimmt mit dem prep-Verzeichnis); leere Mengen werden so angezeigt, wie sie sind.
- Der Konfigurationsschritt zeigt die vollständige configgen-Ausgabe, bearbeitbar über den Entwurfs-Kanal der Plattform mit Validierung; es ist dieselbe config_versions-Zeile, die vom Auftrag angepinnt wird — das Frontend stellt niemals seine eigene Kopie zusammen.
- Der Idempotenzschlüssel des Auftrags ist der Plan-Hash; dry_run ist eine echte Vorabprüfung, execute ist echte Ausführung.
- Vorlagenmodus (Kontrollkästchen im Host-Schritt): Wählen Sie keinen Host und erzeugen Sie eine Konfiguration „Vorlagenversion, an keinen Host gebunden“ aus Plattform-Standards, um die Vorlage zuerst in der Vorschau zu sehen/bearbeiten. Vorlagenversionen können nicht direkt ausgeliefert werden; das Aktivieren löscht angekreuzte Hosts, und das Ankreuzen eines Hosts verlässt den Vorlagenmodus.
- Registrierung von Ausführungsartefakten: systemd-Komponenten müssen lokale Artefakte einzeln registrieren (Pfade müssen innerhalb des Artefaktverzeichnisses der Plattform liegen); bei Komponenten im docker-Modus ist das Image das Artefakt (gegen den gesperrten Digest verifiziert), keine Registrierung erforderlich.
- dry_run-Aufträge schreiben nichts auf die Festplatte (der Konfigurationsschritt zeigt übersprungen ausdrücklich an); der Abgleich der Hashes auf der Festplatte erscheint in der Quittung des execute-Auftrags.
- Komponentenschritt: Das Ankreuzen einer Komponente schließt alle Abhängigkeiten automatisch ein; das Ablehnen von Abhängigkeiten bei fehlenden Abhängigkeiten wird von der Vorschau-API blockiert.
- Host-Schritt: Nur angebundene Hosts sind auswählbar; nicht angebundene/zurückgezogene Hosts werden blockiert.
- Modus-Schritt: Wählen Sie pro Komponente systemd oder docker; verschiedene Modi bedeuten verschiedene Pläne. Docker-Images werden über compose gegen den gesperrten Digest bereitgestellt. „Docker erkennen“ prüft live und schreibt in den Host-Datensatz zurück, und Vorabprüfungen der Bereitstellung prüfen erneut.
- Vorschau-/Auftragsschritt: Installationsaufträge tragen die im Konfigurationsschritt festgelegte Version — unveränderte Komponenten verwenden das erzeugte Original, geänderte den validierten Entwurf.
- Der Komponentenschritt ist ein Kachelraster: alle Komponenten auf einem Bildschirm (nur Namen), klicken Sie auf eine Kachel zum Umschalten; nicht registrierte Komponenten erscheinen als deaktivierte Kacheln.
- Beschleunigung des Image-Pulls (zwei Ebenen): ① Image-Präfix (Einstellungen „Beschleunigung des Image-Pulls“, nur Admin): Die offizielle Registry ist immer Standard und Wahrheitsquelle; Sie können ein Spiegel-Registry-Präfix festlegen oder es für direkte offizielle Pulls leer lassen. Mit einem Präfix versuchen Pulls zuerst das Präfix und verifizieren dennoch gegen den gesperrten Digest (Nichtübereinstimmung = Ablehnung); wenn das Präfix fehlschlägt oder der Digest nicht übereinstimmt, fällt es automatisch auf die offizielle Quelle zurück. Die Plattform liefert keine eingebauten öffentlichen Spiegeladressen. ② Vorwärmung von Aufträgen: Nach Erstellung eines execute-Bereitstellungsauftrags zieht die Plattform die benötigten Images, nach gesperrtem Digest, auf jeden Zielhost vor, damit der formale Bereitstellungsschritt lokal trifft. Ergebnisse der Vorwärmung werden in den Aufgabenereignissen des Auftrags aufgezeichnet; ein Fehlschlag der Vorwärmung blockiert den Auftrag nicht (der formale Schritt zieht selbst erneut); dry_run-Vorabprüfungsaufträge wärmen nicht vor.

</details>

<a id="sec-links"></a>
<details>
<summary><b>Komponentenverknüpfung mit einem Klick (Konfigurationsschritt des Bereitstellungsassistenten)</b></summary>


- Felder, die eine Peer-Adresse in der Konfiguration benötigen (die Art „nächster Hop“ im rechten Panel des Assistenten), müssen nicht mehr von Hand ausgefüllt werden: Unter dem Feld listet „Bereitgestellte Komponente verknüpfen“ bereits auf der Plattform bereitgestellte Peers auf (Komponente @ Host + die vollständige Adresse, die geschrieben wird). Kreuzen Sie einen an und klicken Sie auf „Verknüpfung speichern und Konfiguration neu schreiben“; die Plattform stellt die Adresse aus Host und registriertem Port des Peers zusammen und schreibt die Konfiguration vollständig neu. Speichern Sie dann den Entwurf, validieren Sie und erteilen Sie den Auftrag wie üblich — ohne die Konfigurationsdatei anzufassen.
- Nur Peers im laufenden Zustand sind auswählbar; Peers mit abnormalem Zustand oder fehlenden Endpunkten (Host ohne Verwaltungs-IP, Komponente ohne registrierten Port) sind mit Gründen ausgegraut. Mehrfachauswahlfelder: vmagent Remote Write (mehrere Peers, mehrere Flags), vminsert/vmselect storageNode (durch Komma verbunden); der Rest ist Einzelauswahl.
- Verknüpfte Peers werden unter dem Feld aufgeführt und können einzeln entknüpft werden: Nach dem Entknüpfen wird die Konfiguration aus den verbleibenden Peers neu geschrieben; das Entknüpfen aller stellt den Wert vor der Verknüpfung wieder her.
- Verknüpfungen werden gespeichert und gehen automatisch in den Beziehungsgraphen ein (Verknüpfungskanten). Wenn ein Peer Host/Port wechselt oder deinstalliert wird, wird die alte Verknüpfung als „Adresse geändert / Peer verschwunden“ gekennzeichnet, statt stillschweigend auf die alte Adresse zu zeigen — erneut ankreuzen und speichern, um die Konfiguration auf die aktuelle Adresse zu aktualisieren.
- Die Verknüpfung erfolgt pro einzelnem Host: Bei mehreren im Assistenten ausgewählten Hosts zuerst pro Host bereitstellen und dann in einem Einzel-Host-Assistenten verknüpfen.
- Derzeit verknüpfbare Felder: vmagent/alloy remote_write (Peers vmauth, victoria-metrics, vminsert), telegraf output (victoria-metrics, vmauth), promtail push (loki, victoria-logs), vminsert/vmselect storageNode (vmstorage).
- vmagent Remote Write ist die Ausnahme (Verknüpfung vom Flag-Typ): vmagent beachtet nur Start-Flags, und sein Scrape-Konfigurations-Parser lehnt einen remote_write-Abschnitt ausdrücklich ab — die Verknüpfung wird nur gespeichert, die Konfigurationsdatei bleibt unberührt, und bei der docker-Bereitstellung erzeugt die Plattform aus den Verknüpfungen -remoteWrite.url-Flags in die Container-Argumente; nach Änderung der Verknüpfungen vmagent erneut bereitstellen, um sie anzuwenden. Der Verknüpfungszustand fließt in den Plan-Hash ein, sodass ein erneuter Auftrag nach einer Verknüpfungsänderung nicht durch idempotente Wiedergabe geschluckt wird. Unter dem systemd-Kanal leben vmagent-Flags in der Unit-Datei; dies folgt, sobald die Unit-Erzeugung aufholt.
- Unter dem docker-Kanal wird vminsert/vmselect -storageNode ebenfalls von der Plattform bei der Bereitstellung gerendert: der verknüpfte Wert, falls eine storageNode-Verknüpfung existiert, andernfalls die erreichbare Adresse des Peer-Hosts (<Verwaltungs-IP des Hosts>:8400/8401) — nicht mehr das unerreichbare 127.0.0.1 im Container.

</details>

<a id="sec-config-management"></a>
<details>
<summary><b>Konfigurationsverwaltung (/config-management)</b></summary>


- Eigenständiger Einstieg (Ops-Gruppe): Konfigurationen aller bereitgestellten Komponenten werden automatisch angebunden, mit vollständigem Inventar auf dem ersten Bildschirm (Host/Komponente/aktuelle Version/Abweichungszustand/Gesundheit); vorhandene Instanzen können mit einem Klick angebunden werden. Abweichung „unbekannt“ bedeutet niemals ausgeliefert oder nicht angebunden (keine aktive Version zum Vergleichen). Die „Verknüpfungsziele“ in der Zeile sind die Trägerdateien, auf denen die echte Version gemountet ist (klicken zum Verwalten; ein Träger kann mehrere Versionen halten).
- Aktionen in der Zeile: Versionsverlauf ansehen, eine gewählte Version ausliefern, Abweichungsabgleich auslösen, übernehmen-und-bestätigen (wenn der Host-Zustand von der Plattform abweicht, zuerst den Diff ansehen und dann entscheiden, ihn als Plattformversion zu übernehmen oder durch Auslieferung zu überschreiben). Der Abweichungsabgleich vergleicht nur Host-Dateihashes mit der aktiven Version und markiert — er überschreibt niemals. Die Übernahme zieht die aktuelle Datei des Hosts als Plattform-Entwurf zurück, der bei Bestätigung zur aktiven Version wird (gut für die erste Abstimmung nach der Anbindung).
- Fünf Prüfungen laufen automatisch vor der Auslieferung: Inhaltshash stimmt mit dem validierten Objekt überein, aktive Version nicht von jemand anderem geändert, Unterschiede bestätigen, wenn die Baseline nicht die aktuelle aktive Version ist, doppelte Bestätigung für Modul-Entfernung/Auth-Klasse-Änderungen, und die Anwendungsmethode der Komponente ist verifiziert. Jeder Fehlschlag blockiert mit aufgeführten Gründen.
- Nachdem der Bereitstellungskanal fertig ist, wird der Anbindungszustand automatisch zurückgeschrieben — keine manuelle Registrierung.

</details>

<a id="sec-config-gen"></a>
<details>
<summary><b>Assistent zur Konfigurationserzeugung (/config) — drei Engines, acht Schritte</b></summary>



Die drei Erfassungs-Engines (SNMP, Telegraf, Categraf) teilen sich einen Assistenten mit acht Schritten mit identischen Schritten und Regeln; nur die Form des Schreibabschnitts in Schritt 6 unterscheidet sich:

1. **Engine und Komponentenversionen auswählen**: Wählen Sie die Engine (snmp / telegraf / categraf), dann die Erfassungskomponente und Version (Versions-Dropdown = gesperrte Versionen im Register). Bei der snmp-Engine wird vmagent als erforderlicher Begleiter automatisch angekreuzt und gesperrt (snmp_exporter übersetzt nur, vmagent erledigt das Scraping) und kann nicht abgewählt werden.
2. **Zielgeräte auswählen**: Mehrfachauswahl angebundener Geräte; Geräte, denen Erzeugungsvoraussetzungen fehlen, sind mit Gründen ausgegraut (keine Zugangsdaten, keine zuständige Erfassungsinstanz usw.), damit fehlerhafte Geräte niemals in die Erzeugung rutschen.
3. **MIB-Module auswählen**: Anwendbare Module werden aus der Vereinigung der Kategorien der ausgewählten Geräte aufgeführt (Anwendbarkeit = semantisches Register × Standardsatz des Gerätetyps; lldp_neighbor ist ein Topologie-Sonderfall, Opt-in; das ups-Modul gilt nur für device_type=ups; Module der Asset-Ebene bleiben außerhalb des Polling-Satzes, aber snmp.yml enthält sie dennoch vollständig).
4. **OIDs / Tabellenspalten auswählen**: Der MIB-Katalog ist eine Projektion des semantischen Registers; Module außerhalb der Tabelle schlagen geschlossen fehl. Tabellen werden nach Spalte ausgewählt, und ifName ist immer enthalten. Die OID-Kategorie-Schnellauswahl sitzt oben (Interface-Verkehr / Fehler & Verwerfungen / Interface-Status / CPU / Gesundheitssensoren / System / Assets / LLDP / UPS, abgestimmt mit den semantischen Familien); das Klicken einer Kategorie wählt die ganze Familie aus/ab, in beide Richtungen mit der Einzelauswahl synchronisiert.
5. **Live-Verifizierung pro Eintrag**: Jeder ausgewählte Eintrag wird wirklich erfasst (skalares GET, Tabellen-Spalten-Walk auf 20 Zeilen begrenzt); nur Einträge mit Werten bestehen, fehlerhafte Einträge werden standardmäßig verworfen (oder ausdrücklich behalten, markiert als user_kept_after_failed_test); der gesamte Test wird audit-protokolliert. Erzeugungsbedingungen: Jedes Gerät×Modul hat mindestens 1 bestandene oder behaltene OID und einen gespeicherten Auswahlsatz; ausstehende Auswahlen in anderen Modulen für ein gewähltes Gerät blockieren dieses ganze Gerät; wenn sich zuständige Erfassungsinstanzen zwischen Geräten unterscheiden, gewinnt das erste Gerät.
6. **Schreibziel und Verknüpfung**: „In welches Überwachungs-Backend geschrieben wird“ wird hier entschieden, nicht durch Bereitstellungs-Flags: Wählen Sie das Schreibziel aus der Datenquellenliste (oder einen bereitgestellten Peer über Verknüpfung mit einem Klick), und die Plattform rendert den Schreibabschnitt in die Ausgabe — die snmp-Engine rendert vmagents remoteWrite und Scrape-Ziele, telegraf rendert [[outputs.*]], categraf rendert [[writers]]; ohne Auswahl verwendet sie den Vorlagen-Standard (Loopback auf einem Host). Sowohl Scrape- als auch Schreibziele sind in der Ausgabe sichtbar und bearbeitbar.
7. **Konfiguration erzeugen**: Pro Engine wird ein config_versions-Entwurf erstellt (status=generated, niemals direkt aktiv): Die snmp-Engine erzeugt snmp.yml + die vmagent-Scrape-Konfiguration als Paar (Referenzschluss-Validierung erfordert, dass die Ziel-Exporter-Instanz bereits die snmp.yml dieses Moduls hat, also snmp.yml zuerst); telegraf erzeugt eine Erfassungskonfiguration mit inputs.snmp; categraf erzeugt den writers-Abschnitt der Hauptkonfiguration plus die externe Träger-Plugin-Konfiguration (conf/input.snmp/snmp.toml). Entwürfe können im Bereitstellungsassistenten weiter bearbeitet und validiert werden.
8. **Ausliefern**: Fünf Prüfungen vor der Auslieferung (Inhaltshash, aktive Version von anderen unverändert, Bestätigung von Nicht-Baseline-Unterschieden, doppelte Bestätigung für Löschung/Auth-Klasse-Änderungen, Verifizierung der Anwendungsmethode), dann das Sperrtor der Anwendungsmatrix. Die vmagent-Scrape-Konfiguration wird nicht pauschal überschrieben — nur von der Plattform verwaltete Job-Abschnitte werden hinzugefügt/aktualisiert (identifiziert durch job_name); alle anderen vorhandenen Jobs auf dem Ziel (einschließlich handgeschriebener) werden behalten, die Datei vor Ort wird vor der Auslieferung gesichert (letzte 5, rotierend), und die Auslieferung gilt erst nach YAML-Gültigkeit + erfolgreichem Neuladen als angewendet. Nach der Anwendung entscheidet das Urteil der Datenebene (jede Zielinstanz up + Geschäftssamples treffen ein). Auslieferungsreihenfolge (snmp-Engine): zuerst vmagent-Scrape-Konfiguration, warten, bis sie angewendet ist, dann snmp.yml; umgekehrte oder gleichzeitige Auslieferung wird blockiert. Module mit langsamem Zyklus (Abtastung ≥300s) erhalten Urteilsfenster auf Basis ihres eigenen Zyklus, und die Urteilsnotiz sagt „langsamer Zyklus läuft“ — das ist eine Wartregel, kein Fehlschlag.

</details>

<a id="sec-overview"></a>
<details>
<summary><b>Plattformübersicht (/overview)</b></summary>



- Ein Bildschirm: Live-Zähler und Anomalielisten für Hosts/Instanzen/Aufträge/Konfigurationsabweichung/Backups, aus GET /api/overview (echte Aggregation; leer, wenn keine Daten vorhanden sind, niemals erfunden).
- Die Karte „Konfigurationsabweichung“ springt zur Seite der Konfigurationsverwaltung für Details.

</details>

<a id="sec-deploy-center"></a>
<details>
<summary><b>Bereitstellungszentrum (/deploy-center)</b></summary>


- Das Bereitstellungszentrum macht nur „Fortschritt + Aufzeichnungen“: Die Auftragsliste zeigt Auftragsnummer, Typ, Ziel (Host · Komponente), einen Live-Fortschrittsbalken (Schritte x/y, automatisch aktualisierend während des Laufs, dieselbe Komponente wie die Clusterseite), Status und Start-/Endzeiten; Zeilenaktionen sind nur Schrittdetails, fehlgeschlagenen Schritt wiederholen und Rollback des ganzen Auftrags. Aufträge werden hier nicht erstellt: Upgrade/Konfigurationsaktualisierung/Offline laufen über Aktionen auf Instanzebene in der Host-Registrierung, Installationen über den Bereitstellungsassistenten, und Konfigurationsausgaben plus Abweichungsabgleich werden pro Host auf der Host-Detailseite angesehen/gestartet.
- Das Ausliefern einer Version, deren Anwendungsmatrix unverifiziert ist (pending_verify), gibt 422 zurück.
- Rollback des ganzen Auftrags („Ganzen Auftrag zurückrollen“ in der Auftragszeile): zuerst Vorschau — pro Host und Komponente, zu welcher Version/Konfiguration sie zurückkehrt, und Gründe für kein Zurückrollen (keine vorherige Version, spätere Änderungen usw.); bei Bestätigung wird ein Rollback-Auftrag erstellt und ausgeführt (POST /api/deploy-orders/:id/rollback). Ein Rollback-Auftrag rollt sich nicht selbst automatisch zurück.
- Upgrade mit Konfiguration: Beim Erstellen eines Instanz-„Upgrade“-Auftrags in der Host-Registrierung können Sie Konfigurationsauswahlen mitführen — die Upgrade-Vorschau führt Unterschiede zwischen neuer und alter Vorlage Eintrag für Eintrag auf; kreuzen Sie an, welche Unterschiede übernommen werden, nicht angekreuzte behalten alte Werte. Zwei Vergleichsmodi: Drei-Wege, wenn das ursprüngliche Vorlagen-Rendering der aktuellen Konfiguration zurückverfolgt werden kann (trennt manuelle Bearbeitungen von Vorlagenänderungen); andernfalls Zwei-Wege (führt jeden Unterschied zwischen aktueller Konfiguration und neuer Vorlage auf, standardmäßig wird der aktuelle Inhalt behalten). Bei Bestätigung wird der Upgrade-Auftrag erstellt: Die neue Konfiguration wird nach dem Binäraustausch und vor dem Start der neuen Version geschrieben und wird erst aktiv, nachdem alle drei Urteilsschritte bestehen; jeder Schrittfehlschlag schreibt zuerst die alte Konfiguration zurück und stellt dann die alte Binärdatei wieder her; wenn die Wiederherstellung fehlschlägt, wird automatisch ein Auftrag zum Rollback des ganzen Auftrags erstellt.
- Backup-Tor vor der Aktion: Installations-, Ganz-Auftrag-Rollback-, Lebenszyklus- und Konfigurationsaktualisierungsaufträge machen ein Plattform-Backup (Typ „pre-action“) vor der Erstellung des execute-Auftrags; ein Backup-Fehlschlag lehnt den Auftrag direkt ab (503 pre_action_backup_failed) — niemals in einem fehlerhaften Zustand ausführen. dry_run löst es nicht aus.
- Mutex für laufende Aufträge derselben Instanz: Wenn dieselbe Komponente auf demselben Host bereits einen laufenden Installations-/Upgrade-/Deinstallationsauftrag hat (noch nicht terminal), wird das Erstellen eines neuen Auftrags für denselben Slot abgelehnt (409 order_inflight_conflict, mit Nennung des laufenden Auftrags) — Abhängigkeitskomponenten sind ebenfalls innerhalb der Mutex-Fläche (z. B. kann, während ein promtail-Auftrag läuft, seine Abhängigkeit loki nicht zuerst zurückgezogen werden). Erstellen Sie den Auftrag, nachdem der laufende fertig ist; das erneute Einreichen desselben Plans läuft weiterhin über idempotente Wiedergabe und ist kein Konflikt; dry_run-Aufträge nehmen nicht teil.
- Vorlagen-Fallback für erste Installationen ohne Konfiguration: Wenn ein Installationsauftrag keine Konfigurationsversion trägt, erhalten Komponenten mit einer Assistentenvorlage eine von der Plattform gerenderte Standardkonfiguration, die geschrieben und ausgeliefert wird (damit Container nicht wegen einer fehlenden Konfigurationsdatei in einer Crash-Schleife landen). Wenn die Datei bereits auf dem Host existiert: byteidentisch mit der aktuellen Vorlage → als vorhanden akzeptiert; ein altes Plattform-Vorlagen-Rendering, das nicht unter Konfigurationsversionsverwaltung aktiviert ist → automatisch auf die aktuelle Vorlage aufgefrischt (Schrittquittung markiert als template_refreshed); vom Bediener bereitgestellte Konfigurationen und Dateien unter einer aktiven Version werden niemals überschrieben.
- Deinstallation/Offline (Zurückziehen): Das Zurückziehen einer Instanz läuft über einen Lebenszyklusauftrag; nach dem Zurückziehen tritt die Konfigurationsanbindung synchron aus (in der Liste der Konfigurationsverwaltung als zurückgezogen markiert, nicht mehr im Abweichungsabgleich).
- Bereitstellungsbericht: Nach Abschluss jedes Auftrags kann sein Bereitstellungsbericht (Komponente/Host/Version/Ergebniszusammenfassung) aus dem Bereitstellungszentrum exportiert werden.
- Artefaktpfade für Lebenszyklusaufträge sind bei der Ausführung erforderlich; sha256 wird bei Auftragserstellung berechnet und gegen den gesperrten Digest im Versionsregister abgeglichen.
- Recycling-Bereich (Rollback-Ziele): Rollback der ganzen Gruppe läuft pro Gruppe auf der Seite der Cluster-Bereitstellung (mit Urteilskontext der ganzen Gruppe); Deinstallation/Zurückziehen läuft über „Offline“ in der Instanzzeile in der Host-Registrierung (optional auch Daten löschen); Rollback der Konfigurationsversion läuft pro Version auf der Seite der Konfigurationsverwaltung.
- Planvorschau und Installationsbeauftragung erfolgen im Bereitstellungsassistenten; die Planvorschau wird nicht persistiert, und diese Seite hat keine historische Planliste.
- Aktionen auf Instanzebene (erweiterte Zeilen in der Host-Registrierung und die Instanztabelle der Host-Detailseite): Jede Zeile hat „Upgrade“, „Konfigurationsaktualisierung“ und „Offline“ — Upgrade wählt eine Zielversion aus dem Register (deaktiviert mit einem Hinweis „bereits die neueste“, wenn keine höhere Version existiert); Konfigurationsaktualisierung wählt das Konfigurationsziel und die auszuliefernde Version dieser Instanz; Offline ist ein Deinstallationsauftrag (optional Daten löschen). Alle drei erstellen Aufträge über die Auftrags-Engine und springen dann zum Bereitstellungszentrum für den Fortschritt.

</details>

<a id="sec-cluster"></a>
<details>
<summary><b>Cluster-Bereitstellung (/cluster-deploy)</b></summary>



- Schrittassistent zum Aufbau eines Clusters (drei Schritte, jeder erneut besuchbar, Zustand bleibt erhalten): Schritt 1 Hosts auswählen (kein Host angekreuzt = kein Weiterkommen); Schritt 2 Rollen zuweisen (Zusammensetzung nach Rollenzeilen: vmstorage/vminsert/vmselect/vmauth, Rollen pro Host ankreuzen; vmauth ist Pflicht und standardmäßig auf dem ersten Host angekreuzt; Portkonflikte werden vor Ort gekennzeichnet); Schritt 3 Parameter festlegen und Auftrag bestätigen (Gruppenname, eine für den ganzen Cluster gesperrte Version, Bereitstellungs-/Ausführungsmodus, vmauth-Konto/Passwort, Skalierungsbestätigung; Shard-Anzahl = Anzahl der Speicher-Hosts, Replikationsfaktor automatisch abgeleitet — 2, wenn Speicher-Hosts ≥2, 1 für einen einzelnen Host). Es gibt keinen Vorlagen-/Profilschritt: Was Sie sehen, ist das, was beauftragt wird; nach der Beauftragung führen Aufträge pro Knoten als ein Batch aus.
- vmauth ist Pflicht: Es landet mit dem Cluster bei der Bereitstellung des ganzen Clusters; es kann auch eigenständig als normale Instanz bereitgestellt werden, damit vmagent/vmalert es als remoteWrite-Einstieg auswählen. Nach der Bereitstellung des ganzen Clusters registriert sich vmauth automatisch als Datenquelle, und das Cluster-Urteil wird erst grün, nachdem echte Schreibvorgänge und echte Abfragen darüber bestehen.
- Ganzer Cluster, ein Auftrag: Gruppenauslieferung = Unteraufträge pro Knoten, als ein Batch ausgeführt; wenn irgendein Knoten in der Gruppe fehlschlägt, wird die ganze Gruppe nicht ausgeliefert. Rollback ist eine Aktion „Ganze Gruppe zurückrollen“ in der Gruppenliste (Mitglieder werden einzeln zurückgezogen, Daten bleiben erhalten). Nach der Bereitstellung führt die Plattform automatisch eine Urteilsrunde für den ganzen Cluster aus (Gruppenzeile markiert als „auto“); sie kann auch manuell erneut ausgeführt werden.
- Cluster-Urteil = Quorum online + vollständige Shard-Abdeckung + Replikationsfaktor erfüllt; wenn der Zustand irgendeines Knotens unbekannt ist, wird die ganze Gruppe nicht als gesund beurteilt (Unbekannt ist niemals grün). Das Stoppen eines Speicherknotens macht das Urteil nicht-grün und nennt die unabgedeckten Shards; es kehrt nach der Wiederherstellung zu Grün zurück.
- Scale-out: Alte Daten werden nach dem Hinzufügen von Speicherknoten nicht automatisch neu ausbalanciert; Scale-out braucht ein manuelles Fenster. Vor der Auslieferung gibt es einen Schritt „Bestätigung der Scale-out-Anmerkung“; ohne Bestätigung blockiert die API mit 422.
- Isolation pro Gruppe: Jede Gruppe hat eine Isolationsbasis (erste Gruppe 0, dann aufsteigend); Ports versetzen sich um die Basis (+100/Gruppe), Container-/Verzeichnis-/Unit-Namen tragen ein Gruppensuffix, sodass mehrere Cluster auf einem Host koexistieren können; vorhandene Gruppen behalten Basis 0, unverändert.
- Voraussetzung: Cluster-Komponenten im Register (vmstorage/vminsert/vmselect/vmauth) müssen zuerst vollständig im Komponentenregister (seed) registriert sein; die Seite blockiert mit einer Aufforderung, wenn welche fehlen.
- Parameterregeln: Replikationsfaktor (-replicationFactor) wird auf der vminsert-Seite festgelegt, ≤ Shard-Anzahl; Shard-Anzahl = Anzahl der Knoten mit Speicherrolle, automatisch berechnet; Co-Location = mehrere Rollen auf einem Host.
- Regeln für Formularfelder: Cluster-Version = alle vier Komponenten auf eine Version gesperrt, einmal ausgewählt; Bereitstellungskanal = ein Kanal für die ganze Gruppe (docker oder systemd); Ausführungsmodus execute = echte Auslieferung, dry_run = echte Vorabprüfung + nur Lesen (nichts landet auf Hosts).
- Rollendes Upgrade des ganzen Clusters: „Ganze Gruppe upgraden…“ in der Gruppenzeile, eine Zielversion auswählen, und der ganze Cluster rollt Knoten für Knoten, gesperrt auf eine Version (der Knoten mit dem vmauth-Einstieg rollt zuletzt; innerhalb eines Knotens storage→insert→select→auth). Jeder Knoten muss die Prüfung bestehen, bevor es weitergeht; jeder Knotenfehlschlag stoppt das Rollen und zeigt den Zustand gemischter Versionen so, wie er ist. Nach einem gestoppten oder abgeschlossenen Rollen rollt „Auf Version vor dem Upgrade downgraden“ den ganzen Cluster aus dem Schnappschuss vor dem Rollen umgekehrt zurück. Eine Urteilsrunde läuft nach Abschluss des Upgrades automatisch.

</details>

<a id="sec-nightingale"></a>
<details>
<summary><b>Nightingale-Gruppenbereitstellung (Komponentenschlüssel: nightingale)</b></summary>


- Nightingale verwendet keine einfache Installation: Gruppen müssen über den Gruppen-Endpunkt erstellt werden (ein bloßer Installationsauftrag wird mit einer Aufforderung zur Gruppenerstellung blockiert) — MySQL + Redis + Nightingale selbst, drei Dienste in einem Auftrag, gemeinsam lebend und sterbend, Rollback der ganzen Gruppe.
- Gruppenparameter: Zielhost, Version, Ausführungsmodus (dry_run/execute), Admin-Passwort (erforderlich, ≥8 Zeichen, offizielles Standardpasswort verboten — der Admin wird beim ersten Start mit diesem Passwort mit Zwangsänderungs-Semantik erstellt), MySQL-Passwort (optional; von der Plattform erzeugt und als Zugangsdatenprofil gespeichert), VM-Datenquelle (ausdrücklich aus der Datenquellenliste ausgewählt, verwendet zur Registrierung der Metrik-Datenquelle von Nightingale innerhalb der Gruppe).
- Tabellen werden beim ersten Start automatisch erstellt; nach der Bereitstellung registriert sich die VM-Datenquelle automatisch in Nightingale (dort direkt für Diagramme und Alarme auswählbar). Der Standard-Gruppenname ist host-<Hostnummer>; das Erstellen einer weiteren Gruppe auf demselben Host kollidiert beim Namen — ändern Sie den Gruppennamen und versuchen Sie es erneut.
- Das Zurückziehen läuft über Rollback der ganzen Gruppe: Die drei Dienste werden einzeln zurückgezogen und als gestoppt und leer verifiziert, bevor die Markierung „zurückgerollt“ landet.

</details>

<a id="sec-hosts"></a>
<details>
<summary><b>Hosts und Host-Detail (/hosts)</b></summary>


- Host-Anbindung, Docker-Installation und Status leben hier; Befehlslisten zur Docker-Installation gehen in Aufgabenprotokolle und Audit.
- Der Instanzzustand wird so gerendert, wie er aus vier Quellen zusammengeführt ist; Audit kann nach Objekttyp host gefiltert werden.
- Die Hosts-Seite speichert nur Referenzen auf Zugangsdaten; Zugangsdatenprofile werden auf der Seite „Zugangsdaten“ verwaltet.
- Die Docker-Installation ist eine minutenlange Aufgabe: Nachdem die Aufgabennummer zurückkommt, beobachten Sie Fortschritt und Protokollende im Aufgabenzentrum; tauchen Sie über das Aufgabenzentrum nach Bereitstellungs-Auftragsnummer in Schritte und Quittungen ein.

</details>

<a id="sec-devices"></a>
<details>
<summary><b>Geräte (/devices)</b></summary>


- CSV-Import: Fehlerzeilen werden einzeln angezeigt, niemals ein stiller Fehlschlag des ganzen Batches.
- Das Erfassungsintervall auf Geräteebene ist ein Standard; tatsächliche Intervalle fallen auf den Ebenen Auswahlsatz und Modul in die Stufen Verkehr/Status/Gesundheit/Nachbar.
- Grenze: Batch-Geräteaktionen POST /api/devices/batch haben kein Panel auf dieser Seite.
- Die aktuelle Darstellung ist die minimale Geräteliste; Paginierung/Filterung/CSV-Export sind nicht auf dieser Seite.
- SNMP-Aktivierung mit einem Klick über SSH (Zeilenaktion „Über SSH aktivieren“): Erstellen Sie zuerst eine SSH-Zugangsdaten auf der Seite der Zugangsdaten (device_config_ssh privater Schlüssel / ssh_password), wählen Sie die Zugangsdaten in der Schublade und binden Sie das Gerät → „Marke und SNMP-Zustand erkennen“ (nur lesende Prüfung identifiziert die Marke automatisch; Host-Fingerabdruck wird beim ersten Sehen registriert, danach strikt verglichen) → füllen Sie die v2c-Community oder v3-Benutzer/Authentifizierung/Verschlüsselung plus Systemname/Standort/Kontakt aus → „Vollständige Befehle in Vorschau“ und prüfen Sie sie einzeln (Ändern von Parametern erfordert erneute Vorschau) → „Mit einem Klick aktivieren“ (Bestätigungscode für hohes Risiko) → Echo pro Befehl, bei Fehler stoppen ohne Wiederholung, schließlich ein echtes SNMP GET sysDescr mit den neuen Parametern — nur ein Bestehen zählt als aktiviert. Zehn Marken: generisches Linux (net-snmp, installiert das Paket automatisch, falls es fehlt, auf echter Hardware verifiziert), Huawei/Cisco/H3C/Juniper/Arista/Fortinet/MikroTik/Dell/HPE (Befehle Zeile für Zeile gegen offizielle Befehlsreferenzen der Hersteller verifiziert; Marken ohne Verifizierung auf echter Hardware sind in der UI als „ausstehend für Produktionskalibrierung“ markiert — prüfen Sie die vollständigen Befehle auf einem Testgerät vor der Produktionsnutzung). Audit zeichnet nur Zugangsdaten-IDs und Befehlshashes auf, niemals Passwörter.

</details>

<a id="sec-components"></a>
<details>
<summary><b>Komponenten- und Versionsregistrierung (Schritt 2 des Bereitstellungsassistenten „Versionsregistrierung“)</b></summary>


- Die Komponentenbibliothek hat die Navigation der obersten Ebene verlassen: Komponenten-/Versions-/Artefaktregistrierung und Versionsverwaltung leben in der Schublade „Versionsregistrierung“ neben Schritt 2 „Versionen auswählen“ im Bereitstellungsassistenten; die alte Adresse /components leitet zum Assistenten um und öffnet diese Schublade. Die Registrierungsansicht stellt nur Registrierung und Versionen dar; sie stellt nicht direkt bereit.
- Richtlinie für Alertmanager-Kanäle: derzeit nur E-Mail / Webhook (Obergrenze Phase 1, andere Kanäle nicht integriert); der Titel der Komponentenschublade nennt nur ihren Zweck, die Planungsrichtlinie wird nur hier aufgezeichnet.
- Die Versionsverwaltung folgt VS-1: Ändern der Standardversion = genau ein Flip + Audit. Abdeckung des Docker-Kanals und offizielle Image-Digests sind im internen Verzeichnis.

</details>

<a id="sec-prometheus"></a>
<details>
<summary><b>Prometheus (Komponentenschlüssel: prometheus)</b></summary>


- Eine Plattform-Erweiterungskomponente, verschieden von der Scrape-Konfiguration von vmagent: Ihre eigene Konfigurationsdatei ist prometheus-server.yml (die Scrape-Konfiguration von vmagent ist prometheus.yml — keine Namenskollision); Standardversion v3.16.0, bereitstellbar über docker und systemd.
- Nutzung: Im Bereitstellungsassistenten prometheus wie jede Komponente ankreuzen → Version auswählen → Hosts auswählen → Kanal auswählen → seine Konfiguration in Schritt 5 bearbeiten (global/scrape_configs/remote_write/rule_files und andere Abschnitte der obersten Ebene) → Entwurf speichern und validieren (es hat eine dedizierte Konfigurationsvalidierung: falsche Felder der obersten Ebene oder Abschnittsformen werden mit Zeilennummern genannt) → Auftrag erstellen und ausliefern.
- Gesundheitsendpunkt /-/healthy (9090); nach der Bereitstellung registriert es sich automatisch als Datenquelle (Typ Prometheus) und kann durch grafana-Verknüpfung als Metrik-Datenquelle ausgewählt werden; vmagent kann per Remote Write hineinschreiben, danach sollte die Prüfung auf der Datenquellenseite up zeigen.
- Hinweis: Konfigurationsänderungen laufen über Konfigurationsaktualisierungsaufträge (automatisches Backup vor der Beauftragung; Backup-Fehlschlag lehnt den Auftrag ab); durch rule_files referenzierte Regeldateien müssen am gelandeten Pfad auf dem Zielhost existieren — das liegt bei Ihnen.

</details>

<a id="sec-categraf"></a>
<details>
<summary><b>Categraf (Komponentenschlüssel: categraf)</b></summary>


- Eine formale Komponente: im Bereitstellungsassistenten auswählbar, docker- / systemd-Kanäle auf derselben Kette wie andere Komponenten; Standard-Erfassungsintervall 60 Sekunden.
- Der Konfigurationsschritt des Assistenten schreibt die Hauptkonfiguration config.toml (Plattformvorlage): [global] nimmt den gewählten Hostnamen, providers=["local"]; [[writers]] standardmäßig der erste Host :8428 — ändern Sie es auf das echte Schreibziel; der Abschnitt [http] aktiviert das Lauschen auf :20090, Gesundheitsendpunkt /metrics (die Gesundheitsregel wird als zu verifizieren aufgezeichnet, bis Live-Prüfung sie ausfüllt; die Plattform gibt nicht vor, sie sei verifiziert).
- Die Nightingale-ibex- und Heartbeat-Abschnitte brauchen die Adresse des n9e-Servers, die die Plattform nicht fest codiert: Beide Abschnitte sind in der Vorlage aus und die Adresse leer; füllen Sie sie bei Bedarf aus.
- Die SNMP-Plugin-Konfiguration wird weiterhin pro Gerät auf der Seite „Konfigurationserzeugung“ erzeugt (conf/input.snmp/snmp.toml), eine separate Linie von der Bereitstellung der Komponente selbst: Unter systemd landet die Plugin-Konfiguration im selben Verzeichnis wie die Hauptkonfiguration und lädt über den lokalen Provider; unter docker wird heute nur die Hauptkonfigurationsdatei gemountet, und die Plugin-Konfiguration muss separat in /etc/categraf/input.snmp/ des Containers gelegt werden (bekannte Lücke).
- Versionszeilen (v0.5.24/v0.5.23/v0.5.22/v0.5.19) waren bei der Registrierung alle ausstehend für Verifizierung; Aufträge öffnen sich erst, nachdem digestfill die Image-/Asset-Digests nachfüllt.

</details>

<a id="sec-grafana-pack"></a>
<details>
<summary><b>Grafana-Panelpaket für Plattformkomponenten (wird automatisch bei der Bereitstellung von grafana ausgeliefert)</b></summary>


- Wenn grafana mit einer verknüpften Metrik-Datenquelle bereitgestellt wird, erzeugt die Plattform das Panelpaket „Plattformkomponenten“ neben dem Datenquellen-Provisioning, landend im Grafana-Ordner „Plattformkomponenten“ (Auslieferung über Datei-Provider). Gerätepanels verwenden den Gerätepanel-Kanal der MIB-Seite; die beiden vermischen sich niemals.
- Welche Panels enthalten sind, hängt von zwei Dingen ab: der Backend-Form hinter der Metrik-Datenquelle (VictoriaMetrics mit einem Knoten / VM-Cluster / Prometheus) plus Komponenten, die auf demselben Host oder im selben Auftrag wie grafana laufen (vmagent/vmalert/prometheus) — fehlende Komponenten bedeuten fehlende Panels.
- Panels referenzieren die Datenquelle über die Dashboard-Variable DS_METRICS, niemals eine fest codierte uid oder Adresse; uids tragen das feste Präfix mibui-plat-, und erneute Bereitstellung überschreibt dieselbe uid. Alte Dateien im Panelverzeichnis werden vor der Auslieferung gelöscht, sodass Zusammensetzungsänderungen (Komponente offline, Änderung der Backend-Form) keine veralteten Panels hinterlassen.
- Grafana ohne verknüpfte Metrik-Datenquelle: Das ganze Paket wird übersprungen, der Grund wird im Detail des Bereitstellungsauftrags geschrieben, und der Auftrag wird nicht blockiert. Damit Panels Kurven zeichnen, müssen die eigenen /metrics dieser Komponenten bereits in die gewählte Datenquelle gescrapet sein.

</details>

<a id="sec-credentials"></a>
<details>
<summary><b>Zugangsdaten (/credentials)</b></summary>


- Benannte Profile; Klartext hinein, verschlüsselt im Ruhezustand, maskiert heraus; ändern Sie ein Profil einmal und jede Referenz folgt.
- Rotation (Profilzeile „Rotieren“): zustandsbehaftete Rotation in drei Schritten — zuerst Konnektivität mit dem neuen Passwort gegen Geräte/Instanzen testen, die das Profil referenzieren; Referenzen erst umschalten, nachdem der Test besteht, wobei das alte Passwort für 24h Rollback mit einem Klick behalten wird; wenn der Test fehlschlägt, schaltet nichts um und die fehlschlagenden Objekte werden genannt. Die ganze Rotation wird auditiert. Einfache Bearbeitungen (keine Rotation) wirken sofort ohne Testen — verwenden Sie Rotation für wichtige Zugangsdaten.
- SNMP-Zugangsdaten sind plattformweit nur lesend; v3-Passwörter sind Secret-Slot-Nutzlasten (#auth/#priv zeichnen nur Schlüsselslots auf).
- Schreib-Communities / Schreibberechtigungen können nicht profiliert werden; eine Community-Zeichenkette ist nur lesendes Material und wird nach der Profilierung niemals zurückgegeben.
- Beim Bearbeiten eines Profils behält das Leerlassen von Secret/Passwort den aktuellen Wert; SSH-Privatschlüssel nehmen vollständigen OpenSSH-PEM-Text; SSH-Passwörter sind eine Notlösung — bevorzugen Sie Privatschlüssel; api_token-Zugangsdaten unterstützen keine zustandsbehaftete Rotation, bearbeiten Sie das Profil direkt.
- Inspektion der Zugangsdaten = ein einzelnes GET sysUpTime.0 an jedes Gerät, das das Profil referenziert; Klassifizierungsänderungen werden auditiert.

</details>

<a id="sec-mib"></a>
<details>
<summary><b>MIB-Bibliothek und OID-Baum (/mib-library, /mib-oid)</b></summary>


- MIB-Pakete müssen drei Validierungen bestehen — Syntax, IMPORTS-Vollständigkeit, Objektdefinitionen; fehlgeschlagene Pakete betreten niemals den OID-Baum. Der OID-Baum projiziert nur verifizierte Pakete und voreingestellte Seeds; Herkunft der Auswahl ist vendor_mib | rfc | measured.
- Import in die MIB-Bibliothek: lose Dateien über POST /api/mib-packages, zip-Pakete über POST /api/mib-packages/import; Marken verifiziert nach Bereich der Unternehmensnummer (Huawei 2011 / H3C 25506 / Cisco 9).
- Die Blacklist schützt vor riesigen Tabellen / Walks des ganzen Baums (Teilbaum-Wurzeln bei und unter mib-2 sind immer blockiert); Live-Tests an einem Punkt verwenden die Zugangsdaten des Geräteprofils (kein Ausfüllen von Hand), und Fehlschlag-Klassifizierungen für falsche OIDs/Blacklist-Treffer werden so aufgezeichnet, wie sie sind.
- Hochladen eines MIB-Pakets = erneutes Hochladen einer neuen Version bei Upgrade; alte Versionen werden behalten. Der OID-Baum wird aus Kompilierungsergebnissen aufgebaut, unterscheidet Skalare/Tabellen mit INDEX, Segment für Segment gezeigt; das Skalar-Instanzsuffix .0 ist immer vorhanden.
- Bei leerer MIB-Bibliothek importieren Sie Dateien oben (.mib/.my/.txt oder .zip) oder registrieren Sie ein Verzeichnis über „Quelle scannen“ — das Scannen zeigt zuerst eine Vorschau und nimmt erst nach Bestätigung auf; klicken Sie auf eine Versionspaket-Karte für Details auf Dateiebene und Lücken.

</details>

<a id="sec-templates"></a>
<details>
<summary><b>Vorlagen-Assets (zurückgezogen)</b></summary>

- Die Seite registrierte nur, renderte niemals, mit null Referenzen auf das Vorlagensystem von Konfigurationserzeugung/Assistent; der Seitenleisten-Eintrag und die Seite sind entfernt. Backend-Register-Tabellen und APIs bleiben so, wie sie sind (0 Zeilen); ihre Wiederherstellung braucht ein neues Projekt.

</details>

<a id="sec-quality"></a>
<details>
<summary><b>Erfassungsqualität (/quality)</b></summary>


- Verdrahtet mit GET /api/quality/silent-devices und POST /api/health/synthesis/run; Stille wird als Zusammenführung aus vier Quellen „Quelle 4 Datenfrische“ = down beurteilt.
- Regel: die neueste Zusammenführungsrunde aus vier Quellen verbrauchen, keine separate Beurteilung; eine leere Liste ≠ keine Stille — ohne Zusammenführungsaufzeichnung ist available=false und eine Gesundheits-Zusammenführungsrunde muss zuerst laufen.
- Stille Komponenteninstanz = bereitgestellt mit Datenebene Quelle 3 down (up=0 kontinuierlich über die Schwellenzyklen hinaus); Hinweise auf fehlende Serien verwenden den Selektor wieder, der bereits während der Zusammenführung belegt wurde (Detail.selector + samples=0), keine zweite Abfragebeurteilung.
- Grenzen: Sonderfall Abfall der Sample-Anzahl >30 %, Sonderfall sysUpTime-Rücklauf mit strukturierter Fehlschlag-Klassifizierung und Hintergrund-Periodenplanung sind noch nicht verdrahtet.

</details>

<a id="sec-logs"></a>
<details>
<summary><b>Protokolle (/logs)</b></summary>


- Verdrahtet mit L1 POST /api/logs/search (Plattform / Bereitstellung / Aufgabe, Zeitfenster ≤90 Tage, Ebene, Mehrbegriff-AND, page_size ≤500, Keyset-Cursor); Scan-Schutzgeländer Plattform≤20000 / Bereitstellung≤2000 / Aufgabe≤20000.
- Grenze (WP-08): Monatliches Sharding von Geräte-Syslog und FTS5 sind noch nicht verdrahtet; Filter device_id / group_id / severity_max / facility / program werden vorerst nicht unterstützt.

</details>

<a id="sec-events"></a>
<details>
<summary><b>Ereigniszentrum (/events)</b></summary>


- Nur lesende Filterung und Paginierung; die API zum Markieren als gelesen liegt außerhalb des aktuellen Vertrags. Filterfelder stimmen mit API-Parametern überein: kind (Ereignistyp, z. B. deploy_failed), severity (info/warn/error), read, from/to (Zeitfenster).
- Die Leseseite liest nur platform_events (Bereitstellung/Backup/Gesundheit und andere Plattformereignisse), strikt getrennt von Agent-Nachfüllberichten (agent_events), Aufgabenströmen (task_events) und SNMP Traps. Erzeuger-Verdrahtung: Bereitstellungs-Engine (eine Zeile pro echtem Auftragsfehlschlag), Backup (je eine Zeile für Erfolg/Fehlschlag), Gesundheitszusammenführung (eine Zeile pro abgeschlossener Runde).

</details>

<a id="sec-audit"></a>
<details>
<summary><b>Audit (/audit)</b></summary>


- Audit-Protokolle sind nur anhängbar: Die Abfrage-API hat keinen Update-/Delete-Einstieg, und diese Seite hat keinen Bearbeitungseinstieg.
- Aufgezeichneter Umfang: Auftragserstellung und Zustandsübergänge, Konfigurationsauslieferung und -übernahme, Profilierung/Rotation/Inspektion von Zugangsdaten, Zurückziehen von Instanzen und Rollback der ganzen Gruppe, Bestätigungen für Operationen mit hohem Risiko, Scharfschalten von Backup und Wiederherstellung, Anmeldung und Kontoänderungen — alle Schreiboperationen vollständig auditiert (wer, wann, auf welchem Objekt, was getan wurde, Ergebnis).
- Nutzung: nach Objekttyp (z. B. host / deploy_order / credential) und Aktion filtern, durch die Zeit zurückblättern; das aktuelle Filterergebnis für Aufbewahrung oder Audit-Auslieferung exportieren. Audit ist eine nur lesende Beweisfläche: Keine Geschäftsoperation auf der Seite schreibt vorhandene Audit-Zeilen um.

</details>

<a id="sec-tasks"></a>
<details>
<summary><b>Aufgabenzentrum und Aufgabendetail (/tasks)</b></summary>


- Aufgaben werden von der Ausführungs-Engine in die Warteschlange gestellt; bei Neustart des Ausführers beurteilt der Startabgleich übrig gebliebene Aufgaben in terminale Zustände; Ereignisquelle task_events (monotones seq), erneutes Verbinden füllt nach last_seq nach.

</details>

<a id="sec-setup"></a>
<details>
<summary><b>Erster Start (/setup)</b></summary>


- Zwei Schritte: den Masterschlüssel der Plattform festlegen → das Admin-Konto erstellen. Andere Funktionen sind nicht verfügbar, bis beide abgeschlossen sind; danach schließt sich dieser Assistenteneinstieg dauerhaft und Sie landen auf der Übersicht.
- Der Klartext des Masterschlüssels wird nur einmal gezeigt: sofort exportieren und speichern, getrennt von Backups aufbewahrt; ihn zu verlieren macht Zugangsdaten unwiederherstellbar.

</details>

<a id="sec-settings"></a>
<details>
<summary><b>Einstellungen (/settings)</b></summary>


- Verdrahtete Schreiboperationen: Backup erstellen POST /api/backups, Scharfschalten der Wiederherstellung POST /api/backups/:id/restore (Dateien stoppen-und-austauschen), Konto erstellen/bearbeiten/deaktivieren POST/PUT/DELETE /api/users.
- Bestätigungscode für Operationen mit hohem Risiko (die Karte „Bestätigungscode für Operationen mit hohem Risiko“ auf der Einstellungsseite): Im Modus ohne Anmeldung erfordern Operationen mit hohem Risiko wie Zurückziehen, Rollback der ganzen Gruppe, Konfigurations-Rollback und Backup-Wiederherstellung einen sekundären Bestätigungscode (Schutz gegen skriptgesteuerte Fehlaufrufe). Der Code wird serverseitig vom Bereitsteller konfiguriert (MIBUI_DANGER_CONFIRM_CODE); ihn auf der Einstellungsseite einzugeben behält ihn nur in dieser Seitensitzung (beim Schließen gelöscht), und er wird bei der Ausführung von Operationen mit hohem Risiko automatisch angehängt.
- Regel zur Backup-Wiederherstellung: Wiederherstellung = Dateien stoppen-und-austauschen. Die API verifiziert sha256, macht automatisch ein Backup vor der Wiederherstellung, erzeugt das Wiederherstellungsskript und setzt den Zustand ausstehender Wiederherstellung; Dateiaustausch und Neustart werden vom Skript im gestoppten Zustand erledigt. Die Masterschlüsseldatei wird nicht in Backups gepackt (Entschlüsselung von Zugangsdaten nach Wiederherstellung hängt vom ursprünglichen Masterschlüssel ab, der getrennt von Backups aufbewahrt werden muss).
- Geplante Backups (Karte „Geplantes Backup und Backup-Verzeichnis“ auf der Einstellungsseite): Schnappschüsse der Plattform-DB in Intervallen, nur die neuesten N behaltend; mit eingeschaltetem „automatisches Backup vor großen Aktionen“ wird automatisch ein Backup vor Bereitstellungsbeauftragung / Rollback des ganzen Auftrags / Deinstallationsausführung gemacht; Wiederherstellung mit einem Klick = nach dem Scharfschalten tauscht die Plattform beim nächsten Start automatisch die DB aus (zuerst automatisches Vor-Backup), und das Scharfschalten kann widerrufen werden (DELETE /api/backup-restore/pending). Drei Backup-Regeln: Geplante und Vor-Aktion-Backups behalten nur die neuesten N, ältere löschen sich automatisch; manuelle Backups und Backups vor Wiederherstellung werden niemals automatisch gelöscht. Backup-Einstellungen selbst leben in der Plattform-DB, sodass die Wiederherstellung eines alten Backups auch die Einstellungen jener Zeit wiederherstellt.
- Grenzen: Globales Speichern von Einstellungen nach SPEC B15 (Schwellen/Parallelität/Aufbewahrung/health_policies) und eigenständiger Export/Rotation des Masterschlüssels sind noch nicht verdrahtet.

</details>

<a id="sec-backup"></a>
<details>
<summary><b>Backup und Wiederherstellung (Einstellungsseite)</b></summary>


- Drei Backup-Arten: **geplante Backups** (Karte „Geplantes Backup und Backup-Verzeichnis“ auf der Einstellungsseite, Schnappschüsse der Plattform-DB in Intervallen), **Vor-Aktion-Backups** (automatisch vor großen Aktionen wie Installation / Rollback des ganzen Auftrags / Deinstallation / Konfigurationsaktualisierungsbeauftragung gemacht; Backup-Fehlschlag lehnt den Auftrag ab, siehe Bereitstellungszentrum), **manuelle Backups** („Backup erstellen“ in der Backup-Liste). Plus das **Backup vor Wiederherstellung**: automatisch gemacht, wenn das Scharfschalten der Wiederherstellung ausgeführt wird.
- Aufbewahrung: Geplante und Vor-Aktion-Backups behalten jeweils nur die neuesten N (in der Einstellungskarte änderbar; aktueller Plattformwert 1), ältere löschen sich automatisch; manuelle und Vor-Wiederherstellungs-Backups werden niemals automatisch gelöscht — löschen Sie sie manuell in der Backup-Liste.
- Wiederherstellung = den DB-Austausch scharfschalten: Klicken auf „Wiederherstellen“ in einer Backup-Zeile schaltet es scharf — die API verifiziert die Backup-sha256, macht automatisch ein Backup vor der Wiederherstellung, erzeugt das Wiederherstellungsskript und setzt den Zustand „ausstehende Wiederherstellung“; der tatsächliche Dateiaustausch geschieht beim nächsten Plattformstart im gestoppten Zustand (Stoppen-und-Austauschen), wonach die Plattform im Zustand zur Backup-Zeit ist. Das Scharfschalten kann widerrufen werden (DELETE /api/backup-restore/pending); nach Widerruf betritt der nächste Start wie üblich die vorhandene DB. Die ganze Wiederherstellung wird auditiert und als Plattformereignisse aufgezeichnet.
- Der Masterschlüssel wird nicht in Backups gepackt: Backups enthalten nur die Plattform-DB; Entschlüsselung von Zugangsdaten nach Wiederherstellung hängt von der ursprünglichen Masterschlüsseldatei ab, die getrennt von Backups aufbewahrt werden muss (siehe „Erster Start“). Backup-Einstellungen leben in der Plattform-DB, sodass die Wiederherstellung eines alten Backups auch die Backup-Einstellungen jener Zeit wiederherstellt.

</details>

<a id="sec-version-tool"></a>
<details>
<summary><b>Werkzeug zum Nachfüllen von Versions-Digests (Ops-Befehl)</b></summary>


- digest_pending-Zeilen in Komponentenversionen können offline mit dem Werkzeug nachgefüllt werden: backend/cmd/digestfill berechnet sha256 aus offiziellen Quellen und registriert ihn (nur wirklich vom Werkzeug berechnete Digests werden geschrieben; wenn es nicht berechnen kann, bleibt die Zeile ausstehend — niemals erfunden).

</details>

<a id="sec-datasources"></a>
<details>
<summary><b>Datenquellen (Seite „Datenquellen“ der Ops-Gruppe)</b></summary>


- Datenquellen sind Entitäten erster Klasse: Name, Typ (VictoriaMetrics/Prometheus/VictoriaLogs/Loki), Abfrageadresse, Schreibadresse, Authentifizierung, Notizen. Zwei Ursprünge:
  - **Externe Registrierung**: „Datenquelle hinzufügen“ auf der Datenquellenseite registriert eine vorhandene externe Datenquelle; bei Metriktypen leitet eine leere Schreibadresse aus der Abfrageadresse + /api/v1/write ab. Sie wird sofort nach der Registrierung einmal geprüft.
  - **Von der Plattform bereitgestellt**: vmauth, VictoriaMetrics mit einem Knoten, vmselect, vminsert, Prometheus, VictoriaLogs und Loki, die von der Plattform bereitgestellt werden, registrieren sich nach der Bereitstellung automatisch (Ursprung markiert als „von der Plattform bereitgestellt“), mit Adressen, die Instanz-Endpunkten folgen; solche Zeilen können nur Notizen bearbeitet haben und können hier nicht gelöscht werden (automatisch mit Deinstallation der Instanz entfernt).
- Zustand leitet sich nur aus Prüfung ab: verfügbar (Echtzeit-Abfrage-/Gesundheitsendpunkt durchgeprüft), unbestätigt (noch nicht geprüft, oder der Endpunkt erfordert Authentifizierung — Prüfung trägt keine Zugangsdaten, Zustand bleibt grau), unerreichbar (Prüfung fehlgeschlagen, Grund notiert). Die Plattform synchronisiert + prüft alle 2 Minuten; die Seite bietet manuelles „Synchronisieren und prüfen“ oder pro Zeile „Prüfen“.
- Nutzung: Schreibziel von vmagent, Datenquelle von vmalert und Metrik-/Protokoll-Datenquellen von grafana wählen alle aus dieser einen Liste (die „Datenquelle verknüpfen“ im Konfigurationsschritt des Bereitstellungsassistenten). Wenn keine geeignete Datenquelle im Selektor existiert, klicken Sie auf „Datenquelle hinzufügen“, um eine vorhandene externe vor Ort zu registrieren; sie wählt sich automatisch aus und speichert die Verknüpfung, ohne den Assistenten verlassen zu müssen.
- vmagent erhält victoria-metrics nicht mehr zwangsvervollständigt: Die Bereitstellung von vmagent installiert nur es selbst; das Schreibziel wird im Konfigurationsschritt aus Datenquellen ausgewählt, oder der Vorlagen-Standard (Loopback auf einem Host) gilt, und Verknüpfungen können später in der Konfigurationsverwaltung hinzugefügt werden, gefolgt von erneuter Bereitstellung.
- Grenzen: Eine durch Komponentenverknüpfungen belegte Datenquelle kann nicht gelöscht werden (zuerst entknüpfen); remoteWrite/remoteRead von vmalert folgen keinen Datenquellen-Verknüpfungen (in Cluster-Form verwendet das Zurückschreiben des Zustands die Schreibebene, einen anderen Peer als die Abfrageebene); grafana-Datenquellen-Verknüpfungen wirken über Provisioning-Dateien, die bei der grafana-Bereitstellung geschrieben werden — nach Änderung der Verknüpfungen grafana erneut bereitstellen.

</details>

<a id="sec-panel-builder"></a>
<details>
<summary><b>Panel-Builder (Seite „Panel-Builder“ der Ops-Gruppe)</b></summary>



- Nutzung: den Build benennen → eine registrierte Metrik-Datenquelle auswählen → Daten auswählen → „Panels erzeugen“ → „Vorschau“, um Diagramme zu sehen → „Build speichern“ → unter „An Grafana ausliefern“ die Ziel-grafana-Instanz und Zugangsdaten auswählen, ihre Datenquelle lesen und auswählen → „Ausliefern“. Builds können erneut bearbeitet und erneut ausgeliefert werden, wobei dasselbe Dashboard durch dieselbe uid ohne Duplikate überschrieben wird.
- Zwei Wege zur Datenauswahl: ① Komponentenmetriken — die Metrikliste wird live aus der gewählten Datenquelle nach Job gruppiert abgefragt (Plattform-Scrape-Jobnamen sind Komponentennamen); kreuzen Sie einfach Metriknamen an. ② SNMP-Gerätemetriken — wählen Sie ein Gerät und kreuzen Sie dann OIDs aus der MIB-Panel-Zuordnungstabelle an (dieselbe Tabelle und Konstruktion wie der Gerätepanel-Generator panelgen).
- PromQL wird von der Plattform zusammengestellt: einfache Metriken als `metric{job="component"}`; Zähler (`*_total`/`*_count`) automatisch in `rate(...[4m])` verpackt (Fenster aus dem 60-Sekunden-Scrape-Intervall abgeleitet); SNMP-Panels nach Form der Zuordnungstabelle zusammengestellt (Ratenklasse rate×8, Statusklasse Rohwerte mit übersetzten Enum-Namen). Jedes Panel in der Liste zeigt seine finale PromQL.
- Vorschau: Die Plattform führt query_range direkt gegen die Datenquelle aus; Panels ohne Daten oder mit einer nicht prüfbaren Datenquelle nennen den Grund pro Panel — keine leeren Diagramme. Vor der Auslieferung führt die Plattform erneut eine Sofortabfrage pro Panel aus; jedes Panel ohne Daten blockiert den ganzen Auftrag namentlich — leere Diagramme werden niemals ausgeliefert.
- Grenzen: Vorschau- und Vor-Auslieferungs-Datenprüfungen tragen keine Datenquellen-Zugangsdaten (dieselbe Regel wie Prüfung) — wenn der Datenquellen-Endpunkt Authentifizierung erfordert, werden Fehler so gemeldet, wie sie sind; die Auslieferung läuft über die Ziel-Grafana-API mit einer aus dem Zugangsdaten-Tresor ausgewählten Zugangsdaten (API-Schlüssel oder „Benutzer:Passwort“). SNMP-Panels erfordern, dass Gerätedaten bereits in der gewählten Datenquelle sind (vmagent scrapet snmp-exporter und schreibt sie); andernfalls zeigt die Vorschau keine Daten und die Auslieferung wird blockiert — erwartetes Verhalten, kein Fehler. Das Gerätepanelpaket (Gerätepanel-Auslieferung auf der MIB-Seite) ist ein separater vorhandener Kanal, der mit dem Builder koexistiert.
- Titelregel: Grafana-Paneltitel tragen nur den semantischen Namen (den Namen der Geschäftsbedeutung der Metrik), niemals Geräte-/Objektnamen — Objektnamen gehen in Legenden und Panelbeschreibungen; die einzige Ausnahme sind Einzelobjekt-Panels, betitelt „semantischer Name · Objektname“ (semantischer Name zuerst). Dashboard-Titel und -Beschreibungen tragen die ausgewählte Objektliste. Die Vorschau in der Plattform ist zweizeilig (kleiner grauer Objektname + heller semantischer Name), was nicht mit der Regel auf Grafana-Seite in Konflikt steht.
- Darstellung mehrerer Geräte: Dieselbe Metrik über mehrere Geräte hinweg verschmilzt zu einem Diagramm (Legende unterscheidet Geräte), niemals ein Diagramm pro Gerät; bei vielen Geräten zeichnet das Diagramm nur TopN-Kurven, der Rest wird in der Panelbeschreibung aufgeführt, und das Eintauchen in ein einzelnes Gerät verwendet den Gerätepanel-Kanal.

</details>

<a id="sec-states"></a>
<details>
<summary><b>Vier Statusfarben</b></summary>


- OK (grün) / Warnung (gelb) / abnormal (rot) / unbekannt (grau); die Legende ist auf keiner Seite gekachelt — fahren Sie über irgendein Statusabzeichen, um die Vier-Farben-Referenz zu sehen. Unbekannt ist immer grau; die Plattform färbt Unbekannt niemals grün.

</details>

</details>
