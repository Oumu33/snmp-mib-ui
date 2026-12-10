// me4pack.go —— ME4 品牌包第一件·符号集登记（ 编目→ 官方原文验真转正）：
// Dell PowerVault ME4（FC 存储）× FCMGMT-MIB（FC 标准管理 MIB，connUnit 系）核心表逐列编目。
//
// 验真沿革（诚实边界）：
//   - （2026-11-28）：官方 MIB 原文未投喂，按公开文本（Observium 全对象页＋oidref 逐节点
//     SYNTAX 页）编目 33 条，全部 Pending=true（「标准结构推定/待原文校验」）；DELLTRAPS 私有弧
//     只登记框架占位（DellTrapsArc=""，零编造）；不进 mappingsAll()（不动五品牌 40 格矩阵）。
//   - （2026-11-29）：官方原文投喂进树（me4-A03.zip→内部台账）逐弧实算复核：
//     32 条与原文逐弧一致（符号名/OID 全弧/类型/枚举逐条比对）→转正（Pending=false、出处改挂
//     原文文件＋行号）；connUnitVendorId 本版原文无此列（connUnit 表止于 connUnitEventCurrID(28)，
//     SEQUENCE 28 列）→保持 Pending 点名待核（禁猜弧、禁删条装没）。
//     DELLTRAPS-MIB 原文全文在手（3,588B 完整件，有 END）：dell={enterprises 674}、5 条
//     TRAP-TYPE 落编目（PrivateDELLTraps，674.0.1..5，Pending=false）。
//     FCMGMT-MIB 投喂件截断（48,000B/1,293 行，止于 connUnitEventIndex DESCRIPTION 中断句、
//     无 END；投喂管路 48KB 边界截断，与任务书所记 83,238B 不符）——编目 33 条所在各表均在
//     已投喂区段内（逐弧核对不受影响），但标准事件弧 trap 定义段未及：5 条 FCMGMT 标准 trap
//     参考条目维持 Pending（原文依据不足，禁转正）。
//   - （2026-11-29）：FCMGMT-MIB.mib 官方原文全文在手（全文 2,237 行、有 END）——标准
//     事件弧 5 条参考条目逐弧核清翻正（Pending=false；varbinds 逐条照录原文 VARIABLES；出处=
//     FCMGMT-MIB.mib trap 段行 2184-2224，落框架 Note）；connUnitAddedTrap（.0.2）原文无定义
//     （仅注释「no longer used」）——不补位保持缺位；connUnitVendorId 完整原文全文无此符号——
//     维持 Pending（ 定案）。其余 32 条与 DELLTRAPS 5 条不动。
//
// 归一档位纪律（不变）：状态族 EnumMap 只登记归一判断已定值；未收录/未定档位归一 unknown
// （禁涂绿）；connUnitPortStatus 6-8（notparticipating/initializing/bypass）标签原文已核、
// 归一档位判断仍待实机核验后补；实机 walk 终验保留（同华为  口径）。
//
// 出处索引：
//
//	[OFFICIAL]   me4-A03.zip 内 FCMGMT-MIB.mib（投喂件 48,000B/1,293 行，2026-11-29 进树
//	             内部台账）＋DELLTRAPS-MIB.mib（3,588B 完整件）——逐条行号见各条
//	             Source 与报告 内部台账。
//	[OBS-FCMGMT] https://mibs.observium.org/mib/FCMGMT-MIB/    （ 编目出处，历史留痕；
//	             仅 connUnitVendorId 待核条目仍挂公开文本出处）
//	[OIDREF-*]   https://oidref.com/1.3.6.1.3.94.1.6.1.6 等     （同上，历史留痕）
//
// 判型口径（任务书）：status=状态族（状态卡/状态带，不出折线）；trend=趋势（数值可出时序）；
// inventory=清单（资产/标识/索引文本与计数——纳管低频拉取，不进常规轮询出图）。
package mibsem

import (
	"fmt"
	"sort"
	"strings"
)

// Me4Judgement 判型（任务书三型）。
type Me4Judgement string

const (
	Me4JudgementStatus    Me4Judgement = "status"    // 状态（状态卡/状态带）
	Me4JudgementTrend     Me4Judgement = "trend"     // 趋势（数值时序）
	Me4JudgementInventory Me4Judgement = "inventory" // 清单（资产/标识/索引）
)

// FCMGMT-MIB 标准弧（原文实算：fcmgmt={experimental 94}、connSet={fcmgmt 1}——原文行 67/71；
// 逐表 OID 行 172/625/697/842 定版）。
const (
	Me4ArcFCMGMT     = "1.3.6.1.3.94"
	Me4ArcConnSet    = Me4ArcFCMGMT + ".1"   // connSet
	Me4ArcTrap       = Me4ArcFCMGMT + ".0"   // 标准事件弧（参考；DELLTRAPS 私有弧另见 Me4TrapFramework）
	Me4OidUNumber    = Me4ArcConnSet + ".1"  // uNumber（集合内单元数标量）
	Me4TableConnUnit = Me4ArcConnSet + ".6"  // connUnitTable
	Me4TableRevs     = Me4ArcConnSet + ".7"  // connUnitRevsTable（固件/硬件修订号载体）
	Me4TableSensor   = Me4ArcConnSet + ".8"  // connUnitSensorTable
	Me4TablePort     = Me4ArcConnSet + ".10" // connUnitPortTable
)

