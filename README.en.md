[简体中文](README.md) | **English** | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Español](README.es.md) | [Français](README.fr.md) | [Deutsch](README.de.md) | [Português](README.pt.md) | [Русский](README.ru.md) | [العربية](README.ar.md) | [हिन्दी](README.hi.md) | [Bahasa Indonesia](README.id.md) | [Tiếng Việt](README.vi.md) | [ไทย](README.th.md)

# mibui-fusion — SNMP Monitoring Platform

**An SNMP monitoring platform with MIB/OID as first-class citizens.**

Device onboarding and collection, dual-channel (systemd / Docker) deployment and configuration delivery for monitoring components, cluster deployment, a relationship graph, and health synthesis — from importing a vendor MIB to seeing charts in Grafana, without hand-writing a single line of collection config. All 29 registered components are deployable (Topology Exporter and Redfish Exporter use the systemd channel and are registered as pending production calibration); topology and redfish-exporter run over systemd (official artifacts registered and verified with real deployments; no official Docker image exists, closed per policy).

[![GitHub stars](https://img.shields.io/github/stars/Oumu33/snmp-mib-ui?style=flat-square&logo=github)](https://github.com/Oumu33/snmp-mib-ui)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![Components](https://img.shields.io/badge/Components-29-7c3aed?style=flat-square)
![Config engines](https://img.shields.io/badge/Config%20engines-3-059669?style=flat-square)

![Relationship graph](docs/images/graph.png)

*Relationship graph (the core page): a component graph generated automatically from real deployments, links, and collection state. Who collects whom, who writes to which storage, and which links are unknown — visible at a glance. Unknown is never painted green.*

## How it works

![Architecture](docs/images/architecture.svg)

1. **Onboard and select**: register devices and credentials, import vendor MIBs. OID selection defaults to direct MIB parsing; semantic mapping only enhances, never gates.
2. **Measure first, then generate**: the config wizard tests each OID against the real device; only OIDs that return values are selected. Faulty OIDs are explicitly kept or dropped — if they fail the test, no config is generated from them.
3. **Generate config**: three engines generate snmp.yml and the vmagent scrape config as a pair, based on selection and links. The write destination is written into the config itself, not hidden in deployment flags.
4. **Merge, deliver, deploy**: configs are merged, never overwritten. The 29 registered components deploy over systemd / Docker; the host Agent only writes files, reloads, and reports per order.
5. **Chart and synthesize**: the panel builder auto-configures charts by semantics and delivers them to Grafana; the platform continuously probes components and data sources and synthesizes the overview and relationship graph.

## Screenshots

### Platform overview

![Platform overview](docs/images/overview.png)

*Global counters, health panels, and recent deployments/anomalies on one screen, all synthesized from live probes, with the data timestamp at the top.*

### Relationship graph

![Relationship graph](docs/images/graph.png)

*Component layer / device topology layer / overlay layer; every edge corresponds to a real link or collection relationship.*

### Deploy wizard

![Deploy wizard](docs/images/deploy-wizard.png)

*Pick components, versions, hosts, and mode, then confirm the config file in the rendered editor before ordering.*

### Config generation wizard

![Config generation wizard](docs/images/config-gen.png)

*Eight steps to generation: summary, validation results, and the full snmp.yml preview on one screen; delivery comes after the version is saved.*

### Cluster deployment

![Cluster deployment](docs/images/cluster.png)

*Pick hosts, assign roles, and order on one screen; group state follows live verification only, and rollback is marked only after real stop-and-empty checks.*

### Panel builder

![Panel builder](docs/images/panel-builder.png)

*Pick a data source and devices, tick a few metrics, and get real charts (aggregate / top 10 / list / status wall) on the spot, then deliver to Grafana.*

> UI decluttering policy: how-to documentation lives in this README; the UI keeps only the operations themselves, with no walls of explanatory text — pages retain only field labels, step titles, and ⓘ click-to-open tips.

## Deployment

### Option 1: Docker (recommended)

One container serves both UI and API on port 3001; data lives in the named volume `mibui-data`.

The image is published to Alibaba Cloud Container Registry (friendly for pulls from China). Pick the command for your machine architecture and run it directly (no need to clone the repo):

**x86_64 (amd64, typical PC / server):**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-amd64
```

**ARM64 (Raspberry Pi / ARM server / Apple Silicon):**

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


Note: `latest` / `v3.0.0` are multi-architecture manifests; Docker will also pull the right architecture automatically. Versioned per-architecture tags work the same way: `v3.0.0-amd64`, `v3.0.0-arm64`.

Or use compose (save the following as `docker-compose.yml`, then `docker compose up -d`):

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

To build locally: clone this repo, comment out the `image:` line in `docker-compose.yml`, uncomment `build: .`, then `docker compose up -d --build`.

Open `http://<host>:3001`. First launch runs a two-step wizard: set the master key → create the admin account, then log in. Data persists in the `mibui-data` volume (`/app/data` in the container, including `platform.db`, the master key `master.key`, backups, and deployment artifacts); restarting/upgrading the container keeps the data. `docker compose down` keeps the volume; only `docker compose down -v` wipes it.

Optional environment variables (in the `environment` section of `docker-compose.yml`):

- `MIBUI_VERIFY_VM_BASE_URL`: VictoriaMetrics base URL (evidence source for deployment verdicts), default `http://127.0.0.1:8428`; if VM runs on the host, use `http://host.docker.internal:8428`.
- `TZ`: timezone; defaults to the image setting, `Asia/Shanghai` in the compose example.

To change the port, edit the left side of `ports` in `docker-compose.yml` (e.g. `"8080:3001"`).

### Option 2: Build from source

Requires Go 1.26 and Node 22.

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o server ./cmd/server && cd ..
mkdir -p run && cp backend/server run/ && cp -r backend/migrations backend/seed run/
mkdir -p run/configs && cp deploy/server.docker.yaml run/configs/server.yaml
cp -r frontend/dist run/web
cd run && MIBUI_WEB_ROOT=$PWD/web ./server
```

Open `http://<host>:3001` and complete the same two first-launch steps. Data lives in `data/` under the run directory (`platform.db`, master key, backups, artifacts) — back up the whole directory. Listen address, data paths, etc. are set in `configs/server.yaml`.

## Feature documentation

<details>
<summary><b>Feature documentation (click to expand all sections)</b></summary>

### Contents

- [Relationship graph (/)](#sec-graph)
- [Deploy wizard (/deploy-wizard)](#sec-deploy-wizard)
- [One-click component linking (deploy wizard config step)](#sec-links)
- [Config management (/config-management)](#sec-config-management)
- [Config generation wizard (/config) — three engines, eight steps](#sec-config-gen)
- [Platform overview (/overview)](#sec-overview)
- [Deploy center (/deploy-center)](#sec-deploy-center)
- [Cluster deployment (/cluster-deploy)](#sec-cluster)
- [Nightingale group deployment (component key: nightingale)](#sec-nightingale)
- [Hosts and host detail (/hosts)](#sec-hosts)
- [Devices (/devices)](#sec-devices)
- [Component and version registration (deploy wizard step 2)](#sec-components)
- [Prometheus (component key: prometheus)](#sec-prometheus)
- [Categraf (component key: categraf)](#sec-categraf)
- [Grafana platform-component panel pack (delivered automatically with grafana)](#sec-grafana-pack)
- [Credentials (/credentials)](#sec-credentials)
- [MIB library and OID tree (/mib-library, /mib-oid)](#sec-mib)
- [Template assets (retired)](#sec-templates)
- [Collection quality (/quality)](#sec-quality)
- [Logs (/logs)](#sec-logs)
- [Event center (/events)](#sec-events)
- [Audit (/audit)](#sec-audit)
- [Task center and task detail (/tasks)](#sec-tasks)
- [First launch (/setup)](#sec-setup)
- [Settings (/settings)](#sec-settings)
- [Backup and restore (settings page)](#sec-backup)
- [Version digest backfill tool (ops command)](#sec-version-tool)
- [Data sources (Ops group "Data sources" page)](#sec-datasources)
- [Panel builder (Ops group "Panel builder" page)](#sec-panel-builder)
- [Four status colors](#sec-states)

Each section is collapsed by default; click to read it in full.

<a id="sec-graph"></a>
<details>
<summary><b>Relationship graph (/)</b></summary>



- Click a node / edge / host group for details; gray = unknown state, and unknown is never painted green.
- Edges come from real registrations: instance deployment relationships and links stored by "one-click component linking" form the graph automatically. When a peer is uninstalled or its address changes, the edge and link are marked stale with a reason, never silently kept.

</details>

<a id="sec-deploy-wizard"></a>
<details>
<summary><b>Deploy wizard (/deploy-wizard)</b></summary>



- Six steps: pick components → pick versions → pick hosts → deployment mode → config files → preview and order. Deployment execution is open.
- The version step uses the platform-wide VersionPicker: select from a dropdown, no hand-typed version numbers. Options are versions locked with evidence in the version registry (version + official source + sha256, aligned with the prep ledger); empty sets are shown as-is.
- The config step shows the full configgen output, editable via the platform draft channel with validation; it is the same config_versions row pinned by the order — the frontend never assembles its own copy.
- The order idempotency key is the plan hash; dry_run is a real precheck, execute is real execution.
- Template mode (checkbox on the host step): pick no host and generate a "template version, unbound to any host" config from platform defaults, to preview/edit the template first. Template versions cannot be delivered directly; enabling it clears checked hosts, and checking any host exits template mode.
- Execute artifact registration: systemd components must register local artifacts one by one (paths must be inside the platform artifact directory); for docker-mode components the image is the artifact (verified against the locked digest), no registration needed.
- dry_run orders write nothing to disk (the config step shows skipped explicitly); on-disk hash reconciliation appears in the execute order receipt.
- Component step: checking a component auto-includes all dependencies; refusing dependencies while missing them is blocked by the preview API.
- Host step: only onboarded hosts are selectable; non-onboarded/retired hosts are blocked.
- Mode step: per component, choose systemd or docker; different modes mean different plans. Docker images deploy via compose against the locked digest. "Detect Docker" probes live and writes back to the host record, and deployment prechecks re-probe.
- Preview/order step: install orders carry the version fixed in the config step — unmodified components use the generated original, modified ones use the validated draft.
- The component step is a tile grid: all components on one screen (names only), click a tile to toggle; unregistered components show as disabled tiles.
- Image pull acceleration (two layers): ① image prefix (Settings "Image pull acceleration", admin only): the official registry is always the default and source of truth; you may set one mirror registry prefix, or leave it empty for direct official pulls. With a prefix, pulls try the prefix first and still verify against the locked digest (mismatch = reject); if the prefix fails or the digest mismatches, it falls back to the official source automatically. The platform ships no built-in public mirror addresses. ② order pre-warming: after an execute deployment order is created, the platform pre-pulls the images it needs, by locked digest, to each target host, so the formal deploy step hits locally. Pre-warm results are recorded in the order's task events; pre-warm failure does not block the order (the formal step pulls again itself); dry_run precheck orders do not pre-warm.

</details>

<a id="sec-links"></a>
<details>
<summary><b>One-click component linking (deploy wizard config step)</b></summary>


- Fields that need a peer address in the config (the "next hop" kind in the wizard's right panel) no longer need hand-filling: under the field, "Link deployed component" lists peers already deployed on the platform (component @ host + the full address that will be written). Check one and click "Save link and rewrite config"; the platform assembles the address from the peer's host and registered port and rewrites the config in full. Then save the draft, validate, and order as usual — no touching the config file.
- Only peers in running state are selectable; peers with abnormal state or missing endpoints (host without a management IP, component without a registered port) are grayed out with reasons. Multi-select fields: vmagent remote write (multiple peers, multiple flags), vminsert/vmselect storageNode (comma-joined); the rest are single-select.
- Linked peers are listed under the field and can be unlinked one by one: after unlinking, the config is rewritten from the remaining peers; unlinking all restores the pre-link value.
- Links are stored and automatically enter the relationship graph (link edges). When a peer changes host/port or is uninstalled, the old link is flagged "address changed / peer gone" instead of silently pointing at the old address — re-check and save to update the config to the current address.
- Linking is per single host: with multiple hosts selected in the wizard, deploy per host first, then link in a single-host wizard.
- Currently linkable fields: vmagent/alloy remote_write (peers vmauth, victoria-metrics, vminsert), telegraf output (victoria-metrics, vmauth), promtail push (loki, victoria-logs), vminsert/vmselect storageNode (vmstorage).
- vmagent remote write is the exception (flag-type link): vmagent only honors startup flags and its scrape config parser explicitly rejects a remote_write section — the link is only stored, the config file is untouched, and at docker deploy time the platform generates -remoteWrite.url flags from the links into the container arguments; after changing links, redeploy vmagent to apply. Link state feeds the plan hash, so re-ordering after a link change is not swallowed by idempotent replay. Under the systemd channel, vmagent flags live in the unit file; this follows once unit generation catches up.
- Under the docker channel, vminsert/vmselect -storageNode is likewise rendered by the platform at deploy time: the linked value if a storageNode link exists, otherwise the peer host's reachable address (<host management IP>:8400/8401) — no longer the unreachable in-container 127.0.0.1.

</details>

<a id="sec-config-management"></a>
<details>
<summary><b>Config management (/config-management)</b></summary>


- Standalone entry (Ops group): configs of all deployed components are auto-onboarded, with a full first-screen inventory (host/component/current version/drift state/health); existing instances can be onboarded in one click. Drift "unknown" means never delivered or not onboarded (no active version to compare against). The in-row "link targets" are the carrier files the real version is mounted on (click to manage; one carrier can hold multiple versions).
- In-row actions: view version history, deliver a chosen version, trigger drift reconciliation, adopt-and-confirm (when host state differs from the platform, view the diff first, then decide to adopt it as a platform version or overwrite by delivery). Drift reconciliation only compares host file hashes against the active version and marks — never overwrites. Adoption pulls the host's current file back as a platform draft that becomes the active version on confirmation (good for first alignment after onboarding).
- Five checks run automatically before delivery: content hash matches the validated object, active version not changed by someone else, confirm differences when the baseline is not the current active version, double-confirm module-removal/auth-class changes, and the component's apply method is verified. Any failure blocks with reasons listed.
- After the deploy channel finishes, onboarding state is written back automatically — no manual registration.

</details>

<a id="sec-config-gen"></a>
<details>
<summary><b>Config generation wizard (/config) — three engines, eight steps</b></summary>



The three collection engines (SNMP, Telegraf, Categraf) share one eight-step wizard with identical steps and rules; only the write-section shape in step 6 differs:

1. **Pick engine and component versions**: choose the engine (snmp / telegraf / categraf), then the collector component and version (version dropdown = locked versions in the registry). With the snmp engine, vmagent is auto-checked and locked as a required companion (snmp_exporter only translates, vmagent does the scraping) and cannot be unchecked.
2. **Pick target devices**: multi-select onboarded devices; devices missing generation prerequisites are grayed out with reasons (no credentials, no owning collector instance, etc.) so faulty devices never slip into generation.
3. **Pick MIB modules**: applicable modules are listed from the union of the selected devices' categories (applicability = semantic registry × device-type default set; lldp_neighbor is a topology special, opt-in; the ups module applies only to device_type=ups; asset-tier modules stay out of the polling set, but snmp.yml still contains them in full).
4. **Select OIDs / table columns**: the MIB catalog is a projection of the semantic registry; modules outside the table fail closed. Tables are selected by column, and ifName is always included. OID category quick-select sits at the top (interface traffic / errors & drops / interface status / CPU / health sensors / system / assets / LLDP / UPS, aligned with the semantic families); clicking a category selects/deselects the whole family, two-way synced with per-item selection.
5. **Per-item live verification**: every selected item is really collected (scalar GET, table column walk capped at 20 rows); only items with values pass, faulty items are dropped by default (or explicitly kept, marked user_kept_after_failed_test); the whole test is audit-logged. Generation conditions: each device×module has at least 1 passed-or-kept OID and a saved selection set; pending selections in other modules for a chosen device block that whole device; when owning collector instances differ across devices, the first device wins.
6. **Write destination and linking**: "which monitoring backend to write into" is decided here, not by deployment flags: pick the write target from the data source list (or a deployed peer via one-click linking), and the platform renders the write section into the output — the snmp engine renders vmagent's remoteWrite and scrape targets, telegraf renders [[outputs.*]], categraf renders [[writers]]; with no selection it uses the template default (single-host loopback). Both scrape and write destinations are visible and editable in the output.
7. **Generate config**: per engine, a config_versions draft is created (status=generated, never straight to active): the snmp engine generates snmp.yml + the vmagent scrape config as a pair (reference-closure validation requires the target exporter instance to already have that module's snmp.yml, so snmp.yml first); telegraf generates a collection config with inputs.snmp; categraf generates the main config writers section plus the external carrier plugin config (conf/input.snmp/snmp.toml). Drafts can be further edited and validated in the deploy wizard.
8. **Deliver**: five pre-delivery checks (content hash, active version unchanged by others, non-baseline difference confirmation, double-confirm deletion/auth-class changes, apply-method verification), then the apply-matrix lock gate. The vmagent scrape config is not overwritten wholesale — only platform-managed job sections are added/updated (identified by job_name); all other existing jobs on the target (including hand-written ones) are kept, the on-site file is backed up before delivery (last 5, rolling), and delivery counts as applied only after YAML validity + successful reload. After applying, the data-plane verdict decides (every target instance up + business samples arriving). Delivery order (snmp engine): vmagent scrape config first, wait for it to apply, then snmp.yml; reverse or simultaneous delivery is blocked. Slow-cycle modules (sampling ≥300s) get verdict windows based on their own cycle, and the verdict note says "slow cycle in flight" — that is a waiting rule, not a failure.

</details>

<a id="sec-overview"></a>
<details>
<summary><b>Platform overview (/overview)</b></summary>



- One screen: live counters and anomaly lists for hosts/instances/orders/config drift/backups, from GET /api/overview (real aggregation; empty when there is no data, never fabricated).
- The "config drift" card jumps to the config management page for details.

</details>

<a id="sec-deploy-center"></a>
<details>
<summary><b>Deploy center (/deploy-center)</b></summary>


- The deploy center only does "progress + records": the order list shows order number, type, target (host · component), a live progress bar (steps x/y, auto-refreshing while in flight, same component as the cluster page), status, and start/end times; row actions are only step details, retry failed step, and whole-order rollback. Orders are not created here: upgrade/config-update/offline go through instance-level actions in host registration, installs through the deploy wizard, and config outputs plus drift reconciliation are viewed/started per host on the host detail page.
- Delivering a version whose apply matrix is unverified (pending_verify) returns 422.
- Whole-order rollback ("Rollback whole order" on the order row): preview first — per host and component, the version/config it will return to and reasons for not rolling back (no previous version, later changes, etc.); on confirmation a rollback order is created and executed (POST /api/deploy-orders/:id/rollback). A rollback order does not itself auto-rollback.
- Upgrade with config: when creating an instance "upgrade" order in host registration you can carry config choices — the upgrade preview lists new-vs-old template differences item by item; check which differences to carry over, unchecked ones keep old values. Two comparison modes: three-way when the current config's original template render can be traced (separates manual edits from template changes); two-way otherwise (lists every difference between current config and new template, defaulting to keeping current content). On confirmation the upgrade order is created: new config is written after the binary swap and before starting the new version, and becomes active only after all three verdict steps pass; any step failure first writes back the old config, then restores the old binary; if restoration fails, a whole-order rollback order is created automatically.
- Pre-action backup gate: install, whole-order rollback, lifecycle, and config-update orders take a platform backup (type "pre-action") before execute order creation; backup failure rejects the order outright (503 pre_action_backup_failed) — never execute in a faulty state. dry_run does not trigger it.
- Same-instance in-flight mutex: if the same component on the same host already has an in-flight install/upgrade/uninstall order (not yet terminal), creating a new order for the same slot is rejected (409 order_inflight_conflict, naming the in-flight order) — dependency components are inside the mutex surface too (e.g. while a promtail order is in flight, its dependency loki cannot be retired first). Create the order after the in-flight one finishes; resubmitting the same plan still goes through idempotent replay and is not a conflict; dry_run orders do not participate.
- Template fallback for config-less first installs: when an install order carries no config version, components with a wizard template get a platform-rendered default config written and delivered (so containers don't crash-loop on a missing config file). If the file already exists on the host: byte-identical to the current template → accepted as present; an old platform template render not activated under config version management → auto-refreshed to the current template (step receipt marked template_refreshed); operator-supplied configs and files under an active version are never overwritten.
- Uninstall/offline (retire): instance retirement goes through a lifecycle order; after retirement, config onboarding exits in sync (marked retired in the config management list, no longer in drift reconciliation).
- Deployment report: after each order completes, its deployment report (component/host/version/result summary) can be exported from the deploy center.
- Artifact paths for lifecycle orders are required at execute time; sha256 is computed at order creation and reconciled against the locked digest in the version registry.
- Recycle area (rollback destinations): whole-group rollback runs per group on the cluster deployment page (with whole-group verdict context); uninstall/retire goes through "Offline" on the instance row in host registration (optionally wiping data too); config version rollback runs per version on the config management page.
- Plan preview and install ordering happen in the deploy wizard; plan preview is not persisted, and this page has no historical plan list.
- Instance-level actions (expanded rows in host registration and the host detail instance table): each row has "Upgrade", "Config update", and "Offline" — upgrade picks a target version from the registry (disabled with an "already latest" note when no higher version exists); config update picks that instance's config target and version to deliver; offline is an uninstall order (optionally wiping data). All three create orders through the order engine, then jump to the deploy center for progress.

</details>

<a id="sec-cluster"></a>
<details>
<summary><b>Cluster deployment (/cluster-deploy)</b></summary>



- Step wizard to build a cluster (three steps, each revisitable, state preserved): step 1 pick hosts (no host checked = cannot proceed); step 2 assign roles (composition by role rows: vmstorage/vminsert/vmselect/vmauth, check roles per host; vmauth is mandatory and checked by default on the first host; port conflicts flagged on the spot); step 3 set parameters and confirm the order (group name, one version locked for the whole cluster, deployment/execution mode, vmauth account/password, scale confirmation; shard count = number of storage hosts, replication factor derived automatically — 2 when storage hosts ≥2, 1 for a single host). There is no template/profile step: what you see is what gets ordered; after ordering, per-node orders execute as one batch.
- vmauth is mandatory: it lands with the cluster in whole-cluster deployment; it can also be deployed standalone as a normal instance for vmagent/vmalert to pick as a remoteWrite entry. After whole-cluster deployment, vmauth auto-registers as a data source, and the cluster verdict turns green only after real writes and real queries through it pass.
- Whole cluster, one order: group delivery = per-node sub-orders executed as one batch; if any node in the group fails, the whole group is not delivered. Rollback is one "Rollback whole group" action in the group list (members retired one by one, data kept). After deployment the platform auto-runs one whole-cluster verdict (group row marked "auto"); it can also be re-run manually.
- Cluster verdict = quorum online + full shard coverage + replication factor met; if any node's state is unknown, the whole group is not judged healthy (unknown is never green). Stopping one storage node turns the verdict non-green and names the uncovered shards; it returns to green after recovery.
- Scale-out: old data does not rebalance automatically after adding storage nodes; scale-out needs a manual window. Before delivery there is a "scale-out annotation confirmation" step; without confirmation the API blocks with 422.
- Per-group isolation: each group has an isolation base (first group 0, then incrementing); ports offset by base (+100/group), container/directory/unit names carry a group suffix, so multiple clusters can coexist on one host; existing groups keep base 0, unchanged.
- Prerequisite: cluster components in the registry (vmstorage/vminsert/vmselect/vmauth) must be fully registered in the component registry (seed) first; the page blocks with a prompt if any are missing.
- Parameter rules: replication factor (-replicationFactor) is set on the vminsert side, ≤ shard count; shard count = number of storage-role nodes, computed automatically; co-location = multiple roles on one host.
- Form field rules: cluster version = all four components locked to one version, picked once; deployment channel = one channel for the whole group (docker or systemd); execution mode execute = real delivery, dry_run = real precheck + read-only (nothing lands on hosts).
- Whole-cluster rolling upgrade: "Upgrade whole group…" on the group row, pick a target version, and the whole cluster rolls node by node locked to one version (the node containing the vmauth entry rolls last; within a node storage→insert→select→auth). Each node must pass probing before advancing; any node failure stops the roll and shows the mixed-version state as-is. After a stopped or completed roll, "Downgrade to pre-upgrade version" rolls the whole cluster back in reverse from the pre-roll snapshot. A verdict round auto-runs after the upgrade completes.

</details>

<a id="sec-nightingale"></a>
<details>
<summary><b>Nightingale group deployment (component key: nightingale)</b></summary>


- Nightingale does not use plain install: groups must be created via the group endpoint (a bare install order is blocked with a prompt to use group creation) — MySQL + Redis + Nightingale itself, three services in one order, living and dying together, whole-group rollback.
- Group parameters: target host, version, execution mode (dry_run/execute), admin password (required, ≥8 chars, official default password forbidden — the admin is created with this password on first launch with forced-change semantics), MySQL password (optional; platform-generated and stored as a credential profile), VM data source (explicitly picked from the data source list, used to register Nightingale's metrics data source inside the group).
- Tables auto-create on first launch; after deployment the VM data source auto-registers into Nightingale (selectable there directly for charts and alerts). The default group name is host-<host number>; creating another group on the same host collides on the name — change the group name and retry.
- Retirement goes through whole-group rollback: the three services retire one by one and are verified stopped and empty before the "rolled back" mark lands.

</details>

<a id="sec-hosts"></a>
<details>
<summary><b>Hosts and host detail (/hosts)</b></summary>


- Host onboarding, Docker installation, and status live here; Docker install command lists go to task logs and audit.
- Instance state renders as synthesized from four sources, as-is; audit can be filtered by object type host.
- The hosts page stores only credential references; credential profiles are managed on the "Credentials" page.
- Docker installation is a minutes-long task: after the task number returns, watch progress and log tail in the task center; drill into steps and receipts via the task center by deployment order number.

</details>

<a id="sec-devices"></a>
<details>
<summary><b>Devices (/devices)</b></summary>


- CSV import: error rows are shown one by one, never a silent whole-batch failure.
- The device-level collection interval is a default; actual intervals fall into traffic/status/health/neighbor tiers at the selection-set and module layers.
- Boundary: batch device actions POST /api/devices/batch have no panel on this page.
- Current presentation is the minimal device list; pagination/filtering/CSV export are not on this page.
- One-click SNMP enablement over SSH (row action "Enable via SSH"): first create an SSH credential on the credentials page (device_config_ssh private key / ssh_password), pick the credential in the drawer and bind the device → "Detect brand and SNMP state" (read-only probe auto-identifies the brand; host fingerprint registered on first sight, strictly compared afterwards) → fill in the v2c community or v3 user/auth/encryption plus system name/location/contact → "Preview full commands" and check them one by one (changing parameters requires re-preview) → "Enable in one click" (high-risk confirmation code) → per-command echo, stop on error without retry, finally a real SNMP GET sysDescr with the new parameters — only a pass counts as enabled. Ten brands: generic Linux (net-snmp, auto-installs the package if missing, verified on real hardware), Huawei/Cisco/H3C/Juniper/Arista/Fortinet/MikroTik/Dell/HPE (commands verified line by line against official vendor command references; brands without real-hardware verification are marked "pending production calibration" in the UI — check the full commands on a test device before production use). Audit records only credential IDs and command hashes, never passwords.

</details>

<a id="sec-components"></a>
<details>
<summary><b>Component and version registration (deploy wizard step 2 "Version registration")</b></summary>


- The component library has left the top-level navigation: component/version/artifact registration and version management live in the "Version registration" drawer next to step 2 "Pick versions" in the deploy wizard; the old /components address redirects to the wizard and opens that drawer. The registration view only presents registration and versions; it does not deploy directly.
- Alertmanager channel policy: currently email / Webhook only (phase-1 cap, other channels not integrated); the component drawer title states only its purpose, planning policy is recorded here only.
- Version management follows VS-1: changing the default version = exactly one flip + audit. Docker channel coverage and official image digests are in the internal ledger.

</details>

<a id="sec-prometheus"></a>
<details>
<summary><b>Prometheus (component key: prometheus)</b></summary>


- A platform extension component, distinct from vmagent's scrape config: its own config file is prometheus-server.yml (vmagent's scrape config is prometheus.yml — no name collision); default version v3.16.0, deployable over both docker and systemd.
- Usage: in the deploy wizard, check prometheus like any component → pick version → pick hosts → pick channel → edit its config in step 5 (global/scrape_configs/remote_write/rule_files and other top-level sections) → save draft and validate (it has dedicated config validation: wrong top-level fields or section shapes are named with line numbers) → create the order and deliver.
- Health endpoint /-/healthy (9090); after deployment it auto-registers as a data source (type Prometheus) and can be picked by grafana linking as a metrics data source; vmagent can remote-write into it, after which probing on the data sources page should show up.
- Note: config changes go through config-update orders (auto-backup before ordering; backup failure rejects the order); rule files referenced by rule_files must exist at the landed path on the target host — that is on you.

</details>

<a id="sec-categraf"></a>
<details>
<summary><b>Categraf (component key: categraf)</b></summary>


- A formal component: selectable in the deploy wizard, docker / systemd channels on the same chain as other components; default collection interval 60 seconds.
- The wizard config step writes the main config config.toml (platform template): [global] takes the chosen hostname, providers=["local"]; [[writers]] defaults to the first host :8428 — change it to the real write target; the [http] section enables listening on :20090, health endpoint /metrics (the health rule is recorded as to-be-verified until live probing fills it in; the platform does not pretend it is verified).
- The Nightingale ibex and heartbeat sections need the n9e server address, which the platform does not hardcode: both sections are off and the address empty in the template; fill them in when needed.
- The SNMP plugin config is still produced per device on the "Config generation" page (conf/input.snmp/snmp.toml), a separate line from deploying the component itself: under systemd the plugin config lands in the same directory as the main config and loads via the local provider; under docker only the main config file is mounted today, and the plugin config must be placed into the container's /etc/categraf/input.snmp/ separately (known gap).
- Version rows (v0.5.24/v0.5.23/v0.5.22/v0.5.19) were all pending verification at registration; orders open only after digestfill backfills the image/asset digests.

</details>

<a id="sec-grafana-pack"></a>
<details>
<summary><b>Grafana platform-component panel pack (delivered automatically when deploying grafana)</b></summary>


- When grafana is deployed with a linked metrics data source, the platform generates the "Platform components" panel pack alongside the data source provisioning, landing in the Grafana folder "Platform components" (file provider delivery). Device panels use the MIB page's device-panel channel; the two never mix.
- Which panels are included depends on two things: the backend shape behind the metrics data source (single-node VictoriaMetrics / VM cluster / Prometheus) plus components running on the same host or in the same order as grafana (vmagent/vmalert/prometheus) — missing components mean missing panels.
- Panels reference the data source via the dashboard variable DS_METRICS, never a hardcoded uid or address; uids carry the fixed mibui-plat- prefix, and redeploying overwrites the same uid. Old files in the panel directory are cleared before delivery, so composition changes (component offline, backend shape change) leave no stale panels.
- Grafana without a linked metrics data source: the whole pack is skipped, the reason is written in the deployment order detail, and the order is not blocked. For panels to draw curves, these components' own /metrics must already be scraped into the chosen data source.

</details>

<a id="sec-credentials"></a>
<details>
<summary><b>Credentials (/credentials)</b></summary>


- Named profiles; plaintext in, encrypted at rest, masked out; change a profile once and every reference follows.
- Rotation (profile row "Rotate"): stateful three-step rotation — first test connectivity with the new password against devices/instances referencing the profile; only switch references after the test passes, keeping the old password for 24h one-click rollback; if the test fails, nothing switches and the failing objects are named. The whole rotation is audited. Plain edits (non-rotation) take effect immediately without testing — use rotation for important credentials.
- SNMP credentials are read-only platform-wide; v3 passwords are secret-slot payloads (#auth/#priv record key slots only).
- Write communities / write permissions cannot be profiled; a community string is read-only material and is never echoed after profiling.
- When editing a profile, leaving secret/password empty keeps the current value; SSH private keys take full OpenSSH PEM text; SSH passwords are a stopgap — prefer private keys; api_token credentials do not support stateful rotation, edit the profile directly.
- Credential inspection = one single GET sysUpTime.0 to each device referencing the profile; classification changes are audited.

</details>

<a id="sec-mib"></a>
<details>
<summary><b>MIB library and OID tree (/mib-library, /mib-oid)</b></summary>


- MIB packages must pass three validations — syntax, IMPORTS completeness, object definitions; failed packages never enter the OID tree. The OID tree projects only verified packages and preset seeds; selection provenance is vendor_mib | rfc | measured.
- MIB library import: loose files via POST /api/mib-packages, zip packages via POST /api/mib-packages/import; brands verified by enterprise number range (Huawei 2011 / H3C 25506 / Cisco 9).
- The blacklist guards against huge tables / whole-tree walks (subtree roots at and below mib-2 are always blocked); single-point live tests use the device profile credentials (no hand-filling), and failure classifications for wrong OIDs/blacklist hits are recorded as-is.
- Uploading a MIB package = re-uploading a new version on upgrade; old versions are kept. The OID tree is built from compilation results, distinguishing scalars/tables with INDEX shown segment by segment; the scalar instance suffix .0 is always present.
- With an empty MIB library, import files above (.mib/.my/.txt or .zip), or register a directory via "Scan source" — scanning previews first and only ingests after confirmation; click a version package card for file-level and gap details.

</details>

<a id="sec-templates"></a>
<details>
<summary><b>Template assets (retired)</b></summary>

- The page only registered, never rendered, with zero references to the config generation/wizard template system; the sidebar entry and page are removed. Backend registry tables and APIs remain as-is (0 rows); restoring it needs a new project.

</details>

<a id="sec-quality"></a>
<details>
<summary><b>Collection quality (/quality)</b></summary>


- Wired to GET /api/quality/silent-devices and POST /api/health/synthesis/run; silence is judged as four-source synthesis "source 4 data freshness" = down.
- Rule: consume the latest four-source synthesis round, no separate judgment; an empty list ≠ no silence — with no synthesis record, available=false and a health synthesis round must run first.
- Silent component instance = deployed with source-3 data plane down (up=0 continuously beyond the threshold cycles); missing-series hints reuse the selector already evidenced during synthesis (Detail.selector + samples=0), no second query judgment.
- Boundaries: sample-count drop >30% special case, sysUpTime rollback special case with structured failure classification, and background periodic scheduling are not wired yet.

</details>

<a id="sec-logs"></a>
<details>
<summary><b>Logs (/logs)</b></summary>


- Wired to L1 POST /api/logs/search (platform / deploy / task, time window ≤90 days, level, multi-term AND, page_size ≤500, keyset cursor); scan guardrails platform≤20000 / deploy≤2000 / task≤20000.
- Boundary (WP-08): device syslog monthly sharding and FTS5 are not wired yet; device_id / group_id / severity_max / facility / program filters are not supported for now.

</details>

<a id="sec-events"></a>
<details>
<summary><b>Event center (/events)</b></summary>


- Read-only filtering and pagination; the mark-as-read API is outside the current contract. Filter fields match API parameters: kind (event type, e.g. deploy_failed), severity (info/warn/error), read, from/to (time window).
- The read side reads only platform_events (deployment/backup/health and other platform events), strictly separated from Agent backfill reports (agent_events), task streams (task_events), and SNMP Traps. Producer wiring: deploy engine (one row per real order failure), backup (one row each for success/failure), health synthesis (one row per completed round).

</details>

<a id="sec-audit"></a>
<details>
<summary><b>Audit (/audit)</b></summary>


- Audit logs are append-only: the query API has no update/delete entry, and this page has no edit entry.
- Recorded scope: order creation and state transitions, config delivery and adoption, credential profiling/rotation/inspection, instance retirement and whole-group rollback, high-risk operation confirmations, backup and restore arming, login and account changes — all write operations fully audited (who, when, on what object, what was done, result).
- Usage: filter by object type (e.g. host / deploy_order / credential) and action, page back through time; export the current filter result for retention or audit delivery. Audit is a read-only evidence surface: no business operation on the page rewrites existing audit rows.

</details>

<a id="sec-tasks"></a>
<details>
<summary><b>Task center and task detail (/tasks)</b></summary>


- Tasks are enqueued by the execution engine; on executor restart, startup reconciliation judges leftover tasks to terminal states; event source task_events (monotonic seq), reconnect backfills by last_seq.

</details>

<a id="sec-setup"></a>
<details>
<summary><b>First launch (/setup)</b></summary>


- Two steps: set the platform master key → create the admin account. Other features are unavailable until both complete; afterwards this wizard entry closes permanently and you land on the overview.
- The master key plaintext is shown only once: export and save it immediately, stored separately from backups; losing it makes credentials unrecoverable.

</details>

<a id="sec-settings"></a>
<details>
<summary><b>Settings (/settings)</b></summary>


- Wired write operations: create backup POST /api/backups, restore arming POST /api/backups/:id/restore (stop-and-swap files), account create/edit/disable POST/PUT/DELETE /api/users.
- High-risk operation confirmation code (the "High-risk operation confirmation code" card on the settings page): in no-login mode, high-risk operations such as retirement, whole-group rollback, config rollback, and backup restore require a secondary confirmation code (guarding against scripted miscalls). The code is configured server-side by the deployer (MIBUI_DANGER_CONFIRM_CODE); entering it on the settings page keeps it only in this page session (cleared on close), and it is attached automatically when executing high-risk operations.
- Backup restore rule: restore = stop-and-swap files. The API verifies sha256, auto-takes a pre-restore backup, generates the restore script, and sets the pending-restore state; file swapping and restart are done by the script while stopped. The master key file is not packed into backups (credential decryption after restore depends on the original master key, which must be kept separately from backups).
- Scheduled backups (settings page "Scheduled backup and backup directory" card): platform DB snapshots at intervals, keeping only the latest N; with "auto-backup before major actions" on, a backup is taken automatically before deployment ordering / whole-order rollback / uninstall execution; one-click restore = after arming, the platform auto-swaps the DB on next startup (auto pre-backup first), and arming can be revoked (DELETE /api/backup-restore/pending). Three backup rules: scheduled and pre-action backups keep only the latest N, older ones auto-delete; manual backups and pre-restore backups are never auto-deleted. Backup settings themselves live in the platform DB, so restoring an old backup also restores the settings of that time.
- Boundaries: SPEC B15 global settings saving (thresholds/concurrency/retention/health_policies) and standalone master key export/rotation are not wired yet.

</details>

<a id="sec-backup"></a>
<details>
<summary><b>Backup and restore (settings page)</b></summary>


- Three backup kinds: **scheduled backups** (settings page "Scheduled backup and backup directory" card, platform DB snapshots at intervals), **pre-action backups** (taken automatically before major actions such as install / whole-order rollback / uninstall / config update ordering; backup failure rejects the order, see Deploy center), **manual backups** ("Create backup" in the backup list). Plus the **pre-restore backup**: taken automatically when restore arming executes.
- Retention: scheduled and pre-action backups each keep only the latest N (changeable in the settings card; current platform value 1), older ones auto-delete; manual and pre-restore backups are never auto-deleted — clear them manually in the backup list.
- Restore = arm the DB swap: clicking "Restore" on a backup row arms it — the API verifies the backup sha256, auto-takes a pre-restore backup, generates the restore script, and sets the "pending restore" state; the actual file swap happens at next platform startup while stopped (stop-and-swap), after which the platform is in the backup-time state. Arming can be revoked (DELETE /api/backup-restore/pending); after revocation the next startup enters the existing DB as usual. The whole restore is audited and recorded as platform events.
- The master key is not packed into backups: backups contain only the platform DB; credential decryption after restore depends on the original master key file, which must be kept separately from backups (see "First launch"). Backup settings live in the platform DB, so restoring an old backup also restores the backup settings of that time.

</details>

<a id="sec-version-tool"></a>
<details>
<summary><b>Version digest backfill tool (ops command)</b></summary>


- digest_pending rows in component versions can be backfilled offline with the tool: backend/cmd/digestfill computes sha256 from official sources and registers it (only real tool-computed digests are written; if it cannot compute, the row stays pending — never fabricated).

</details>

<a id="sec-datasources"></a>
<details>
<summary><b>Data sources (Ops group "Data sources" page)</b></summary>


- Data sources are first-class entities: name, type (VictoriaMetrics/Prometheus/VictoriaLogs/Loki), query address, write address, auth, notes. Two origins:
  - **External registration**: "Add data source" on the data sources page registers an existing external data source; for metrics types, an empty write address derives from the query address + /api/v1/write. It is probed once immediately after registration.
  - **Platform-deployed**: vmauth, single-node VictoriaMetrics, vmselect, vminsert, Prometheus, VictoriaLogs, and Loki deployed by the platform auto-register after deployment (origin marked "platform-deployed"), with addresses following instance endpoints; such rows can only have notes edited and cannot be deleted here (removed automatically with instance uninstall).
- State derives only from probing: available (real-time query/health endpoint probed through), unconfirmed (not yet probed, or the endpoint requires auth — probing carries no credentials, state stays gray), unreachable (probe failed, reason noted). The platform syncs + probes every 2 minutes; the page offers manual "Sync and probe" or per-row "Probe".
- Usage: vmagent's write target, vmalert's data source, and grafana's metrics/logs data sources all select from this one list (the "link data source" in the deploy wizard config step). If no suitable data source exists in the selector, click "Add data source" to register an existing external one on the spot; it auto-selects and saves the link, no need to leave the wizard.
- vmagent no longer gets victoria-metrics force-completed: deploying vmagent installs only itself; the write target is picked from data sources in the config step, or the template default (single-host loopback) applies, and links can be added later in config management followed by redeploying.
- Boundaries: a data source occupied by component links cannot be deleted (unlink first); vmalert's remoteWrite/remoteRead do not follow data source links (in cluster shape, state write-back uses the write plane, a different peer from the query plane); grafana data source links take effect via provisioning files written at grafana deploy time — after changing links, redeploy grafana.

</details>

<a id="sec-panel-builder"></a>
<details>
<summary><b>Panel builder (Ops group "Panel builder" page)</b></summary>



- Usage: name the build → pick a registered metrics data source → select data → "Generate panels" → "Preview" to see charts → "Save build" → under "Deliver to Grafana", pick the target grafana instance and credential, read and select its data source → "Deliver". Builds can be re-edited and re-delivered, overwriting the same dashboard by the same uid without duplicates.
- Two ways to select data: ① component metrics — the metric list is queried live from the chosen data source grouped by job (platform scrape job names are component names); just tick metric names. ② SNMP device metrics — pick a device, then tick OIDs from the MIB panel mapping table (the same table and construction as the device panel generator panelgen).
- PromQL is assembled by the platform: plain metrics as `metric{job="component"}`; counters (`*_total`/`*_count`) auto-wrapped in `rate(...[4m])` (window derived from the 60-second scrape interval); SNMP panels assembled by mapping-table shape (rate class rate×8, status class raw values with enum names translated). Every panel in the list shows its final PromQL.
- Preview: the platform runs query_range directly against the data source; panels with no data or an unprobeable data source state the reason per panel — no empty charts. Before delivery, the platform runs one instant query per panel again; any panel without data blocks the whole order by name — empty charts never ship.
- Boundaries: preview and pre-delivery data checks carry no data source credentials (same rule as probing) — if the data source endpoint requires auth, errors are reported as-is; delivery goes through the target Grafana API with a credential picked from the credential vault (API key or "user:password"). SNMP panels require device data to already be in the chosen data source (vmagent scraping snmp-exporter and writing it); otherwise preview shows no data and delivery is blocked — expected behavior, not a fault. The device panel pack (device panel delivery on the MIB page) is a separate existing channel coexisting with the builder.
- Title rule: Grafana panel titles carry only the semantic name (the metric's business-meaning name), never device/object names — object names go in legends and panel descriptions; the only exception is single-object panels, titled "semantic name · object name" (semantic name first). Dashboard titles and descriptions carry the selected object list. In-platform preview is two-line (small gray object name + bright semantic name), which does not conflict with the Grafana-side rule.
- Multi-device presentation: the same metric across multiple devices merges into one chart (legend distinguishes devices), never one chart per device; with many devices the chart draws only TopN curves, the rest are listed in the panel description, and single-device drill-down uses the device panel channel.

</details>

<a id="sec-states"></a>
<details>
<summary><b>Four status colors</b></summary>


- OK (green) / warning (yellow) / abnormal (red) / unknown (gray); the legend is not tiled on any page — hover any status badge to see the four-color reference. Unknown is always gray; the platform never paints unknown green.

</details>

</details>
