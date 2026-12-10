# backend/seed/mibs —— 标准 RFC MIB 文本预置（WP-03 定版点 3）

来源：本机 `/usr/share/snmp/mibs/ietf`（snmp-mibs-downloader 1.6 下载，Ubuntu 24.04 宿主），复制入库随平台版本管理，
**不依赖运行宿主机 MIB 目录**。逐包登记出处（SPEC 6.2.1/6.2.4 口径：每份 MIB 强制登记来源）：

| 文件 | 模块 | 来源（RFC/标准编号） | 用途（必采 41 对象对应关系，SPEC 6.3.5） |
|---|---|---|---|
| RFC1213-MIB.txt | RFC1213-MIB | RFC 1213（MIB-II，含 ipNetToMediaTable 多段索引自检样例） | A 系统标量历史出处；ip* 表 |
| IF-MIB.txt | IF-MIB | RFC 2863（ifTable/ifXTable/ifHC*，INDEX=ifIndex） | B 接口 13 对象 |
| SNMPv2-MIB.txt | SNMPv2-MIB | RFC 3418（system 组标量） | A 系统 7 标量 |
| ENTITY-MIB.txt | ENTITY-MIB | RFC 4133（entPhysical*） | C 实体清单 5 对象 |
| ENTITY-SENSOR-MIB.txt | ENTITY-SENSOR-MIB | RFC 3433（entPhySensor*） | C 传感器 3 对象 |
| ENTITY-STATE-MIB.txt / ENTITY-STATE-TC-MIB.txt | ENTITY-STATE-MIB/TC | RFC 4268 | 实体状态 TC 支撑 |
| HOST-RESOURCES-MIB.txt | HOST-RESOURCES-MIB | RFC 2790（hrProcessorLoad） | C 主机 CPU 1 对象 |
| HOST-RESOURCES-TYPES.txt | HOST-RESOURCES-TYPES | RFC 2790（hrStorageTypes/hrDeviceTypes 类型 OID 登记） | hrStorage 分组出处（ 补入，2026-12-03：自 真机 /usr/share/snmp/mibs 标准发行本复制，md5 f3e5b320…） |
| UPS-MIB.txt | UPS-MIB | RFC 1628（ups*） | E UPS 条件必采 6 对象 |
| HCNUM-TC.txt | HCNUM-TC | RFC 2856（Counter64 TC） | 64 位计数器语义支撑 |
| SNMPv2-TC.txt | SNMPv2-TC | RFC 2578/2579 TC 集 | DisplayString/RowStatus 等 TC |
| SNMP-FRAMEWORK-MIB.txt | SNMP-FRAMEWORK-MIB | RFC 3411 | snmpEngine 支撑 |
| BRIDGE-MIB.txt | BRIDGE-MIB | RFC 1493（dot1dTpFdbTable——大表黑名单对象 + 多段复合索引自检样例数据源） | 黑名单与索引自检（禁入采集集） |

**缺口如实登记（不虚构）**：LLDP-MIB（IEEE 802.1AB，D 拓扑源表 6 对象）本机 snmp-mibs-downloader 未含，
镜像源实测不可达（github 不可达为既登记网络事实；gitee/gitcode/jsdelivr 尝试均 404/000）。
lldpRemTable 六列 OID 语义以 **SPEC 6.3.5 原文照录** 为出处（source_ref=SPEC 6.3.5 / IEEE 802.1AB），
MIB 文本缺口留 T7（MIB 包管理批次）按厂商发布渠道补齐；未补齐前 LLDP 对象只按拓扑专项 600s 档登记，不进常规轮询集。

禁令：本目录文件随种子只读预置，**不构成 MIB 编译校验通过**（三项编译校验归 T7）；生成引擎消费的
MIB 语义登记表（configgen 包内）逐条引用本表出处，残缺 MIB 禁静默放行红线不变。

## T7 增补（2026-10-29，MIB 包管理批次）：基础 SMI/TC 模块补齐

gosmi 编译校验实测发现预设集缺基础模块（IF-MIB 等 12 份全部 import 断链——「缺哪个 IMPORTS 点名」行为如实触发）。
按同款出处纪律补齐 6 份（均本机 snmp-mibs-downloader 已有，复制入库）：

| 文件 | 模块 | 来源 | 用途 |
|---|---|---|---|
| SNMPv2-SMI.txt | SNMPv2-SMI | RFC 2578（SMIv2 基础：MODULE-IDENTITY/OBJECT-TYPE/Counter64 等） | 全部 SMIv2 模块的 IMPORTS 根 |
| SNMPv2-CONF.txt | SNMPv2-CONF | RFC 2580（MODULE-COMPLIANCE/OBJECT-GROUP） | 一致性组支撑 |
| RFC1155-SMI.txt | RFC1155-SMI | RFC 1155（SMIv1 基础） | RFC1213-MIB 的 IMPORTS 根 |
| UUID-TC-MIB.txt | UUID-TC-MIB | RFC 6933（UUID TC） | ENTITY-MIB 支撑 |
| IANAifType-MIB.txt | IANAifType-MIB | IANA（ifType 值域；本机 iana 目录，官方维护） | IF-MIB 支撑 |
| SNMPv2-TC.txt（首版即有） | — | — | — |