// DELLTRAPS-MIB 原文定版弧（原文行 25：dell={enterprises 674}；5 条 TRAP-TYPE ENTERPRISE dell
// ::= 1..5——v1 wire enterprise=674、specific=N，SMIv2 通知弧=enterprise.0.specific（RFC 2576
// §3.1），trap 事件弧=674.0）。
const (
	Me4ArcDell      = "1.3.6.1.4.1.674"
	Me4ArcDellTraps = Me4ArcDell + ".0"
)

// Me4VerifyOfficial 转正条目验真标注（Remark 尾注；出处必须落到原文文件＋行号）。
const Me4VerifyOfficial = "官方原文已核（me4-A03.zip→内部台账，" +
	" 2026-11-29 逐弧实算）"

// Me4VerifyState 待核条目诚实边界标注（本件仅 connUnitVendorId：投喂原文无此列）。
const Me4VerifyState = "待原文校验（me4-A03.zip 投喂件 connUnit 表止于 connUnitEventCurrID(28)、" +
	"无 VendorId 列——禁猜弧，待真机 walk 或完整原文核验）"

// Me4Symbol ME4 符号集编目条目（connUnit 系核心表逐列；符号名/OID/语义名中英双轨/单位/判型）。
type Me4Symbol struct {
	Table      string        // 所属表（connUnitTable/connUnitRevsTable/connUnitSensorTable/connUnitPortTable/connSet 标量）
	Symbol     string        // 符号名（MIB 对象名）
	OID        string        // 列/标量 OID（对象级，不带实例索引段）——官方原文定版
	SemanticCN string        // 语义名·中文
	SemanticEN string        // 语义名·英文
	Judgement  Me4Judgement  // 判型：status/trend/inventory
	Syntax     string        // SYNTAX 形态（原文照录）
	Unit       string        // 单位口径（状态族恒 status；清单文本 text；计数 count；枚举清单 enum）
	EnumNote   string        // 枚举原文注记（原文照录；非枚举为空）
	EnumMap    map[int]Level // 状态族归一档位（映射判断在 Remark 留痕；未登记值归 unknown）
	Source     string        // 出处（已核条目=原文文件＋行号；待核条目=公开文本页）
	SourceURL  string        // 出处链接（已核条目=进树原文路径）
	Remark     string        // 注记：索引语义/判断留痕/待实机项/选编口径/old→new 留痕
	Pending    bool          // 验真两态：false=官方原文已核；true=待核（禁无依据翻已核）
}

// 出处常量（头注索引的落码形态）。
const (
	me4SrcOfficial = "官方原文 FCMGMT-MIB.mib（me4-A03.zip 投喂件）"
	me4URLFile     = "内部台账"
	me4SrcObs      = "Observium FCMGMT-MIB（全对象页）" // 历史出处： 编目
	me4URLObs      = "https://mibs.observium.org/mib/FCMGMT-MIB/"
	me4SrcOidref   = "oidref FCMGMT-MIB（节点 SYNTAX 原文）" // 仅余 connUnitVendorId 待核条目引用
)

func me4OIDRefURL(oid string) string { return "https://oidref.com/" + oid }

// me4OfficialSrc 已核条目出处（原文文件＋行号）。
func me4OfficialSrc(lo, hi int) string { return fmt.Sprintf("%s 行%d-%d", me4SrcOfficial, lo, hi) }

