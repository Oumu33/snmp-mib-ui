# 生成产物测试靶机验证记录（WP-03 T14）

> 靶机唯一事实：内部台账（`udp 127.0.0.1:161` 只读 snmpd、community `mibui-ro`〔限源 127.0.0.1〕、
> 标准 MIB-II system + ifTable/ifXTable 完整可读、6 接口、ifHC* Counter64 全有值）。
> 生成引擎基准版本：snmp-exporter **v0.31.0**（定版点 1）。
> 验证执行器：`backend/cmd/selfcheck`（读平台库生成 draft → masterkey 解密回填〔仅内存、必进审计〕→
> 物化 0600 临时文件 → snmpx 逐 OID 干跑 → v0.31.0 真实试加载与抓取 → 负向用例 → 索引实测 → 证据 JSON）。
> 凭据红线：本文与证据 JSON 不含任何凭据材料（物化文件 0600 用后即删；`community: cred://1` 引用记法经
> DecryptWithAudit 在内存回填后由 exporter 消费）。

## 0. 验证对象与结论速览

| 项 | 值 |
|---|---|
| 验证版本 | config_versions id=13（version_no=10，status=generated，content_hash=b770a8cd6f43b1e8…） |
| 模块干跑 | 5/5 模块 walk/get 全部执行完成（空子树如实注记，非失败） |
| exporter 试加载 | **通过**（源码构建 /tmp/snmp_exporter-0.31.0/snmp_exporter，go1.26.0/linux-amd64） |
| exporter 真实抓取 | **通过**（if_mib 模块对 127.0.0.1：35 样本行、snmp_scrape_pdus_returned=240） |
| 负向用例 | 4/4 分类符合 testbed §3.6 |
| 索引实测 | ifTable 单段一致；多段复合索引样例=引擎单测（FDB/ARP） |
| 凭据明文 grep | 产物/库/日志/本文全部零命中 |

## 1. 每个 module 的 walk/get OID 集对靶机 100% 干跑（snmpx）

| 模块 | walk 根（结果） | get 标量（类型） | 全过 |
|---|---|---|---|
| entity_assets | 1.3.6.1.2.1.47.1.1.1 → 0 行（空子树：设备未实现该 MIB 域） | — | ✓ |
| entity_health | 1.3.6.1.2.1.25.3.3.1.2 → 0 行（空子树：设备未实现该 MIB 域）; 1.3.6.1.2.1.99.1.1.1 → 0 行（空子树：设备未实现该 MIB 域） | — | ✓ |
| if_mib | 1.3.6.1.2.1.2.2.1 → 132 行; 1.3.6.1.2.1.31.1.1 → 108 行 | — | ✓ |
| system_assets | — | 1.3.6.1.2.1.1.1.0 type=OctetString; 1.3.6.1.2.1.1.2.0 type=OID; 1.3.6.1.2.1.1.4.0 type=OctetString; 1.3.6.1.2.1.1.5.0 type=OctetString; 1.3.6.1.2.1.1.6.0 type=OctetString; 1.3.6.1.2.1.1.7.0 type=Integer | ✓ |
| system_poll | — | 1.3.6.1.2.1.1.3.0 type=TimeTicks | ✓ |

类型核对（指标字典预期 vs 实测）：sysUpTime=**TimeTicks** ✓、ifHCInOctets/ifHCOutOctets=**Counter64** ✓、
ifOperStatus/ifAdminStatus=Integer 枚举值域 ✓（值域映射见产物 enum_values）、sysDescr/sysName 等=OctetString ✓。
空子树说明：entity_assets/entity_health 三张表（entPhysical/entPhySensor/hrProcessor）在靶机（net-snmp 默认模块集）
未实现——walk 0 行属**设备不支持该 MIB 域**的如实结果（testbed 结论速览只承诺 system+ifTable），非遗漏；
真机纳管后按档案回填（与开销账回填同口径）。

## 2. snmp-exporter v0.31.0 真实试加载与抓取

- 构建：goproxy.cn 拉取 `github.com/prometheus/snmp_exporter@v0.31.0` 模块源码 → `go build`（禁 Docker 镜像，符合 T14 best-effort 口径）；产物 /tmp/snmp_exporter-0.31.0/snmp_exporter。
- 试加载：`--config.file=<物化 snmp.yml>`（0600）→ 加载成功（严格 schema 解析：auths 1 + modules 5）。
- 抓取：`GET /snmp?module=if_mib&auth=cred_1&target=127.0.0.1` → HTTP 200，
  snmp_scrape_pdus_returned=240，样本行 35。
- 首屏指标原文（节选，6 接口全量）：

```text
ifHCInOctets{ifIndex="1",ifName="lo"} 6.236163e+06
ifHCInOctets{ifIndex="2",ifName="ens33"} 1.055450359e+09
ifHCInOctets{ifIndex="3",ifName="ens37"} 4.266581e+06
ifHCInOctets{ifIndex="4",ifName="docker0"} 0
ifHCInOctets{ifIndex="5",ifName="br-ea939ba0494a"} 0
ifHCInOctets{ifIndex="6",ifName="tailscale0"} 5.506527e+06
ifAdminStatus{ifAdminStatus="down",ifIndex="1"} 0   ← EnumAsStateSet 状态带形态
snmp_scrape_pdus_returned{module="if_mib"} 240
```