**仍缺（不虚构，同 LLDP-MIB 缺口纪律）**：
- **RFC-1212（CONCISE-MIB）**：RFC1213-MIB import 其 OBJECT-TYPE 宏定义；rfc-editor.org 实测超时不可达，
  本机下载目录未含。影响：RFC1213-MIB 预设编译报「缺 RFC-1212」（点名精确），A 组系统标量语义不受影响
  （SNMPv2-MIB 同 OID 集已入库且可过校验）。

## change-017 增补（2026-11-01，task-fix-mibmodule）：IANA-ENTITY-MIB 补齐销账

| 文件 | 模块 | 来源 | 用途 |
|---|---|---|---|
| IANA-ENTITY-MIB.txt | IANA-ENTITY-MIB | IANA 官方（https://www.iana.org/assignments/ianaentity-mib/ ；素材=内部台账，handover 线 iana.org 直取在案） | ENTITY-MIB 的 IANAPhysicalClass TC 支撑 |

**缺口销账**：IANA-ENTITY-MIB 自「仍缺」清单移除（上文摘除）——ENTITY 家族解析断链修复
（ENTITY-MIB import IANAPhysicalClass 断链→闭环），mibsvc 测试 documentedGaps 相应条目同步销账
（RFC-1212/LLDP-MIB 两缺口维持登记）。断链实机显形证据：内部台账 案II
（net-snmp 解析链点名 Cannot find module (IANA-ENTITY-MIB)）；闭合实证：同报告 R6b/F3。
- **LLDP-MIB**：见上文首版登记（SPEC 6.3.5 原文照录兜底）。
- **gosmi 解析器局限（非文本缺口，符号白名单随 mibsvc_test 登记）**：SMIv1/v2 基础模块的 ASN.1 构造
  gosmi v0.4.4 不解析——`NetworkAddress ::= [APPLICATION 0] IMPLICIT OCTET STRING`（RFC1155-SMI，标签类型）
  与 `ObjectSyntax ::= CHOICE { … }`（SNMPv2-SMI，CHOICE 构造）均 GetType 不可解析（实测）；受影响预设=
  RFC1213-MIB（NetworkAddress import 断链）与 SNMPv2-CONF（ObjectSyntax import 断链），断链点名如实报错、
  该两模块对 OID 树不可见，其余 16 份预设全部三项通过。补齐途径=上游 gosmi 升级或预设文本注记化，
  随 T7 后续批次处置。

预设种子编译行为（T7 实测口径）：种子集整体校验时上述三个缺口的 import 断链**逐条点名报错（如实呈现）**，
其余模块全部三项通过；失败模块对 OID 树不可见（禁带病入库），补齐文本后重放即恢复。

##  增补（2026-11-17，MIB 库 zip 品牌包导入开放）：③ objects 检查 CHOICE 放行

实测复现（live + 单测双证）：gosmi 加载器对 CHOICE 类型**完全不注册**（RFC1155-SMI `NetworkAddress`
GetNode/GetType 均查无——上文局限实测的根因面），SMIv1 列（RFC1213-MIB `atNetAddress`
SYNTAX NetworkAddress）节点 Type 为空 → mibsvc ③ objects 检查误点名「类型不可解析」→
含 SMIv1 文本的 zip 品牌包整包误拒（live 证据：19 份标准 MIB 包仅此一错被 422 quarantine）。

修复口径（mibsvc.Compile ③）：节点 Type 为空且为标量/列时，回查 AST 声明 SYNTAX 类型名——
包内可解析 CHOICE 类型（AST 层已定义、OID 语义在位，非 TC 缺失非 IMPORTS 断链）如实放行；
包内查无的 CHOICE 名仍逐一点名不涂绿（mibsvc_test TestCompileChoiceSyntaxColumn 双向回归）。

边界如实登记（不虚构）：import 检查（②）对「从包外模块 import CHOICE 类型」（如 zip 不含
RFC1155-SMI 而 import 其 NetworkAddress）仍如实点名——注册表看不见 CHOICE，包内自带基础
SMI 文本即过（厂商包随附 RFC1155-SMI 为常规形态）；预设种子逐文件编译行为不变
（RFC1213-MIB 单文件编译仍因 RFC-1212/NetworkAddress 两缺口受损，见上文登记）。