// me4Entries 符号集（表主序：connSet 标量→connUnit→Revs→Sensor→Port；列号原文行号实算）。
// 选编口径：任务点名列（状态/型号/序列号/固件；端口状态/速率/类型/WWN；传感器温度/状态）
// ＋索引段＋呈现相关列；obsolete/读写管理类列（connUnitUrl/control/contact/location/event 系等）
// 不编目（注记见各表首条 Remark 与报告选编口径）。
var me4Entries = []Me4Symbol{
	// —— connSet 标量 ——
	{Table: "connSet 标量", Symbol: "uNumber", OID: Me4OidUNumber,
		SemanticCN: "集合内单元数", SemanticEN: "Connectivity Unit Number",
		Judgement: Me4JudgementInventory, Syntax: "INTEGER", Unit: "count",
		Source: me4OfficialSrc(100, 110), SourceURL: me4URLFile,
		Remark: "connSet 集合内 connUnit 总数（ME4 双控靶=2；清单计数，单元数自检锚点）；" +
			"SYNTAX 原文 INTEGER（SMIv1 照录，DEFVAL { 1 }）——旧 Integer32 系 SMIv2 转写，已按原文改正；" + Me4VerifyOfficial},

	// —— connUnitTable（INDEX=connUnitId，原文行 181）——单元（控制器）状态/型号/序列号/资产 ——
	{Table: "connUnitTable", Symbol: "connUnitId", OID: Me4TableConnUnit + ".1.1",
		SemanticCN: "单元 ID（索引）", SemanticEN: "Connectivity Unit ID",
		Judgement: Me4JudgementInventory, Syntax: "OCTET STRING (SIZE(16))", Unit: "text",
		Source: me4OfficialSrc(244, 257), SourceURL: me4URLFile,
		Remark: "INDEX 段（SIZE(16) 原文定版——逐字节展开为实例弧；旧 FcGlobalId 标注系误贴，" +
			"原文 SYNTAX 即 OCTET STRING (SIZE(16))）；单机双控=2 行；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitGlobalId", OID: Me4TableConnUnit + ".1.2",
		SemanticCN: "单元全局标识（WWN）", SemanticEN: "Connectivity Unit Global ID",
		Judgement: Me4JudgementInventory, Syntax: "FcGlobalId(OCTET STRING SIZE(16))", Unit: "text",
		Source: me4OfficialSrc(259, 306), SourceURL: me4URLFile,
		Remark: "单元 WWN（清单；原文：MUST be a WWN 或 16 个零八位组，WWN 不足 16 八位组须尾零扩展）；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitType", OID: Me4TableConnUnit + ".1.3",
		SemanticCN: "单元类型", SemanticEN: "Connectivity Unit Type",
		Judgement: Me4JudgementInventory, Syntax: "FcUnitType(INTEGER)", Unit: "enum",
		EnumNote: "FcUnitType 14 值（原文 TC 行38-64 定版）：unknown(1),other(2),hub(3),switch(4),gateway(5)," +
			"converter(6),hba(7),proxy-agent(8),storage-device(9),host(10),storage-subsystem(11),module(12)," +
			"swdriver(13),storage-access-device(14)",
		Source: me4OfficialSrc(308, 314), SourceURL: me4URLFile,
		Remark: "ME4 归类推定 storage-subsystem(11)（DESCRIPTION: raid, library 等——待实机 walk 回填）；" +
			"旧注 17 值（wdm(15),ups(16),nas(17)）系他版扩展、本版原文止于 14——已按原文改正；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitNumports", OID: Me4TableConnUnit + ".1.4",
		SemanticCN: "端口数", SemanticEN: "Connectivity Unit Port Count",
		Judgement: Me4JudgementInventory, Syntax: "INTEGER", Unit: "count",
		Source: me4OfficialSrc(317, 324), SourceURL: me4URLFile,
		Remark: "对象名拼写照录原文（Numports 小写 p）；ME4 靶推定每控 4 口（实机项，非 MIB 结构项）；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitState", OID: Me4TableConnUnit + ".1.5",
		SemanticCN: "单元状态", SemanticEN: "Connectivity Unit State",
		Judgement: Me4JudgementStatus, Syntax: "INTEGER", Unit: "status",
		EnumNote: "unknown(1),online(2),offline(3)",
		EnumMap:  map[int]Level{1: LevelUnknown, 2: LevelNormal, 3: LevelFault},
		Source:   me4OfficialSrc(326, 336), SourceURL: me4URLFile,
		Remark: "枚举原文定版（与公开文本一致）；归一判断留痕：online→normal、offline→fault" +
			"（离线按故障档呈现；若实机语义为管理性下线可改 absent——待实机核）；" +
			"枚举实机 walk 终验保留；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitStatus", OID: Me4TableConnUnit + ".1.6",
		SemanticCN: "单元健康状态", SemanticEN: "Connectivity Unit Status",
		Judgement: Me4JudgementStatus, Syntax: "INTEGER", Unit: "status",
		EnumNote: "unknown(1),unused(2),ok(3),warning(4),failed(5)",
		EnumMap:  map[int]Level{1: LevelUnknown, 2: LevelAbsent, 3: LevelNormal, 4: LevelWarn, 5: LevelFault},
		Source:   me4OfficialSrc(338, 351), SourceURL: me4URLFile,
		Remark: "枚举原文定版（与公开文本一致；warning 行内注 needs attention）；" +
			"归一判断留痕：unused→absent（部件不在位与故障分列）、ok→normal、warning→warn、failed→fault；" +
			"阵列状态卡主判据（单点轮询口径）；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitProduct", OID: Me4TableConnUnit + ".1.7",
		SemanticCN: "产品型号名", SemanticEN: "Connectivity Unit Product",
		Judgement: Me4JudgementInventory, Syntax: "DisplayString (SIZE (0..79))", Unit: "text",
		Source: me4OfficialSrc(353, 360), SourceURL: me4URLFile,
		Remark: "型号（清单；ME4 命名形态待实机 walk 回填——实机项非 MIB 结构项）；" +
			"SYNTAX 原文 DisplayString (SIZE (0..79))（旧 OCTET STRING 系 SEQUENCE 裸型照录——已按原文改正）；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitSn", OID: Me4TableConnUnit + ".1.8",
		SemanticCN: "单元序列号", SemanticEN: "Connectivity Unit Serial Number",
		Judgement: Me4JudgementInventory, Syntax: "DisplayString (SIZE (0..79))", Unit: "text",
		Source: me4OfficialSrc(362, 368), SourceURL: me4URLFile,
		Remark: "序列号（资产台账；逐控一列）；" +
			"SYNTAX 原文 DisplayString (SIZE (0..79))（同 Product 改正口径）；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitUpTime", OID: Me4TableConnUnit + ".1.9",
		SemanticCN: "单元运行时长", SemanticEN: "Connectivity Unit Up Time",
		Judgement: Me4JudgementTrend, Syntax: "TimeTicks", Unit: "10ms ticks",
		Source: me4OfficialSrc(370, 377), SourceURL: me4URLFile,
		Remark: "原文 'centiseconds since the last unit initialization'——÷100 秒呈现口径原文定版；" +
			"标量卡双控两序列按 connUnitId 拼名；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitNumSensors", OID: Me4TableConnUnit + ".1.14",
		SemanticCN: "传感器数", SemanticEN: "Connectivity Unit Sensor Count",
		Judgement: Me4JudgementInventory, Syntax: "INTEGER", Unit: "count",
		Source: me4OfficialSrc(432, 438), SourceURL: me4URLFile,
		Remark: "与传感器表行数对账锚点（靶数据每控 4）；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitName", OID: Me4TableConnUnit + ".1.20",
		SemanticCN: "单元名称", SemanticEN: "Connectivity Unit Name",
		Judgement: Me4JudgementInventory, Syntax: "DisplayString (SIZE(0..79))", Unit: "text",
		Source: me4OfficialSrc(493, 501), SourceURL: me4URLFile,
		Remark: "可读写命名列（原文 ACCESS read-write——只采集不写）；" +
			"SYNTAX 原文 DisplayString (SIZE(0..79))（同 Product 改正口径）；" + Me4VerifyOfficial},
	{Table: "connUnitTable", Symbol: "connUnitVendorId", OID: Me4TableConnUnit + ".1.31",
		SemanticCN: "厂商标识", SemanticEN: "Connectivity Unit Vendor ID",
		Judgement: Me4JudgementInventory, Syntax: "OCTET STRING", Unit: "text",
		Source: me4SrcOidref + " connUnitVendorId", SourceURL: me4OIDRefURL(Me4TableConnUnit + ".1.31"),
		Remark: "清单（品牌归属旁证；归属核验以企业号段为准——miblib branddict dell=674）；" +
			"本版原文（me4-A03.zip 投喂件）connUnit 表止于 connUnitEventCurrID(28)、SEQUENCE 28 列无 VendorId——" +
			"禁猜弧保留、禁删条装没：OID .1.31 系公开文本他版所载维持原样不动；" + Me4VerifyState, Pending: true},

	// —— connUnitRevsTable（INDEX=connUnitRevsUnitId+connUnitRevsIndex，原文行 633-634）——固件/修订清单 ——
	{Table: "connUnitRevsTable", Symbol: "connUnitRevsUnitId", OID: Me4TableRevs + ".1.1",
		SemanticCN: "修订表单元 ID（索引）", SemanticEN: "Revision Unit ID",
		Judgement: Me4JudgementInventory, Syntax: "OCTET STRING (SIZE(16))", Unit: "text",
		Source: me4OfficialSrc(648, 655), SourceURL: me4URLFile,
		Remark: "INDEX 段一（SIZE(16) 原文定版）；" + Me4VerifyOfficial},
	{Table: "connUnitRevsTable", Symbol: "connUnitRevsIndex", OID: Me4TableRevs + ".1.2",
		SemanticCN: "修订序号（索引）", SemanticEN: "Revision Index",
		Judgement: Me4JudgementInventory, Syntax: "INTEGER (1..2147483647)", Unit: "count",
		Source: me4OfficialSrc(657, 666), SourceURL: me4URLFile,
		Remark: "INDEX 段二；SYNTAX 原文 INTEGER (1..2147483647)（旧 Integer32 系转写——已按原文改正）；" + Me4VerifyOfficial},
	{Table: "connUnitRevsTable", Symbol: "connUnitRevsRevId", OID: Me4TableRevs + ".1.3",
		SemanticCN: "修订号（固件版本载体）", SemanticEN: "Revision ID",
		Judgement: Me4JudgementInventory, Syntax: "DisplayString", Unit: "text",
		Source: me4OfficialSrc(668, 676), SourceURL: me4URLFile,
		Remark: "任务点名「固件」载体：ME4 固件版本号推定落本列（哪条 revs 行是固件/哪条是硬件——" +
			"按 Description 语义待实机 walk 核验——实机项非 MIB 结构项）；" + Me4VerifyOfficial},
	{Table: "connUnitRevsTable", Symbol: "connUnitRevsDescription", OID: Me4TableRevs + ".1.4",
		SemanticCN: "修订描述", SemanticEN: "Revision Description",
		Judgement: Me4JudgementInventory, Syntax: "DisplayString", Unit: "text",
		Source: me4OfficialSrc(678, 685), SourceURL: me4URLFile,
		Remark: "清单（修订类别说明——固件/硬件判读依据）；" + Me4VerifyOfficial},

	// —— connUnitSensorTable（INDEX=connUnitSensorUnitId+connUnitSensorIndex，原文行 706-707）——传感器状态/温度 ——
	{Table: "connUnitSensorTable", Symbol: "connUnitSensorUnitId", OID: Me4TableSensor + ".1.1",
		SemanticCN: "传感器表单元 ID（索引）", SemanticEN: "Sensor Unit ID",
		Judgement: Me4JudgementInventory, Syntax: "OCTET STRING (SIZE(16))", Unit: "text",
		Source: me4OfficialSrc(730, 737), SourceURL: me4URLFile,
		Remark: "INDEX 段一（SIZE(16) 原文定版）；" + Me4VerifyOfficial},
	{Table: "connUnitSensorTable", Symbol: "connUnitSensorIndex", OID: Me4TableSensor + ".1.2",
		SemanticCN: "传感器序号（索引）", SemanticEN: "Sensor Index",
		Judgement: Me4JudgementInventory, Syntax: "INTEGER (1..2147483647)", Unit: "count",
		Source: me4OfficialSrc(739, 748), SourceURL: me4URLFile,
		Remark: "INDEX 段二；SYNTAX 原文 INTEGER (1..2147483647)（同 RevsIndex 改正口径）；" + Me4VerifyOfficial},
	{Table: "connUnitSensorTable", Symbol: "connUnitSensorName", OID: Me4TableSensor + ".1.3",
		SemanticCN: "传感器名称", SemanticEN: "Sensor Name",
		Judgement: Me4JudgementInventory, Syntax: "DisplayString", Unit: "text",
		Source: me4OfficialSrc(750, 757), SourceURL: me4URLFile,
		Remark: "清单（传感器点名——温度传感器判读辅据）；" + Me4VerifyOfficial},
	{Table: "connUnitSensorTable", Symbol: "connUnitSensorStatus", OID: Me4TableSensor + ".1.4",
		SemanticCN: "传感器状态", SemanticEN: "Sensor Status",
		Judgement: Me4JudgementStatus, Syntax: "INTEGER", Unit: "status",
		EnumNote: "unknown(1),other(2),ok(3),warning(4),failed(5)",
		EnumMap:  map[int]Level{1: LevelUnknown, 2: LevelUnknown, 3: LevelNormal, 4: LevelWarn, 5: LevelFault},
		Source:   me4OfficialSrc(759, 771), SourceURL: me4URLFile,
		Remark: "枚举原文定版（与公开文本一致，行内注：ok=the sensor indicates ok 等）；" +
			"归一判断留痕：other→unknown（语义未定禁涂绿）、ok→normal、warning→warn、failed→fault；" +
			"传感器状态卡主判据；" + Me4VerifyOfficial},
	{Table: "connUnitSensorTable", Symbol: "connUnitSensorInfo", OID: Me4TableSensor + ".1.5",
		SemanticCN: "传感器静态信息", SemanticEN: "Sensor Info",
		Judgement: Me4JudgementInventory, Syntax: "DisplayString", Unit: "text",
		Source: me4OfficialSrc(773, 780), SourceURL: me4URLFile,
		Remark: "清单（如序列号类静态文本——原文 'Miscellaneous static info...such as its serial number'）；" + Me4VerifyOfficial},
	{Table: "connUnitSensorTable", Symbol: "connUnitSensorMessage", OID: Me4TableSensor + ".1.6",
		SemanticCN: "传感器消息", SemanticEN: "Sensor Message",
		Judgement: Me4JudgementInventory, Syntax: "DisplayString", Unit: "text",
		Source: me4OfficialSrc(782, 792), SourceURL: me4URLFile,
		Remark: "任务点名「温度」的现实边界：标准表 8 列全为状态/文本——无数值读数列（原文核对）；" +
			"DESCRIPTION 原文含读数示例（'Cover temperature 1503K, above nominal operating range'）——" +
			"ME4 温度读数若提供则候选载体为本列文本，解析规则待实机 walk 核验后定（核验前不登记数值符号、不出数值面板，禁臆造数值列）；" +
			Me4VerifyOfficial},
	{Table: "connUnitSensorTable", Symbol: "connUnitSensorType", OID: Me4TableSensor + ".1.7",
		SemanticCN: "传感器类型", SemanticEN: "Sensor Type",
		Judgement: Me4JudgementInventory, Syntax: "INTEGER", Unit: "enum",
		EnumNote: "unknown(1),other(2),battery(3),fan(4),power-supply(5),transmitter(6),enclosure(7),board(8),receiver(9)",
		Source:   me4OfficialSrc(794, 811), SourceURL: me4URLFile,
		Remark: "枚举原文定版（9 值与公开文本一致）；清单（温度传感器 type 推定 board(8)/enclosure(7)——待实机 walk 回填）；" +
			Me4VerifyOfficial},
	{Table: "connUnitSensorTable", Symbol: "connUnitSensorCharacteristic", OID: Me4TableSensor + ".1.8",
		SemanticCN: "传感器监测特征", SemanticEN: "Sensor Characteristic",
		Judgement: Me4JudgementInventory, Syntax: "INTEGER", Unit: "enum",
		EnumNote: "unknown(1),other(2),temperature(3),pressure(4),emf(5),currentValue(6),airflow(7),frequency(8),power(9)",
		Source:   me4OfficialSrc(813, 830), SourceURL: me4URLFile,
		Remark: "温度传感器判据 characteristic=temperature(3)；原文止于 power(9)——door(10) 变体不存在" +
			"（旧注「部分来源变体」按原文定版消除）；" + Me4VerifyOfficial},

	// —— connUnitPortTable（INDEX=connUnitPortUnitId+connUnitPortIndex，原文行 851-852）——FC 端口状态/速率/类型/WWN ——
	{Table: "connUnitPortTable", Symbol: "connUnitPortUnitId", OID: Me4TablePort + ".1.1",
		SemanticCN: "端口表单元 ID（索引）", SemanticEN: "Port Unit ID",
		Judgement: Me4JudgementInventory, Syntax: "OCTET STRING (SIZE(16))", Unit: "text",
		Source: me4OfficialSrc(897, 904), SourceURL: me4URLFile,
		Remark: "INDEX 段一（SIZE(16) 原文定版）；端口行拼名=单元 ID 摘要+端口序号（两段以 '.' 拼）；" + Me4VerifyOfficial},
	{Table: "connUnitPortTable", Symbol: "connUnitPortIndex", OID: Me4TablePort + ".1.2",
		SemanticCN: "端口序号（索引）", SemanticEN: "Port Index",
		Judgement: Me4JudgementInventory, Syntax: "INTEGER (1..2147483647)", Unit: "count",
		Source: me4OfficialSrc(906, 914), SourceURL: me4URLFile,
		Remark: "INDEX 段二；SYNTAX 原文 INTEGER (1..2147483647)（同 RevsIndex 改正口径）；" +
			"ME4 靶推定每控 1-4；" + Me4VerifyOfficial},
	{Table: "connUnitPortTable", Symbol: "connUnitPortType", OID: Me4TablePort + ".1.3",
		SemanticCN: "端口类型", SemanticEN: "Port Type",
		Judgement: Me4JudgementInventory, Syntax: "INTEGER", Unit: "enum",
		EnumNote: "unknown(1),other(2),not-present(3),hub-port(4),n-port(5),l-port(6),fl-port(7),f-port(8),e-port(9)," +
			"g-port(10),domain-ctl(11),hub-controller(12),scsi(13),escon(14),lan(15),wan(16)",
		Source: me4OfficialSrc(916, 939), SourceURL: me4URLFile,
		Remark: "ME4 FC 口类型推定 n-port(5)（直连/经 fabric 的目标口——待实机 walk 回填）；" +
			"原文 16 值定版——旧 19 值（ac(17),dc(18),ssa(19)）与 6 号 nl-port 变体系他版扩展，已按原文消除；" + Me4VerifyOfficial},
	{Table: "connUnitPortTable", Symbol: "connUnitPortState", OID: Me4TablePort + ".1.6",
		SemanticCN: "端口硬件状态", SemanticEN: "Port State",
		Judgement: Me4JudgementStatus, Syntax: "INTEGER", Unit: "status",
		EnumNote: "unknown(1),online(2),offline(3),bypassed(4)",
		EnumMap:  map[int]Level{1: LevelUnknown, 2: LevelNormal, 3: LevelFault, 4: LevelWarn},
		Source:   me4OfficialSrc(974, 985), SourceURL: me4URLFile,
		Remark: "归一判断留痕：online→normal、offline→fault、bypassed→warn（旁路偏离正常服务档）；" +
			"原文 4 值定版——diagnostics(5) 变体不存在（旧注已按原文消除）；" + Me4VerifyOfficial},
	{Table: "connUnitPortTable", Symbol: "connUnitPortStatus", OID: Me4TablePort + ".1.7",
		SemanticCN: "端口协议状态", SemanticEN: "Port Status",
		Judgement: Me4JudgementStatus, Syntax: "INTEGER", Unit: "status",
		EnumNote: "unknown(1),unused(2),ok(3),warning(4),failure(5),notparticipating(6),initializing(7),bypass(8)",
		EnumMap:  map[int]Level{1: LevelUnknown, 2: LevelAbsent, 3: LevelNormal, 4: LevelWarn, 5: LevelFault},
		Source:   me4OfficialSrc(987, 1004), SourceURL: me4URLFile,
		Remark: "3 号原文定版 ok（旧 ready(3) 系他版变体——已按原文改正，panelgen Enum 名同步）；" +
			"归一判断留痕：unused→absent、ok→normal、warning→warn、failure→fault；" +
			"6-8（notparticipating/initializing/bypass）标签原文已核、归一档位判断待实机核验后补" +
			"（未收录值归 unknown 禁涂绿）；原文无 ols(9)/other(10)（旧注消除）；" +
			"旧注「State 非 online 时 Status 报 unknown」系公开文本他版 DESCRIPTION——本版原文 DESCRIPTION 仅 'An overall protocol status for the port.'；" +
			Me4VerifyOfficial},
	{Table: "connUnitPortTable", Symbol: "connUnitPortWwn", OID: Me4TablePort + ".1.10",
		SemanticCN: "端口 WWN", SemanticEN: "Port WWN",
		Judgement: Me4JudgementInventory, Syntax: "FcNameId(OCTET STRING SIZE(8))", Unit: "text",
		Source: me4OfficialSrc(1043, 1050), SourceURL: me4URLFile,
		Remark: "任务点名 WWN；SYNTAX 原文 FcNameId（TC=OCTET STRING (SIZE(8))，SIZE(8) 原文定版）——" +
			"旧 FcGlobalId(SIZE(16)) 标注系误贴，已按原文改正；清单；" + Me4VerifyOfficial},
	{Table: "connUnitPortTable", Symbol: "connUnitPortFCId", OID: Me4TablePort + ".1.11",
		SemanticCN: "端口 FCID", SemanticEN: "Port FC ID",
		Judgement: Me4JudgementInventory, Syntax: "OCTET STRING (SIZE(3))", Unit: "text",
		Source: me4OfficialSrc(1052, 1065), SourceURL: me4URLFile,
		Remark: "fabric 地址（清单；SIZE(3) 原文定版——FC 24 位地址 Big Endian，原文含回填语义注）；" + Me4VerifyOfficial},
	{Table: "connUnitPortTable", Symbol: "connUnitPortSpeed", OID: Me4TablePort + ".1.15",
		SemanticCN: "端口速率", SemanticEN: "Port Speed",
		Judgement: Me4JudgementTrend, Syntax: "INTEGER", Unit: "kB/s",
		Source: me4OfficialSrc(1093, 1100), SourceURL: me4URLFile,
		Remark: "任务点名速率；单位原文定版：DESCRIPTION 'The speed of the port in kilobytes per second.'" +
			"（kB/s，照录不换算）——旧「kilobits 来源分歧」消除；" + Me4VerifyOfficial},
}

