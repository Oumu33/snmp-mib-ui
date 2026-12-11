[简体中文](README.md) | [English](README.en.md) | **繁體中文** | [日本語](README.ja.md) | [한국어](README.ko.md) | [Español](README.es.md) | [Français](README.fr.md) | [Deutsch](README.de.md) | [Português](README.pt.md) | [Русский](README.ru.md) | [العربية](README.ar.md) | [हिन्दी](README.hi.md) | [Bahasa Indonesia](README.id.md) | [Tiếng Việt](README.vi.md) | [ไทย](README.th.md)

# mibui-fusion — SNMP 監控平台

**一個以 MIB/OID 為第一公民的 SNMP 監控平台。**

裝置納管與採集、監控元件的雙通道（systemd / Docker）部署與設定下發、叢集部署、關係圖，以及健康狀態綜合判斷——從匯入廠商 MIB 到在 Grafana 看見圖表，不必手寫任何一行採集設定。已登記的 29 個元件全數可部署（Topology Exporter 與 Redfish Exporter 走 systemd 通道，並登記為待生產校準）；topology 與 redfish-exporter 經 systemd 執行（官方成品已登記並以真實部署驗證；不存在官方 Docker 映像檔，依政策結案）。

[![GitHub stars](https://img.shields.io/github/stars/Oumu33/snmp-mib-ui?style=flat-square&logo=github)](https://github.com/Oumu33/snmp-mib-ui)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![Components](https://img.shields.io/badge/Components-29-7c3aed?style=flat-square)
![Config engines](https://img.shields.io/badge/Config%20engines-3-059669?style=flat-square)

![關係圖](docs/images/graph.png)

*關係圖（核心頁面）：依真實部署、連結與採集狀態自動產生的元件圖。誰採集誰、誰寫入哪個儲存、哪些連結未知——一目了然。未知絕不塗成綠色。*

## 運作方式

![架構](docs/images/architecture.svg)

1. **納管與選取**：登記裝置與憑證，匯入廠商 MIB。OID 選取預設直接解析 MIB；語意對應只做增強，絕不設門檻。
2. **先實測，再產生**：設定精靈對真實裝置逐一測試每個 OID；只有回傳數值的 OID 才會被選取。有問題的 OID 會被明確保留或捨棄——若測試未通過，就不會以它們產生設定。
3. **產生設定**：三個引擎依選取與連結，成對產生 snmp.yml 與 vmagent 抓取設定。寫入目的地寫進設定本身，不藏在部署旗標裡。
4. **合併、下發、部署**：設定只合併，絕不覆寫。29 個已登記元件經 systemd / Docker 部署；主機 Agent 只依訂單寫入檔案、重新載入並回報。
5. **出圖與綜合判斷**：面板建構器依語意自動設定圖表並下發至 Grafana；平台持續探測元件與資料來源，綜合判斷總覽與關係圖。

## 畫面截圖

### 平台總覽

![平台總覽](docs/images/overview.png)

*全域計數、健康面板與近期部署／異常一屏呈現，全部由即時探測綜合判斷，頂部附資料時間戳記。*

### 關係圖

![關係圖](docs/images/graph.png)

*元件層／裝置拓撲層／疊加層；每條邊都對應一條真實連結或採集關係。*

### 部署精靈

![部署精靈](docs/images/deploy-wizard.png)

*選元件、版本、主機與模式，再於呈現的編輯器中確認設定檔後下單。*

### 設定產生精靈

![設定產生精靈](docs/images/config-gen.png)

*八步產生：摘要、驗證結果與完整的 snmp.yml 預覽一屏呈現；版本儲存後才下發。*

### 叢集部署

![叢集部署](docs/images/cluster.png)

*一屏選主機、指派角色並下單；群組狀態只依即時驗證，回滾只在真實停止並清空檢查後才標記。*

### 面板建構器

![面板建構器](docs/images/panel-builder.png)

*選資料來源與裝置，勾選幾個指標，當場得到真實圖表（彙總／前 10 名／清單／狀態牆），再下發至 Grafana。*

> 介面減負政策：操作說明文件放在本 README；介面只保留操作本身，沒有整牆的說明文字——頁面只保留欄位標籤、步驟標題，以及點開查看的 ⓘ 提示。

## 部署

### 方式一：Docker（建議）

一個容器同時提供 UI 與 API，埠號 3001；資料存放在具名磁碟區 `mibui-data`。

映像檔發佈於阿里雲容器映像服務（自中國拉取友善）。挑選符合您機器架構的命令直接執行（不必複製儲存庫）：

**x86_64（amd64，一般 PC／伺服器）：**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-amd64
```

**ARM64（Raspberry Pi／ARM 伺服器／Apple Silicon）：**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-arm64
```

国际用户可用 Docker Hub 镜像（`evans743/snmp-mib-ui`），x86_64 / ARM64：

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-amd64
```

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-arm64
```


注意：`latest` / `v3.0.0` 為多架構 manifest；Docker 也會自動拉取正確架構。帶版本號的各架構標籤用法相同：`v3.0.0-amd64`、`v3.0.0-arm64`。

或使用 compose（將以下內容存為 `docker-compose.yml`，再執行 `docker compose up -d`）：

```yaml
services:
  snmp-mib-ui:
    image: registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest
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

本機建置：複製本儲存庫，將 `docker-compose.yml` 中的 `image:` 行註解掉、取消註解 `build: .`，再執行 `docker compose up -d --build`。

開啟 `http://<host>:3001`。首次啟動會執行兩步精靈：設定主金鑰 → 建立管理員帳號，再登入。資料保存在 `mibui-data` 磁碟區（容器內 `/app/data`，包含 `platform.db`、主金鑰 `master.key`、備份與部署成品）；重新啟動／升級容器不會遺失資料。`docker compose down` 會保留磁碟區；只有 `docker compose down -v` 才會清除。

選用環境變數（位於 `docker-compose.yml` 的 `environment` 段）：

- `MIBUI_VERIFY_VM_BASE_URL`：VictoriaMetrics 基礎 URL（部署判定證據來源），預設 `http://127.0.0.1:8428`；若 VM 在主機上執行，請用 `http://host.docker.internal:8428`。
- `TZ`：時區；預設為映像檔設定，compose 範例中為 `Asia/Shanghai`。

如需變更埠號，編輯 `docker-compose.yml` 中 `ports` 的左側（例如 `"8080:3001"`）。

### 方式二：自原始碼建置

需要 Go 1.26 與 Node 22。

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o server ./cmd/server && cd ..
mkdir -p run && cp backend/server run/ && cp -r backend/migrations backend/seed run/
mkdir -p run/configs && cp deploy/server.docker.yaml run/configs/server.yaml
cp -r frontend/dist run/web
cd run && MIBUI_WEB_ROOT=$PWD/web ./server
```

開啟 `http://<host>:3001`，完成相同的首次啟動兩步。資料存放在執行目錄下的 `data/`（`platform.db`、主金鑰、備份、成品）——請備份整個目錄。監聽位址、資料路徑等設定於 `configs/server.yaml`。

## 功能文件

<details>
<summary><b>功能文件（點選展開全部章節）</b></summary>

### 目錄

- [關係圖 (/)](#sec-graph)
- [部署精靈 (/deploy-wizard)](#sec-deploy-wizard)
- [元件一鍵關聯（部署精靈設定步驟）](#sec-links)
- [設定管理 (/config-management)](#sec-config-management)
- [設定產生精靈 (/config) — 三引擎、八步驟](#sec-config-gen)
- [平台總覽 (/overview)](#sec-overview)
- [部署中心 (/deploy-center)](#sec-deploy-center)
- [叢集部署 (/cluster-deploy)](#sec-cluster)
- [夜鶯成組部署（元件鍵：nightingale）](#sec-nightingale)
- [主機與主機詳情 (/hosts)](#sec-hosts)
- [裝置 (/devices)](#sec-devices)
- [元件與版本登記（部署精靈步驟 2）](#sec-components)
- [Prometheus（元件鍵：prometheus）](#sec-prometheus)
- [Categraf（元件鍵：categraf）](#sec-categraf)
- [Grafana 平台元件面板包（隨 grafana 自動下發）](#sec-grafana-pack)
- [憑證 (/credentials)](#sec-credentials)
- [MIB 庫與 OID 樹 (/mib-library, /mib-oid)](#sec-mib)
- [範本資產（已退役）](#sec-templates)
- [採集品質 (/quality)](#sec-quality)
- [日誌 (/logs)](#sec-logs)
- [事件中心 (/events)](#sec-events)
- [稽核 (/audit)](#sec-audit)
- [任務中心與任務詳情 (/tasks)](#sec-tasks)
- [首次啟動 (/setup)](#sec-setup)
- [設定 (/settings)](#sec-settings)
- [備份與還原（設定頁）](#sec-backup)
- [版本摘要回填工具（維運命令）](#sec-version-tool)
- [資料來源（維運群組「資料來源」頁）](#sec-datasources)
- [面板建構器（維運群組「面板建構器」頁）](#sec-panel-builder)
- [狀態四色](#sec-states)

各章節預設摺疊；點選即可閱讀全文。

<a id="sec-graph"></a>
<details>
<summary><b>關係圖 (/)</b></summary>



- 點選節點／邊／主機群組查看詳情；灰色＝狀態未知，未知絕不塗成綠色。
- 邊來自真實登記：執行個體部署關係與「元件一鍵關聯」儲存的連結會自動形成圖形。對端解除安裝或位址變更時，邊與連結會標記為失效並附原因，絕不默默保留。

</details>

<a id="sec-deploy-wizard"></a>
<details>
<summary><b>部署精靈 (/deploy-wizard)</b></summary>



- 六個步驟：選元件 → 選版本 → 選主機 → 部署模式 → 設定檔 → 預覽並下單。部署執行已開放。
- 版本步驟使用全平台 VersionPicker：以下拉選單選取，不手打版本號。選項為版本登記中以證據鎖定的版本（版本＋官方來源＋sha256，與 prep 台帳對齊）；空集合照實呈現。
- 設定步驟顯示完整的 configgen 輸出，可經平台草稿通道編輯並驗證；它與訂單釘選的是同一列 config_versions——前端絕不自行組裝一份。
- 訂單冪等鍵為計畫雜湊；dry_run 是真實預檢，execute 是真實執行。
- 範本模式（主機步驟的核取方塊）：不選主機，依平台預設產生「範本版本，未綁定任何主機」的設定，先預覽／編輯範本。範本版本不能直接下發；啟用它會清除已勾選主機，勾選任一主機則退出範本模式。
- 執行成品登記：systemd 元件必須逐一登記本機成品（路徑必須位於平台成品目錄內）；docker 模式元件以映像檔為成品（依鎖定摘要驗證），不必登記。
- dry_run 訂單不寫入任何檔案（設定步驟明確顯示 skipped）；落盤雜湊核對出現在 execute 訂單收據中。
- 元件步驟：勾選元件會自動納入全部相依元件；拒絕相依卻缺少相依時，會被預覽 API 擋下。
- 主機步驟：只有已納管主機可選；未納管／已退役主機被擋下。
- 模式步驟：逐元件選擇 systemd 或 docker；模式不同，計畫不同。Docker 映像檔依鎖定摘要經 compose 部署。「偵測 Docker」即時探測並回寫主機紀錄，部署預檢會再次探測。
- 預覽／下單步驟：安裝訂單帶有設定步驟所定的版本——未修改元件使用產生原文，修改過的元件使用已驗證草稿。
- 元件步驟為方塊格：全部元件一屏呈現（僅名稱），點選方塊切換；未登記元件顯示為停用方塊。
- 映像檔拉取加速（兩層）：① 映像檔前綴（設定「映像檔拉取加速」，僅管理員）：官方 registry 永遠是預設與事實來源；您可以設定一個鏡像 registry 前綴，或留空直接拉官方。有前綴時先試前綴，仍依鎖定摘要驗證（不一致＝拒絕）；前綴失敗或摘要不一致時，自動回退官方來源。平台不內建公開鏡像位址。② 訂單預熱：execute 部署訂單建立後，平台依鎖定摘要將所需映像檔預先拉到各目標主機，使正式部署步驟在本機命中。預熱結果記錄於訂單任務事件；預熱失敗不擋訂單（正式步驟會自行再拉）；dry_run 預檢訂單不預熱。

</details>

<a id="sec-links"></a>
<details>
<summary><b>元件一鍵關聯（部署精靈設定步驟）</b></summary>


- 設定中需要對端位址的欄位（精靈右側面板的「下一跳」類）不必再手填：欄位下方「關聯已部署元件」列出平台上已部署的對端（元件 @ 主機＋將寫入的完整位址）。勾選一個並點選「儲存關聯並重寫設定」；平台依對端主機與登記埠號組裝位址，並完整重寫設定。之後照常儲存草稿、驗證、下單——不必碰設定檔。
- 只有執行中狀態的對端可選；狀態異常或缺少端點（主機無管理 IP、元件無登記埠號）的對端會變灰並附原因。多選欄位：vmagent remote write（多對端、多旗標）、vminsert/vmselect storageNode（逗號連接）；其餘為單選。
- 已關聯對端列於欄位下方，可逐一解除關聯：解除後，設定依剩餘對端重寫；全部解除則還原為關聯前的值。
- 關聯會被儲存並自動進入關係圖（連結邊）。對端變更主機／埠號或解除安裝時，舊連結會標記「位址已變更／對端已消失」，而非默默指向舊位址——重新勾選並儲存，即可將設定更新為目前位址。
- 關聯以單一主機為單位：精靈中選了多台主機時，先逐主機部署，再於單主機精靈中關聯。
- 目前可關聯欄位：vmagent/alloy remote_write（對端 vmauth、victoria-metrics、vminsert）、telegraf output（victoria-metrics、vmauth）、promtail push（loki、victoria-logs）、vminsert/vmselect storageNode（vmstorage）。
- vmagent remote write 是例外（旗標型關聯）：vmagent 只認啟動旗標，其抓取設定解析器明確拒絕 remote_write 段——關聯只儲存、不動設定檔，docker 部署時平台依關聯產生 -remoteWrite.url 旗標放入容器參數；變更關聯後須重新部署 vmagent 才生效。關聯狀態進入計畫雜湊，因此變更關聯後重新下單不會被冪等重放吞掉。systemd 通道下 vmagent 旗標位於 unit 檔；待 unit 產生跟上後一併處理。
- docker 通道下，vminsert/vmselect 的 -storageNode 同樣由平台於部署時呈現：有關聯 storageNode 時用關聯值，否則用對端主機可達位址（<主機管理 IP>:8400/8401）——不再使用容器內不可達的 127.0.0.1。

</details>

<a id="sec-config-management"></a>
<details>
<summary><b>設定管理 (/config-management)</b></summary>


- 獨立入口（維運群組）：全部已部署元件的設定自動納管，首屏完整清單（主機／元件／目前版本／漂移狀態／健康）；既有執行個體可一鍵納管。漂移「未知」表示從未下發或未納管（無現行版本可比對）。列內「連結目標」是真實版本掛載的載體檔案（點選管理；一個載體可容納多個版本）。
- 列內動作：查看版本歷史、下發所選版本、觸發漂移核對、採納並確認（主機狀態與平台不同時，先看差異，再決定採納為平台版本或以下發覆寫）。漂移核對只比對主機檔案雜湊與現行版本並標記——絕不覆寫。採納是將主機目前檔案拉回為平台草稿，確認後成為現行版本（適合納管後首次對齊）。
- 下發前自動執行五項檢查：內容雜湊與已驗證物件一致、現行版本未被他人變更、基準非目前現行版本時確認差異、模組移除／驗證類變更二次確認、元件套用方式已驗證。任一失敗即擋下並列出原因。
- 部署通道完成後，納管狀態自動回寫——不必手動登記。

</details>

<a id="sec-config-gen"></a>
<details>
<summary><b>設定產生精靈 (/config) — 三引擎、八步驟</b></summary>



三個採集引擎（SNMP、Telegraf、Categraf）共用一個八步驟精靈，步驟與規則相同；只有步驟 6 的寫入段形狀不同：

1. **選引擎與元件版本**：選擇引擎（snmp / telegraf / categraf），再選採集器元件與版本（版本下拉＝登記中鎖定版本）。使用 snmp 引擎時，vmagent 自動勾選並鎖定為必要夥伴（snmp_exporter 只翻譯，vmagent 負責抓取），不能取消勾選。
2. **選目標裝置**：多選已納管裝置；缺少產生前提的裝置變灰並附原因（無憑證、無所屬採集器執行個體等），使有問題的裝置絕不混入產生。
3. **選 MIB 模組**：依所選裝置類別的聯集列出適用模組（適用性＝語意登記 × 裝置類型預設集合；lldp_neighbor 為拓撲專用、需主動選入；ups 模組只適用於 device_type=ups；資產層模組不進輪詢集合，但 snmp.yml 仍完整包含）。
4. **選 OID／表格欄位**：MIB 目錄是語意登記的投影；表外模組一律關閉失敗。表格以欄位選取，ifName 永遠納入。OID 類別快速選取位於頂部（介面流量／錯誤與丟棄／介面狀態／CPU／健康感測器／系統／資產／LLDP／UPS，與語意家族對齊）；點選類別可選取／取消整個家族，與逐項選取雙向同步。
5. **逐項即時驗證**：每個所選項目都真實採集（純量 GET、表格欄位 walk 上限 20 列）；只有有值的項目通過，有問題的項目預設捨棄（或明確保留，標記 user_kept_after_failed_test）；整次測試寫入稽核。產生條件：每個裝置×模組至少有 1 個通過或保留的 OID 且已儲存選取集合；所選裝置其他模組的待決選取會擋下整個裝置；裝置間所屬採集器執行個體不同時，以第一台裝置為準。
6. **寫入目的地與關聯**：「寫入哪個監控後端」在此決定，不由部署旗標決定：自資料來源清單選寫入目標（或經一鍵關聯選已部署對端），平台將寫入段呈現進輸出——snmp 引擎呈現 vmagent 的 remoteWrite 與抓取目標，telegraf 呈現 [[outputs.*]]，categraf 呈現 [[writers]]；未選取時使用範本預設（單主機迴路）。抓取與寫入目的地在輸出中都可見且可編輯。
7. **產生設定**：逐引擎建立 config_versions 草稿（status=generated，絕不直接成為現行版）：snmp 引擎成對產生 snmp.yml＋vmagent 抓取設定（引用封閉驗證要求目標 exporter 執行個體已具備該模組的 snmp.yml，因此先 snmp.yml）；telegraf 產生含 inputs.snmp 的採集設定；categraf 產生主設定 writers 段加外部載體外掛設定（conf/input.snmp/snmp.toml）。草稿可在部署精靈中進一步編輯與驗證。
8. **下發**：五項下發前檢查（內容雜湊、現行版本未被他人變更、非基準差異確認、刪除／驗證類變更二次確認、套用方式驗證），再經套用矩陣鎖定閘門。vmagent 抓取設定不整份覆寫——只新增／更新平台管理的 job 段（以 job_name 識別）；目標上其他既有 job（含手寫）全數保留，下發前備份現場檔案（保留最近 5 份、滾動），且只有在 YAML 有效＋重新載入成功後才算已套用。套用後由資料面判定決定（每個目標執行個體 up＋業務樣本進來）。下發順序（snmp 引擎）：先 vmagent 抓取設定，等其套用，再 snmp.yml；反序或同時下發會被擋下。慢週期模組（採樣 ≥300s）依其自身週期給判定視窗，判定備註會寫「慢週期進行中」——這是等待規則，不是失敗。

</details>

<a id="sec-overview"></a>
<details>
<summary><b>平台總覽 (/overview)</b></summary>



- 一屏：主機／執行個體／訂單／設定漂移／備份的即時計數與異常清單，來自 GET /api/overview（真實彙總；無資料時為空，絕不捏造）。
- 「設定漂移」卡片跳轉至設定管理頁查看詳情。

</details>

<a id="sec-deploy-center"></a>
<details>
<summary><b>部署中心 (/deploy-center)</b></summary>


- 部署中心只做「進度＋紀錄」：訂單清單顯示訂單編號、類型、目標（主機 · 元件）、即時進度條（步驟 x/y，進行中自動重新整理，與叢集頁同一元件）、狀態，以及開始／結束時間；列內動作只有步驟詳情、重試失敗步驟、整單回滾。訂單不在此建立：升級／設定更新／下線經主機登記中的執行個體層動作，安裝經部署精靈，設定輸出與漂移核對在主機詳情頁逐主機查看／啟動。
- 下發套用矩陣未驗證（pending_verify）的版本會回傳 422。
- 整單回滾（訂單列的「回滾整單」）：先預覽——逐主機與元件將回到哪個版本／設定，以及不能回滾的原因（無先前版本、之後有變更等）；確認後建立並執行回滾訂單（POST /api/deploy-orders/:id/rollback）。回滾訂單本身不會自動回滾。
- 帶設定升級：在主機登記中建立執行個體「升級」訂單時可帶設定選項——升級預覽逐項列出新舊範本差異；勾選要帶過去的差異，未勾選者保留舊值。兩種比對模式：目前設定的原始範本呈現可追溯時用三方比對（區分手動編輯與範本變更）；否則用雙方比對（列出目前設定與新範本的每項差異，預設保留目前內容）。確認後建立升級訂單：新設定在二進位檔交換後、啟動新版本前寫入，且只有三個判定步驟全過後才成為現行版；任一步驟失敗先寫回舊設定，再還原舊二進位檔；還原失敗時自動建立整單回滾訂單。
- 動作前備份閘門：安裝、整單回滾、生命週期與設定更新訂單在建立 execute 訂單前先做平台備份（類型 "pre-action"）；備份失敗直接拒絕訂單（503 pre_action_backup_failed）——絕不在故障狀態執行。dry_run 不觸發。
- 同執行個體進行中互斥：同一主機同一元件已有進行中的安裝／升級／解除安裝訂單（尚未終結）時，為同一位置建立新訂單會被拒絕（409 order_inflight_conflict，並指出進行中訂單）——相依元件也在互斥範圍內（例如 promtail 訂單進行中時，其相依 loki 不能先退役）。等進行中訂單完成後再建立；重送同一計畫仍走冪等重放，不算衝突；dry_run 訂單不參與。
- 無設定首次安裝的範本回退：安裝訂單未帶設定版本時，有精靈範本的元件會寫入並下發平台呈現的預設設定（使容器不因缺少設定檔而崩潰迴圈）。若檔案已存在於主機：與目前範本逐位元相同 → 接受為已存在；未在設定版本管理下啟用的舊平台範本呈現 → 自動重新整理為目前範本（步驟收據標記 template_refreshed）；操作者提供的設定與現行版本下的檔案絕不覆寫。
- 解除安裝／下線（退役）：執行個體退役經生命週期訂單；退役後設定納管同步退出（在設定管理清單標記 retired，不再參與漂移核對）。
- 部署報告：每張訂單完成後，其部署報告（元件／主機／版本／結果摘要）可自部署中心匯出。
- 生命週期訂單的成品路徑在 execute 時必填；sha256 於建立訂單時計算，並與版本登記中的鎖定摘要核對。
- 回收區（回滾目的地）：整組回滾在叢集部署頁逐組執行（帶整組判定脈絡）；解除安裝／退役經主機登記中執行個體列的「下線」（可選擇一併清除資料）；設定版本回滾在設定管理頁逐版本執行。
- 計畫預覽與安裝下單在部署精靈進行；計畫預覽不保存，本頁無歷史計畫清單。
- 執行個體層動作（主機登記展開列與主機詳情執行個體表）：每列有「升級」、「設定更新」與「下線」——升級自登記中選目標版本（無更高版本時停用並註記「已是最新」）；設定更新選該執行個體的設定目標與要下發的版本；下線是解除安裝訂單（可選擇一併清除資料）。三者都經訂單引擎建立訂單，再跳轉部署中心看進度。

</details>

<a id="sec-cluster"></a>
<details>
<summary><b>叢集部署 (/cluster-deploy)</b></summary>



- 步驟精靈建立叢集（三步驟，每步可回訪、狀態保留）：步驟 1 選主機（未勾選主機＝不能繼續）；步驟 2 指派角色（依角色列組成：vmstorage/vminsert/vmselect/vmauth，逐主機勾選角色；vmauth 必備，預設在第一台主機勾選；埠號衝突當場標記）；步驟 3 設定參數並確認訂單（群組名稱、整個叢集鎖定一個版本、部署／執行模式、vmauth 帳號／密碼、規模確認；分片數＝儲存主機數，複寫因子自動推導——儲存主機 ≥2 時為 2，單主機為 1）。沒有範本／設定檔步驟：所見即所下單；下單後逐節點訂單以一批執行。
- vmauth 必備：整叢集部署時隨叢集落地；也可作為一般執行個體單獨部署，供 vmagent/vmalert 選為 remoteWrite 入口。整叢集部署後，vmauth 自動登記為資料來源，且只有經它真實寫入與真實查詢通過後，叢集判定才轉綠。
- 整叢集、一張訂單：群組下發＝逐節點子訂單以一批執行；群組中任一節點失敗，整組不下發。回滾是群組清單中的一個「回滾整組」動作（成員逐一退役，資料保留）。部署後平台自動執行一次整叢集判定（群組列標記 "auto"）；也可手動重跑。
- 叢集判定＝法定人數在線＋分片完整覆蓋＋複寫因子達成；任一節點狀態未知，整組不判定為健康（未知絕不為綠）。停止一個儲存節點會使判定轉為非綠並指出未覆蓋分片；復原後回到綠色。
- 擴容：新增儲存節點後舊資料不會自動重新平衡；擴容需要手動視窗。下發前有「擴容註記確認」步驟；未確認時 API 以 422 擋下。
- 逐組隔離：每組有隔離基準（第一組 0，之後遞增）；埠號依基準偏移（+100/組），容器／目錄／unit 名稱帶群組後綴，使多個叢集可在同一主機共存；既有群組維持基準 0，不變。
- 前提：登記中的叢集元件（vmstorage/vminsert/vmselect/vmauth）必須先在元件登記（seed）中完整登記；缺少任一者頁面會擋下並提示。
- 參數規則：複寫因子（-replicationFactor）設定於 vminsert 側，≤ 分片數；分片數＝儲存角色節點數，自動計算；同機部署＝多角色在一台主機。
- 表單欄位規則：叢集版本＝四個元件全鎖定一個版本，選一次；部署通道＝整組一個通道（docker 或 systemd）；執行模式 execute＝真實下發，dry_run＝真實預檢＋唯讀（不落到主機）。
- 整叢集滾動升級：群組列「升級整組…」，選目標版本，整個叢集逐節點滾動並鎖定一個版本（含 vmauth 入口的節點最後滾動；節點內 storage→insert→select→auth）。每個節點必須通過探測才前進；任一節點失敗即停止滾動，並照實呈現混合版本狀態。滾動停止或完成後，「降級至升級前版本」依滾動前快照逆序將整個叢集滾回。升級完成後自動執行一輪判定。

</details>

<a id="sec-nightingale"></a>
<details>
<summary><b>夜鶯成組部署（元件鍵：nightingale）</b></summary>


- 夜鶯不走一般安裝：群組必須經群組端點建立（裸安裝訂單會被擋下並提示使用群組建立）——MySQL＋Redis＋夜鶯本身，三個服務一張訂單，同生共死，整組回滾。
- 群組參數：目標主機、版本、執行模式（dry_run/execute）、管理員密碼（必填，≥8 字元，禁止官方預設密碼——管理員於首次啟動以此密碼建立，具強制變更語意）、MySQL 密碼（選填；平台產生並存為憑證設定檔）、VM 資料來源（自資料來源清單明確選取，用於在群組內登記夜鶯的指標資料來源）。
- 首次啟動自動建表；部署後 VM 資料來源自動登記進夜鶯（在那裡可直接選取做圖表與告警）。預設群組名稱為 host-<主機編號>；在同一主機再建一組會撞名——變更群組名稱後重試。
- 退役經整組回滾：三個服務逐一退役，並驗證停止且清空後才落「已回滾」標記。

</details>

<a id="sec-hosts"></a>
<details>
<summary><b>主機與主機詳情 (/hosts)</b></summary>


- 主機納管、Docker 安裝與狀態在此；Docker 安裝命令清單進入任務日誌與稽核。
- 執行個體狀態以四來源綜合判斷照實呈現；稽核可依物件類型 host 篩選。
- 主機頁只儲存憑證引用；憑證設定檔在「憑證」頁管理。
- Docker 安裝是數分鐘的任務：任務編號回傳後，在任務中心看進度與日誌尾段；依部署訂單編號經任務中心鑽入步驟與收據。

</details>

<a id="sec-devices"></a>
<details>
<summary><b>裝置 (/devices)</b></summary>


- CSV 匯入：錯誤列逐一呈現，絕不默默整批失敗。
- 裝置層採集間隔是預設值；實際間隔在選取集合與模組層落入流量／狀態／健康／鄰居層級。
- 邊界：批次裝置動作 POST /api/devices/batch 在本頁無面板。
- 目前呈現為最簡裝置清單；分頁／篩選／CSV 匯出不在本頁。
- 經 SSH 一鍵啟用 SNMP（列動作「經 SSH 啟用」）：先在憑證頁建立 SSH 憑證（device_config_ssh 私鑰 / ssh_password），在抽屜中選憑證並綁定裝置 →「偵測品牌與 SNMP 狀態」（唯讀探測自動識別品牌；主機指紋首次見到時登記，之後嚴格比對）→ 填入 v2c community 或 v3 使用者／驗證／加密，加上系統名稱／位置／聯絡人 →「預覽完整命令」逐一檢查（變更參數須重新預覽）→「一鍵啟用」（高風險確認碼）→ 逐命令回顯，出錯停止不重試，最後以新參數真實 SNMP GET sysDescr——通過才算啟用。十個品牌：通用 Linux（net-snmp，缺少套件時自動安裝，真實硬體已驗證）、Huawei/Cisco/H3C/Juniper/Arista/Fortinet/MikroTik/Dell/HPE（命令逐行對照廠商官方命令參考驗證；未經真實硬體驗證的品牌在 UI 標記「待生產校準」——生產使用前先在測試裝置檢查完整命令）。稽核只記錄憑證 ID 與命令雜湊，絕不記錄密碼。

</details>

<a id="sec-components"></a>
<details>
<summary><b>元件與版本登記（部署精靈步驟 2「版本登記」）</b></summary>


- 元件庫已離開頂層導覽：元件／版本／成品登記與版本管理位於部署精靈步驟 2「選版本」旁的「版本登記」抽屜；舊 /components 位址重新導向精靈並開啟該抽屜。登記檢視只呈現登記與版本；不直接部署。
- Alertmanager 通道政策：目前僅 email / Webhook（第一期上限，其他通道未整合）；元件抽屜標題只陳述其用途，規劃政策只記錄於此。
- 版本管理遵循 VS-1：變更預設版本＝恰好一次翻轉＋稽核。Docker 通道覆蓋與官方映像檔摘要在內部台帳。

</details>

<a id="sec-prometheus"></a>
<details>
<summary><b>Prometheus（元件鍵：prometheus）</b></summary>


- 平台擴充元件，與 vmagent 的抓取設定不同：其自身設定檔為 prometheus-server.yml（vmagent 的抓取設定是 prometheus.yml——不撞名）；預設版本 v3.16.0，可經 docker 與 systemd 部署。
- 用法：在部署精靈中如任何元件勾選 prometheus → 選版本 → 選主機 → 選通道 → 在步驟 5 編輯其設定（global/scrape_configs/remote_write/rule_files 等頂層段）→ 儲存草稿並驗證（它有專屬設定驗證：頂層欄位或段形狀錯誤會指出行號）→ 建立訂單並下發。
- 健康端點 /-/healthy（9090）；部署後自動登記為資料來源（類型 Prometheus），可被 grafana 關聯選為指標資料來源；vmagent 可 remote-write 進它，之後資料來源頁探測應顯示 up。
- 注意：設定變更經設定更新訂單（下單前自動備份；備份失敗拒絕訂單）；rule_files 引用的規則檔必須存在於目標主機的落地路徑——這由您負責。

</details>

<a id="sec-categraf"></a>
<details>
<summary><b>Categraf（元件鍵：categraf）</b></summary>


- 正式元件：可在部署精靈選取，docker / systemd 通道與其他元件同一鏈；預設採集間隔 60 秒。
- 精靈設定步驟寫入主設定 config.toml（平台範本）：[global] 取所選 hostname，providers=["local"]；[[writers]] 預設第一台主機 :8428——請改為真實寫入目標；[http] 段啟用監聽 :20090，健康端點 /metrics（健康規則記錄為待驗證，直到即時探測填入；平台不假裝已驗證）。
- 夜鶯 ibex 與 heartbeat 段需要 n9e 伺服器位址，平台不寫死：範本中兩段皆關閉且位址為空；需要時填入。
- SNMP 外掛設定仍在「設定產生」頁逐裝置產生（conf/input.snmp/snmp.toml），與部署元件本身是分開的一條線：systemd 下外掛設定落在與主設定同一目錄，經 local provider 載入；docker 下目前只掛載主設定檔，外掛設定必須另行放入容器的 /etc/categraf/input.snmp/（已知缺口）。
- 版本列（v0.5.24/v0.5.23/v0.5.22/v0.5.19）登記時全為待驗證；只有 digestfill 回填映像檔／資產摘要後訂單才開放。

</details>

<a id="sec-grafana-pack"></a>
<details>
<summary><b>Grafana 平台元件面板包（部署 grafana 時自動下發）</b></summary>


- grafana 帶已關聯指標資料來源部署時，平台隨資料來源 provisioning 產生「Platform components」面板包，落在 Grafana 資料夾「Platform components」（檔案 provider 下發）。裝置面板使用 MIB 頁的裝置面板通道；兩者絕不混雜。
- 納入哪些面板取決於兩件事：指標資料來源背後的後端形狀（單節點 VictoriaMetrics / VM 叢集 / Prometheus），加上與 grafana 同主機或同訂單執行的元件（vmagent/vmalert/prometheus）——缺元件就缺面板。
- 面板經儀表板變數 DS_METRICS 引用資料來源，絕不寫死 uid 或位址；uid 帶固定 mibui-plat- 前綴，重新部署覆寫同一 uid。下發前清除面板目錄舊檔案，使組成變更（元件下線、後端形狀變更）不留陳舊面板。
- grafana 未關聯指標資料來源：整包略過，原因寫入部署訂單詳情，訂單不被擋下。面板要畫出曲線，這些元件自身的 /metrics 必須已抓取進所選資料來源。

</details>

<a id="sec-credentials"></a>
<details>
<summary><b>憑證 (/credentials)</b></summary>


- 具名設定檔；明文輸入、加密存放、遮罩輸出；變更設定檔一次，每處引用隨之跟上。
- 輪替（設定檔列「輪替」）：有狀態三步輪替——先以新密碼對引用該設定檔的裝置／執行個體測試連通性；測試通過後才切換引用，舊密碼保留 24 小時供一鍵回滾；測試失敗則什麼都不切換，並指出失敗物件。整次輪替寫入稽核。一般編輯（非輪替）不經測試立即生效——重要憑證請用輪替。
- SNMP 憑證全平台唯讀；v3 密碼為秘密槽酬載（#auth/#priv 只記錄金鑰槽）。
- 寫入 community／寫入權限不能做成設定檔；community 字串是唯讀材料，做成設定檔後絕不回顯。
- 編輯設定檔時，秘密／密碼留空保留目前值；SSH 私鑰採完整 OpenSSH PEM 文字；SSH 密碼是權宜之計——優先使用私鑰；api_token 憑證不支援有狀態輪替，直接編輯設定檔。
- 憑證巡檢＝對引用該設定檔的每台裝置做一次 GET sysUpTime.0；分類變更寫入稽核。

</details>

<a id="sec-mib"></a>
<details>
<summary><b>MIB 庫與 OID 樹 (/mib-library, /mib-oid)</b></summary>


- MIB 套件必須通過三項驗證——語法、IMPORTS 完整性、物件定義；失敗套件絕不進入 OID 樹。OID 樹只投影已驗證套件與預設種子；選取出處為 vendor_mib | rfc | measured。
- MIB 庫匯入：散檔經 POST /api/mib-packages，zip 套件經 POST /api/mib-packages/import；品牌以企業編號範圍驗證（Huawei 2011 / H3C 25506 / Cisco 9）。
- 黑名單防範巨大表格／整樹 walk（mib-2 及其下子樹根永遠擋下）；單點即時測試使用裝置設定檔憑證（不手填），OID 錯誤／命中黑名單的失敗分類照實記錄。
- 上傳 MIB 套件＝升級時重新上傳新版本；舊版本保留。OID 樹由編譯結果建立，區分純量／表格，INDEX 逐段呈現；純量執行個體後綴 .0 永遠存在。
- MIB 庫為空時，在上方匯入檔案（.mib/.my/.txt 或 .zip），或經「掃描來源」登記目錄——掃描先預覽，確認後才納入；點選版本套件卡片查看檔案層與缺口詳情。

</details>

<a id="sec-templates"></a>
<details>
<summary><b>範本資產（已退役）</b></summary>

- 該頁只登記、從不呈現，與設定產生／精靈範本系統零引用；側欄入口與頁面已移除。後端登記表與 API 照原保留（0 列）；恢復它需要新專案。

</details>

<a id="sec-quality"></a>
<details>
<summary><b>採集品質 (/quality)</b></summary>


- 接通 GET /api/quality/silent-devices 與 POST /api/health/synthesis/run；沉默判定為四來源綜合判斷「來源 4 資料新鮮度」= down。
- 規則：消費最新一輪四來源綜合判斷，不另行判斷；空清單 ≠ 無沉默——無綜合判斷紀錄時 available=false，必須先執行一輪健康綜合判斷。
- 沉默元件執行個體＝已部署且來源 3 資料面 down（up=0 持續超過門檻週期）；缺失序列提示重用綜合判斷時已取證的 selector（Detail.selector + samples=0），不做第二次查詢判斷。
- 邊界：樣本數下降 >30% 特例、sysUpTime 回退特例加結構化失敗分類，以及背景定期排程尚未接通。

</details>

<a id="sec-logs"></a>
<details>
<summary><b>日誌 (/logs)</b></summary>


- 接通 L1 POST /api/logs/search（平台／部署／任務，時間視窗 ≤90 天、層級、多詞 AND、page_size ≤500、keyset 游標）；掃描護欄 platform≤20000 / deploy≤2000 / task≤20000。
- 邊界（WP-08）：裝置 syslog 按月分片與 FTS5 尚未接通；device_id / group_id / severity_max / facility / program 篩選目前不支援。

</details>

<a id="sec-events"></a>
<details>
<summary><b>事件中心 (/events)</b></summary>


- 唯讀篩選與分頁；標記已讀 API 不在目前契約內。篩選欄位與 API 參數對應：kind（事件類型，例如 deploy_failed）、severity（info/warn/error）、read、from/to（時間視窗）。
- 讀取側只讀 platform_events（部署／備份／健康等平台事件），與 Agent 回填報告（agent_events）、任務流（task_events）及 SNMP Traps 嚴格分離。生產者接線：部署引擎（每張真實訂單失敗一列）、備份（成功／失敗各一列）、健康綜合判斷（每完成一輪一列）。

</details>

<a id="sec-audit"></a>
<details>
<summary><b>稽核 (/audit)</b></summary>


- 稽核日誌只附加：查詢 API 無更新／刪除入口，本頁無編輯入口。
- 記錄範圍：訂單建立與狀態轉換、設定下發與採納、憑證設定檔化／輪替／巡檢、執行個體退役與整組回滾、高風險操作確認、備份與還原布防、登入與帳號變更——全部寫入操作完整稽核（誰、何時、對哪個物件、做了什麼、結果）。
- 用法：依物件類型（例如 host / deploy_order / credential）與動作篩選，往回翻時間；匯出目前篩選結果供保留或稽核交付。稽核是唯讀證據面：頁面上任何業務操作都不重寫既有稽核列。

</details>

<a id="sec-tasks"></a>
<details>
<summary><b>任務中心與任務詳情 (/tasks)</b></summary>


- 任務由執行引擎排入佇列；執行器重新啟動時，啟動核對將遺留任務判定至終結狀態；事件來源 task_events（單調 seq），重新連線依 last_seq 回填。

</details>

<a id="sec-setup"></a>
<details>
<summary><b>首次啟動 (/setup)</b></summary>


- 兩步：設定平台主金鑰 → 建立管理員帳號。兩者完成前其他功能不可用；之後此精靈入口永久關閉，您會落在總覽。
- 主金鑰明文只呈現一次：立即匯出並保存，與備份分開存放；遺失將使憑證無法復原。

</details>

<a id="sec-settings"></a>
<details>
<summary><b>設定 (/settings)</b></summary>


- 已接通寫入操作：建立備份 POST /api/backups、還原布防 POST /api/backups/:id/restore（停止並交換檔案）、帳號建立／編輯／停用 POST/PUT/DELETE /api/users。
- 高風險操作確認碼（設定頁「高風險操作確認碼」卡片）：無登入模式下，退役、整組回滾、設定回滾、備份還原等高風險操作需要二次確認碼（防範指令稿誤呼叫）。確認碼由部署者在伺服器側設定（MIBUI_DANGER_CONFIRM_CODE）；在設定頁輸入只保留於本頁工作階段（關閉即清除），執行高風險操作時自動附上。
- 備份還原規則：還原＝停止並交換檔案。API 驗證 sha256、自動做還原前備份、產生還原指令稿，並設定待還原狀態；檔案交換與重新啟動由指令稿在停止時完成。主金鑰檔不打包進備份（還原後憑證解密依賴原始主金鑰，必須與備份分開保存）。
- 排程備份（設定頁「排程備份與備份目錄」卡片）：平台資料庫定期快照，只保留最新 N 份；開啟「重大動作前自動備份」時，部署下單／整單回滾／解除安裝執行前自動備份；一鍵還原＝布防後平台下次啟動自動交換資料庫（先自動做還原前備份），布防可撤銷（DELETE /api/backup-restore/pending）。三條備份規則：排程與動作前備份只保留最新 N 份，較舊者自動刪除；手動備份與還原前備份絕不自動刪除。備份設定本身存於平台資料庫，因此還原舊備份也會還原當時的設定。
- 邊界：SPEC B15 全域設定儲存（門檻／並行／保留／health_policies）與獨立主金鑰匯出／輪替尚未接通。

</details>

<a id="sec-backup"></a>
<details>
<summary><b>備份與還原（設定頁）</b></summary>


- 三種備份：**排程備份**（設定頁「排程備份與備份目錄」卡片，平台資料庫定期快照）、**動作前備份**（安裝／整單回滾／解除安裝／設定更新下單等重大動作前自動執行；備份失敗拒絕訂單，見部署中心）、**手動備份**（備份清單「建立備份」）。另加**還原前備份**：還原布防執行時自動執行。
- 保留：排程與動作前備份各只保留最新 N 份（可在設定卡片變更；目前平台值 1），較舊者自動刪除；手動與還原前備份絕不自動刪除——在備份清單手動清除。
- 還原＝布防資料庫交換：點選備份列「還原」即布防——API 驗證備份 sha256、自動做還原前備份、產生還原指令稿，並設定「待還原」狀態；實際檔案交換在平台下次啟動停止時發生（停止並交換），之後平台處於備份時狀態。布防可撤銷（DELETE /api/backup-restore/pending）；撤銷後下次啟動照常進入既有資料庫。整次還原寫入稽核並記錄為平台事件。
- 主金鑰不打包進備份：備份只含平台資料庫；還原後憑證解密依賴原始主金鑰檔，必須與備份分開保存（見「首次啟動」）。備份設定存於平台資料庫，因此還原舊備份也會還原當時的備份設定。

</details>

<a id="sec-version-tool"></a>
<details>
<summary><b>版本摘要回填工具（維運命令）</b></summary>


- 元件版本中的 digest_pending 列可離線以工具回填：backend/cmd/digestfill 自官方來源計算 sha256 並登記（只寫入工具真實計算的摘要；算不出來列維持待決——絕不捏造）。

</details>

<a id="sec-datasources"></a>
<details>
<summary><b>資料來源（維運群組「資料來源」頁）</b></summary>


- 資料來源是第一公民實體：名稱、類型（VictoriaMetrics/Prometheus/VictoriaLogs/Loki）、查詢位址、寫入位址、驗證、備註。兩種來源：
  - **外部登記**：資料來源頁「新增資料來源」登記既有外部資料來源；指標類型寫入位址留空時，依查詢位址＋/api/v1/write 推導。登記後立即探測一次。
  - **平台部署**：平台部署的 vmauth、單節點 VictoriaMetrics、vmselect、vminsert、Prometheus、VictoriaLogs 與 Loki 在部署後自動登記（來源標記「平台部署」），位址跟隨執行個體端點；此類列只能編輯備註、不能在此刪除（隨執行個體解除安裝自動移除）。
- 狀態只源自探測：可用（即時查詢／健康端點探通）、未確認（尚未探測，或端點需要驗證——探測不帶憑證，狀態維持灰色）、不可達（探測失敗，註明原因）。平台每 2 分鐘同步＋探測；頁面提供手動「同步並探測」或逐列「探測」。
- 用法：vmagent 的寫入目標、vmalert 的資料來源，以及 grafana 的指標／日誌資料來源全自同一清單選取（部署精靈設定步驟的「關聯資料來源」）。選取器中無合適資料來源時，點選「新增資料來源」當場登記既有外部來源；它會自動選取並儲存關聯，不必離開精靈。
- vmagent 不再強制補齊 victoria-metrics：部署 vmagent 只安裝它本身；寫入目標在設定步驟自資料來源選取，或套用範本預設（單主機迴路），之後可在設定管理新增關聯再重新部署。
- 邊界：被元件關聯佔用的資料來源不能刪除（先解除關聯）；vmalert 的 remoteWrite/remoteRead 不跟隨資料來源關聯（叢集形狀下，狀態回寫使用寫入面，與查詢面是不同對端）；grafana 資料來源關聯經 grafana 部署時寫入的 provisioning 檔案生效——變更關聯後重新部署 grafana。

</details>

<a id="sec-panel-builder"></a>
<details>
<summary><b>面板建構器（維運群組「面板建構器」頁）</b></summary>



- 用法：命名建構 → 選已登記指標資料來源 → 選資料 →「產生面板」→「預覽」看圖表 →「儲存建構」→ 在「下發至 Grafana」下選目標 grafana 執行個體與憑證，讀取並選其資料來源 →「下發」。建構可重新編輯與重新下發，以同一 uid 覆寫同一儀表板，不產生重複。
- 兩種選資料方式：① 元件指標——指標清單自所選資料來源即時查詢，依 job 分組（平台抓取 job 名稱為元件名稱）；勾選指標名稱即可。② SNMP 裝置指標——選裝置，再自 MIB 面板對應表勾選 OID（與裝置面板產生器 panelgen 同一張表與同一建構）。
- PromQL 由平台組裝：一般指標為 `metric{job="component"}`；計數器（`*_total`/`*_count`）自動包入 `rate(...[4m])`（視窗依 60 秒抓取間隔推導）；SNMP 面板依對應表形狀組裝（速率類 rate×8，狀態類原始值加列舉名稱翻譯）。清單中每個面板都呈現其最終 PromQL。
- 預覽：平台直接對資料來源執行 query_range；無資料或資料來源不可探測的面板逐面板陳述原因——不畫空圖。下發前，平台對每個面板再執行一次即時查詢；任一面板無資料即指名擋下整單——空圖絕不出貨。
- 邊界：預覽與下發前資料檢查不帶資料來源憑證（與探測同一規則）——資料來源端點需要驗證時，錯誤照實回報；下發經目標 Grafana API，使用自憑證庫選取的憑證（API key 或 "user:password"）。SNMP 面板要求裝置資料已在所選資料來源中（vmagent 抓取 snmp-exporter 並寫入）；否則預覽呈現無資料且下發被擋——這是預期行為，不是故障。裝置面板包（MIB 頁裝置面板下發）是與建構器共存的分開既有通道。
- 標題規則：Grafana 面板標題只帶語意名稱（指標的業務意義名稱），絕不帶裝置／物件名稱——物件名稱放在圖例與面板說明；唯一例外是單物件面板，標題為「語意名稱 · 物件名稱」（語意名稱在前）。儀表板標題與說明帶所選物件清單。平台內預覽為兩行（小灰字物件名稱＋亮色語意名稱），與 Grafana 側規則不衝突。
- 多裝置呈現：同一指標跨多裝置合併為一張圖（圖例區分裝置），絕不一裝置一圖；裝置多時圖只畫 TopN 曲線，其餘列於面板說明，單裝置鑽取使用裝置面板通道。

</details>

<a id="sec-states"></a>
<details>
<summary><b>狀態四色</b></summary>


- 正常（綠）／警告（黃）／異常（紅）／未知（灰）；圖例不平鋪於任何頁面——將游標停在任一狀態徽章上即可看四色對照。未知永遠灰色；平台絕不把未知塗成綠色。

</details>

</details>