量级对照 testbed.md §3.5（ifHCInOctets.2≈8.76e8 @2026-10-29 文档时点，采集持续增长至 1.06e9，同数量级一致）。
ifName 以关联键标签呈现（DisplayString 渲染）；ifIndex 保留作属性（6.3.6.3）。

### 结构校验（v0.31.0 config schema 严格解析）

以 `config.LoadFile`（UnmarshalStrict）复核生成产物：PARSE-OK auths=1 modules=5；
ifHCInOctets type=counter indexes=1 lookups=1；ifAdminStatus type=EnumAsStateSet enum=map[1:up 2:down 3:testing]。
（T14 结构校验在途发现并修复三处导出器格式差异：help 引号外缀 OID 语法错误、lookups 误用 generator 输入语法
〔source_indexes/lookup 被静默丢弃〕、平台字典 enum 类型导出侧须映射 EnumAsStateSet + OctetString 关联键标
DisplayString——全部「发现即修」并复验通过。）

## 3. 负向用例（分类与 testbed §3.6 一致）

| 用例 | 分类 | 预期符合 | 说明 |
|---|---|---|---|
| wrong_community_v2c | timeout_unreachable | 符合 | v2c 错 community 被 agent 静默丢弃，表现为超时；「认证失败」与「不可达」在 v2c 下不可区分（定版点 4），本类为超时并注记 |
| snmpd_stopped | timeout_unreachable | 符合 | 停 snmpd 后超时（testbed §3.6 同因：无应答） |
| snmpd_recovered | ok | 符合 | 重启 snmpd 后恢复（系统状态还原） |
| unreachable_port | timeout_unreachable | 符合 | 无监听端口超时（testbed §3.6：外部地址无监听同表现） |

注：snmpd 停启属 testbed.md §4 授权工作流，验证后已恢复（snmpd_recovered=ok 行即恢复证据）。

## 4. 索引自检样例

- **ifTable 单段索引（实测）**：walk ifName 首行 `walk 首行 1.3.6.1.2.1.31.1.1.1.1.1 → 实例后缀=1（单段 INDEX=ifIndex 实测一致）`，首接口名 lo。
- **多段复合索引（单测级，禁对靶机整树 walk）**：`configgen_test.go` TestIndexMultiSegmentFDB
  （RFC 1493 INDEX {dot1dTpFdbPort, dot1dTpFdbAddress(SIZE(6))} → `3.0.26.43.60.77.94`，定长段无长度前缀）与
  TestIndexMultiSegmentARP（RFC 1213 INDEX {ipNetToMediaIfIndex, ipNetToMediaNetAddress(IpAddress)} → `2.192.168.1.10`，
  4 字节逐段）；变长段长度前缀、缺段硬失败、段数不符拒绝各有断言（6.3.6.5「按模板字符串凑数不许过审」）。

## 5. 开销账回填（testbed 6 接口实数 vs 6.3.4 模型假设）

- 设计假设（6.3.4 标注口径）：网络设备约 500 条时间线/台（48 口算例）。
- testbed 实测：**6 接口**，if_mib 模块每轮样本行 35（含 ifHC*4+状态/错包列+ifName 关联），snmp_scrape_pdus_returned=240。
- 差异注记：实数远小于假设（本机为非 48 口主机）——假设仍按 6.3.4 标注保留，真机纳管后按设备档案回填真数；本步即最小回填（T14 第 5 项）。

## 6. 缺口与边界（如实登记）

1. **v3 全链未在本靶机验证**：靶机只配 v2c 只读 community（testbed 事实）；v3_verifications 空集为合法状态，
   v3 无登记产物只生成「待验证」标红配置（见 /tmp/wp03-evidence/snmpyml-v3-content.yaml 的 `[待验证标红]` 注记），
   禁默认下发（2.1 前置口径）；扩展靶机 v3 用户须用户明示批准（工作区外系统配置变更），未批准不虚构任何 v3 实测行。
2. vmagent/telegraf/categraf 三产物以结构校验+snmpx 干跑兜底（同源 OID 集），未做三件本体真跑——
   snmp_exporter 为唯一被 8.2 步验活口径直接消费的真实抓取执行者，其全链验证已过；三件本体试跑随 WP-04 部署链。
3. exporter v0.31.0 为源码构建（版本号串为空属无 git 元数据的模块缓存构建）；部署期以 digest 锁定为准（6.4.2.4 不豁免）。

## 7. 证据文件清单（/tmp/wp03-evidence/）

selfcheck.json（本记录数据源）、selfcheck-run.log（执行器输出）、snmpyml-content.yaml / vmagent-content.yaml /
telegraf-content.conf / categraf-content.toml（四引擎产物全文，凭据均为引用记法）、gen-*.json（各拦截实测原始响应）、
credential-check.json（巡检原始响应）、dispatch-501.json、diff-preview.json、negative-viewer.txt、negative-device.txt。