// ME4Symbols 全部编目条目（稳定序副本：表主序＋列号序）。
func ME4Symbols() []Me4Symbol {
	out := make([]Me4Symbol, len(me4Entries))
	copy(out, me4Entries)
	return out
}

// ME4SymbolCount 编目条数（报告口径）。
func ME4SymbolCount() int { return len(me4Entries) }

// ME4LookupSymbol 按符号名查条目。
func ME4LookupSymbol(symbol string) (Me4Symbol, bool) {
	for _, s := range me4Entries {
		if s.Symbol == symbol {
			return s, true
		}
	}
	return Me4Symbol{}, false
}

// NormalizeME4Status ME4 状态族归一：未登记符号/未登记枚举值一律 unknown（禁涂绿）。
func NormalizeME4Status(symbol string, enumVal int) Level {
	s, ok := ME4LookupSymbol(symbol)
	if !ok || s.Judgement != Me4JudgementStatus || s.EnumMap == nil {
		return LevelUnknown
	}
	if lv, ok := s.EnumMap[enumVal]; ok {
		return lv
	}
	return LevelUnknown
}

// Me4TrapRef trap 登记条目（标准事件弧参考与 DELLTRAPS 私有 trap 共用）。
type Me4TrapRef struct {
	Symbol   string // 通知名（原文照录）
	OID      string // 通知 OID（SMIv2 形态）
	Varbinds string // 通知携带对象（原文照录）
	Pending  bool   // true=待原文校验（禁写成已核）；false=原文在手逐条已核
}

// Me4TrapFramework ME4 trap 框架登记（ 占位→ 原文核清）。
type Me4TrapFramework struct {
	Brand               string       // 品牌键（miblib 受控字典 dell）
	DellEnterprise      uint32       // 戴尔企业号段（DELLTRAPS-MIB 原文 dell={enterprises 674} 定版）
	DellTrapsArc        string       // DELLTRAPS-MIB trap 事件弧（原文定版 1.3.6.1.4.1.674.0）
	PrivateDELLTraps    []Me4TrapRef // DELLTRAPS-MIB 私有 trap（原文全文在手，5 条逐条已核）
	StandardFCMGMTTraps []Me4TrapRef // FCMGMT-MIB 标准事件弧参考（原文 trap 段行 2184-2224 全集 5 条；.0.2 原文无定义不补位）
	Note                string
}

var me4TrapFramework = Me4TrapFramework{
	Brand:          "dell",
	DellEnterprise: 674,
	DellTrapsArc:   Me4ArcDellTraps, // 原文定版：dell={enterprises 674}（DELLTRAPS-MIB 行25），trap 事件弧=674.0
	PrivateDELLTraps: []Me4TrapRef{
		{Symbol: "dellEventInfoTrap", OID: Me4ArcDellTraps + ".1",
			Varbinds: "connUnitEventId, connUnitEventType, connUnitEventDescr"},
		{Symbol: "dellEventWarningTrap", OID: Me4ArcDellTraps + ".2",
			Varbinds: "connUnitEventId, connUnitEventType, connUnitEventDescr"},
		{Symbol: "dellEventErrorTrap", OID: Me4ArcDellTraps + ".3",
			Varbinds: "connUnitEventId, connUnitEventType, connUnitEventDescr"},
		{Symbol: "dellEventCriticalTrap", OID: Me4ArcDellTraps + ".4",
			Varbinds: "connUnitEventId, connUnitEventType, connUnitEventDescr"},
		{Symbol: "dellEventResolvedTrap", OID: Me4ArcDellTraps + ".5",
			Varbinds: "connUnitEventId, connUnitEventType, connUnitEventDescr"},
	},
	StandardFCMGMTTraps: []Me4TrapRef{
		// （2026-11-29）翻正：FCMGMT-MIB.mib 完整原文 trap 段行 2184-2224 逐条核清——
		// 弧/varbinds 逐条照录原文（Pending=false；出处=官方原文 FCMGMT-MIB.mib 行2184-2224，
		// 落框架 Note）；connUnitAddedTrap（.0.2）原文无定义（仅注释「no longer used」）——不补位。
		{Symbol: "connUnitStatusChange", OID: Me4ArcTrap + ".1", Varbinds: "connUnitStatus, connUnitState"},
		{Symbol: "connUnitDeletedTrap", OID: Me4ArcTrap + ".3", Varbinds: "connUnitId"},
		{Symbol: "connUnitEventTrap", OID: Me4ArcTrap + ".4",
			Varbinds: "connUnitEventId, connUnitEventType, connUnitEventObject, connUnitEventDescr"},
		{Symbol: "connUnitSensorStatusChange", OID: Me4ArcTrap + ".5", Varbinds: "connUnitSensorStatus"},
		{Symbol: "connUnitPortStatusChange", OID: Me4ArcTrap + ".6",
			Varbinds: "connUnitPortStatus, connUnitPortState"},
	},
	Note: "DELLTRAPS-MIB 原文（2026-11-29 投喂，3,588B 完整件）核清：dell={enterprises 674}（行25），" +
		"5 条 TRAP-TYPE（ENTERPRISE dell ::= 1..5；v1 wire enterprise=674、specific=N，SMIv2 通知弧=674.0.N，" +
		"RFC 2576 §3.1 映射）——varbinds 三件套 connUnitEventId/EventType/EventDescr（FROM FCMGMT-MIB）逐条同，" +
		"PrivateDELLTraps 落编目（Pending=false，行号：Info 30-45/Warning 47-62/Error 64-79/" +
		"Critical 81-96/Resolved 98-113）；" +
		"标准事件弧 5 条参考条目 （2026-11-29）翻正：FCMGMT-MIB.mib 官方原文全文在手（全文 2,237 行、" +
		"有 END），trap 段行 2184-2224 逐条核清——弧/varbinds 逐条照录原文 VARIABLES（Pending=false）；" +
		"出处=官方原文 FCMGMT-MIB.mib 行2184-2224；connUnitAddedTrap（.0.2）原文无定义" +
		"（仅注释「no longer used」）——不补位保持缺位。",
}

// ME4TrapFramework trap 框架登记（稳定序副本）。
func ME4TrapFramework() Me4TrapFramework {
	out := me4TrapFramework
	out.PrivateDELLTraps = append([]Me4TrapRef(nil), me4TrapFramework.PrivateDELLTraps...)
	out.StandardFCMGMTTraps = append([]Me4TrapRef(nil), me4TrapFramework.StandardFCMGMTTraps...)
	return out
}

// me4Validate 编目自检（测试与调用方共用）：符号/OID 唯一、出处齐、判型合法、
// OID 恒在 FCMGMT 标准弧内；验真两态纪律——已核条目（Pending=false）出处必落
// 官方原文文件＋行号且 Remark 带官方原文已核标注；待核条目（Pending=true）Remark 必带
// 待原文校验标注且出处不得挂官方原文（禁无依据翻已核、禁把待核写成已核）。
func me4Validate() error {
	seenSym, seenOID := map[string]bool{}, map[string]bool{}
	for _, s := range me4Entries {
		switch {
		case strings.TrimSpace(s.Symbol) == "" || strings.TrimSpace(s.OID) == "":
			return fmt.Errorf("ME4 符号集存在空符号/OID 条目")
		case seenSym[s.Symbol]:
			return fmt.Errorf("ME4 符号集符号重复：%s", s.Symbol)
		case seenOID[s.OID]:
			return fmt.Errorf("ME4 符号集 OID 重复：%s", s.OID)
		case !strings.HasPrefix(s.OID, Me4ArcFCMGMT+"."):
			return fmt.Errorf("ME4 %s OID 越出 FCMGMT 标准弧：%s（私有弧只许 trap 占位）", s.Symbol, s.OID)
		case s.SemanticCN == "" || s.SemanticEN == "":
			return fmt.Errorf("ME4 %s 缺语义名（中英双轨必填）", s.Symbol)
		case s.Source == "" || s.SourceURL == "":
			return fmt.Errorf("ME4 %s 缺出处", s.Symbol)
		}
		if s.Pending {
			if !strings.Contains(s.Remark, "待原文校验") {
				return fmt.Errorf("ME4 %s Pending=true 缺待原文校验标注（诚实边界）", s.Symbol)
			}
			if strings.Contains(s.Source, "官方原文") {
				return fmt.Errorf("ME4 %s 待核条目出处不得挂官方原文（禁把待核写成已核）", s.Symbol)
			}
		} else {
			if !strings.Contains(s.Source, "官方原文") || !strings.Contains(s.Source, "行") {
				return fmt.Errorf("ME4 %s 已核条目出处必落官方原文文件＋行号", s.Symbol)
			}
			if !strings.Contains(s.Remark, "官方原文已核") {
				return fmt.Errorf("ME4 %s 已核条目缺官方原文已核标注", s.Symbol)
			}
		}
		switch s.Judgement {
		case Me4JudgementStatus:
			if s.Unit != "status" || len(s.EnumMap) == 0 || s.EnumNote == "" {
				return fmt.Errorf("ME4 %s 状态族缺单位/枚举登记", s.Symbol)
			}
		case Me4JudgementTrend:
			if s.Unit == "" || s.Unit == "status" {
				return fmt.Errorf("ME4 %s 趋势条目单位口径缺失", s.Symbol)
			}
		case Me4JudgementInventory:
			switch s.Unit {
			case "text", "count", "enum":
			default:
				return fmt.Errorf("ME4 %s 清单条目单位口径非法：%s", s.Symbol, s.Unit)
			}
		default:
			return fmt.Errorf("ME4 %s 判型非法：%s", s.Symbol, s.Judgement)
		}
		seenSym[s.Symbol], seenOID[s.OID] = true, true
	}
	return nil
}

// ME4Validate 编目自检导出口。
func ME4Validate() error { return me4Validate() }

// ME4SymbolsByTable 按表分组视图（报告编目面用；表序稳定）。
func ME4SymbolsByTable() map[string][]Me4Symbol {
	out := map[string][]Me4Symbol{}
	for _, s := range me4Entries {
		out[s.Table] = append(out[s.Table], s)
	}
	return out
}

// ME4OIDColumns 全部编目列 OID（升序；靶数据对账用——语料里每个 FCMGMT 实例 OID
// 必须能落在这些列 OID 之下）。
func ME4OIDColumns() []string {
	out := make([]string, 0, len(me4Entries))
	for _, s := range me4Entries {
		out = append(out, s.OID)
	}
	sort.Strings(out)
	return out
}
