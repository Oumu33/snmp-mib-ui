// plan_narrow_test.go —— 模块集收窄（勾选可清空默认集、仅下发勾选模块）单测
// （G-B2-1/P4 修复，2026-11-06；依据 expert-review-20261106.md §6 P4）：
//  1. 无勾选行 → 全默认集（存量语义零变化，回归锁）；
//  2. 勾选行仅 system_poll → 模块集收窄为 {system_poll}（默认集其余模块清空——snmpd-only
//     设备借此避开 entPhySensor 首行抽点必拦的 entity_health），模块内 SelectedOID=勾选 OID；
//  3. 勾选行全部 enabled=0（有行无勾选）→ empty_selection 拒绝（禁零模块计划）；
//  4. system_poll 勾选 + if_mib 全停用 → 仅 system_poll（停用行触发收窄且该模块被清）；
//  5. Generate 端到端：收窄/默认两形态产物 devices[].selection_mode、modules、
//     asset_modules 逐项对照——产物事实源供下发闸按勾选集抽点直读。
//
// 全部临时库，零真实网络/零真实设备。
package configgen

import (
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strconv"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func narrowDB(t *testing.T) (*repo.DB, *Service) {
	t.Helper()
	db := goldenDB(t)
	ts := strconv.FormatInt(1735488000, 10)
	for _, q := range []string{
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(1,'narrow-v2c','snmp_v2c',x'00414243','gr●●●●n(len=7)','active',` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'snmpd-only-01','127.0.0.1','v2c',1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子设备/凭据: %v\nSQL: %s", err, q)
		}
	}
	return db, New(db, model.BaselineExporterVersion, nil)
}

func narrowDevice(t *testing.T, db *repo.DB) *model.Device {
	t.Helper()
	dev, err := db.GetDeviceFull(1)
	if err != nil || dev == nil {
		t.Fatalf("读设备: %v", err)
	}
	return dev
}

func narrowPlan(t *testing.T, db *repo.DB, svc *Service, dev *model.Device) *DevicePlan {
	t.Helper()
	cred, err := db.GetCredentialFullByID(1)
	if err != nil || cred == nil {
		t.Fatalf("读凭据: %v", err)
	}
	dp, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err != nil {
		t.Fatalf("planForDevice: %v", err)
	}
	return dp
}

func planModuleNames(dp *DevicePlan) []string {
	out := []string{}
	for _, mp := range dp.Modules {
		out = append(out, mp.Name)
	}
	return out
}

// TestPlanNoSelectionsKeepsDefaultSet 无勾选行=未作选择 → 全默认集（存量语义零变化）。
func TestPlanNoSelectionsKeepsDefaultSet(t *testing.T) {
	db, svc := narrowDB(t)
	dev := narrowDevice(t, db)
	dp := narrowPlan(t, db, svc, dev)
	got := planModuleNames(dp)
	want := DefaultSetModules(dev.DeviceType)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("无勾选行应保持全默认集（回归锁）：got=%v want=%v", got, want)
	}
	if dp.SelectionNarrowed {
		t.Fatalf("无勾选行 SelectionNarrowed 应为 false（默认集口径）")
	}
}

// TestPlanNarrowingClearsDefaultSet 勾选 system_poll → 默认集其余模块清空，模块内仅勾选 OID。
func TestPlanNarrowingClearsDefaultSet(t *testing.T) {
	db, svc := narrowDB(t)
	def := registry["system_poll"]
	sc := def.Scalars[0]
	src, verified := sc.Source, model.OIDVerifyVerified
	ref := sc.SourceRef
	if _, err := db.ReplaceOIDSelections(1, "system_poll", []repo.OIDSelectionInput{
		{OID: sc.OID, OIDName: &sc.Name, Enabled: intPtr(1), Source: &src, SourceRef: &ref, VerifyStatus: &verified},
	}, repo.AuditActor{Name: "narrow-test"}); err != nil {
		t.Fatalf("写勾选: %v", err)
	}
	dev := narrowDevice(t, db)
	dp := narrowPlan(t, db, svc, dev)
	got := planModuleNames(dp)
	if len(got) != 1 || got[0] != "system_poll" {
		t.Fatalf("勾选收窄应仅保留勾选模块（默认集 entity_health/if_mib/entity_assets/system_assets 全清空）: got=%v", got)
	}
	if !dp.SelectionNarrowed {
		t.Fatalf("勾选模式 SelectionNarrowed 应为 true")
	}
	mp := dp.Modules[0]
	if !mp.HasSelection || !mp.SelectedOID[sc.OID] {
		t.Fatalf("勾选 OID 应纳入生成集（HasSelection/SelectedOID）")
	}
	for _, rest := range def.Scalars[1:] {
		if mp.SelectedOID[rest.OID] {
			t.Fatalf("未勾选标量 %s 不应进生成集（勾选优先于默认集）", rest.OID)
		}
	}
}

// TestPlanEmptySelectionRejected 全部停用（有行无 enabled 勾选）→ empty_selection 拒绝。
func TestPlanEmptySelectionRejected(t *testing.T) {
	db, svc := narrowDB(t)
	def := registry["system_poll"]
	sc := def.Scalars[0]
	src, disabled := sc.Source, 0
	ref := sc.SourceRef
	if _, err := db.ReplaceOIDSelections(1, "system_poll", []repo.OIDSelectionInput{
		{OID: sc.OID, OIDName: &sc.Name, Enabled: &disabled, Source: &src, SourceRef: &ref},
	}, repo.AuditActor{Name: "narrow-test"}); err != nil {
		t.Fatalf("写停用勾选行: %v", err)
	}
	dev := narrowDevice(t, db)
	cred, err := db.GetCredentialFullByID(1)
	if err != nil || cred == nil {
		t.Fatalf("读凭据: %v", err)
	}
	_, err = svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err == nil {
		t.Fatalf("勾选集为空（有行无勾选）必须拒绝生成——禁零模块计划")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "empty_selection" {
		t.Fatalf("错误类型不符（应 empty_selection）: %v", err)
	}
}

// TestPlanDisabledModuleDropped system_poll 勾选 + if_mib 全停用 → 仅 system_poll
// （停用行使设备进入勾选模式，且 if_mib 因无 enabled 勾选被清出模块集）。
func TestPlanDisabledModuleDropped(t *testing.T) {
	db, svc := narrowDB(t)
	def := registry["system_poll"]
	sc := def.Scalars[0]
	src, ref, verified := sc.Source, sc.SourceRef, model.OIDVerifyVerified
	if _, err := db.ReplaceOIDSelections(1, "system_poll", []repo.OIDSelectionInput{
		{OID: sc.OID, OIDName: &sc.Name, Enabled: intPtr(1), Source: &src, SourceRef: &ref, VerifyStatus: &verified},
	}, repo.AuditActor{Name: "narrow-test"}); err != nil {
		t.Fatalf("写勾选: %v", err)
	}
	ifMib := registry["if_mib"] // 纯表模块（无 Scalars）——停用行取表列
	disabled := 0
	rows := []repo.OIDSelectionInput{}
	if len(ifMib.Scalars) > 0 {
		sc := ifMib.Scalars[0]
		s, r := sc.Source, sc.SourceRef
		rows = append(rows, repo.OIDSelectionInput{OID: sc.OID, Enabled: &disabled, Source: &s, SourceRef: &r})
	}
	if len(ifMib.Tables) > 0 {
		c := ifMib.Tables[0].Columns[0]
		cSrc, cRef := ifMib.Tables[0].Source, ifMib.Tables[0].SourceRef
		rows = append(rows, repo.OIDSelectionInput{OID: c.OID, Enabled: &disabled, Source: &cSrc, SourceRef: &cRef})
	}
	if _, err := db.ReplaceOIDSelections(1, "if_mib", rows, repo.AuditActor{Name: "narrow-test"}); err != nil {
		t.Fatalf("写 if_mib 停用行: %v", err)
	}
	dev := narrowDevice(t, db)
	dp := narrowPlan(t, db, svc, dev)
	got := planModuleNames(dp)
	if len(got) != 1 || got[0] != "system_poll" {
		t.Fatalf("if_mib 全停用应被清出模块集（仅保留 system_poll）: got=%v", got)
	}
}

// TestGenerateNarrowedArtifactMeta Generate 端到端：收窄设备产物 modules/devices[].modules/
// selection_mode/asset_modules 逐项落对——产物事实源供下发闸按勾选集抽点直读。
func TestGenerateNarrowedArtifactMeta(t *testing.T) {
	db, svc := narrowDB(t)
	def := registry["system_poll"]
	sc := def.Scalars[0]
	src, ref, verified := sc.Source, sc.SourceRef, model.OIDVerifyVerified
	if _, err := db.ReplaceOIDSelections(1, "system_poll", []repo.OIDSelectionInput{
		{OID: sc.OID, OIDName: &sc.Name, Enabled: intPtr(1), Source: &src, SourceRef: &ref, VerifyStatus: &verified},
	}, repo.AuditActor{Name: "narrow-test"}); err != nil {
		t.Fatalf("写勾选: %v", err)
	}
	verID := seedLockedVersion(t, db, 1, model.BaselineExporterVersion)
	instID := int64(1)
	res, err := svc.Generate(&Request{Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{1},
		TargetInstanceID: &instID, VersionID: &verID}, repo.AuditActor{Name: "narrow-test"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	var vr struct {
		Artifact struct {
			Modules []struct {
				Name        string `json:"name"`
				IntervalSec int    `json:"interval_sec"`
			} `json:"modules"`
			Devices []struct {
				Modules       []string `json:"modules"`
				AssetModules  []string `json:"asset_modules"`
				SelectionMode string   `json:"selection_mode"`
			} `json:"devices"`
		} `json:"artifact"`
	}
	if err := json.Unmarshal(res.Artifact, &vr); err != nil {
		t.Fatalf("解析产物元数据: %v\n%s", err, res.Artifact)
	}
	if len(vr.Artifact.Modules) != 1 || vr.Artifact.Modules[0].Name != "system_poll" {
		t.Fatalf("收窄产物 modules 应仅 system_poll: %v", vr.Artifact.Modules)
	}
	if len(vr.Artifact.Devices) != 1 {
		t.Fatalf("产物 devices 应 1 行: %d", len(vr.Artifact.Devices))
	}
	dm := vr.Artifact.Devices[0]
	if !reflect.DeepEqual(dm.Modules, []string{"system_poll"}) {
		t.Fatalf("devices[0].modules 应=[system_poll]: %v", dm.Modules)
	}
	if dm.SelectionMode != "checked" {
		t.Fatalf("devices[0].selection_mode 应=checked: %q", dm.SelectionMode)
	}
	if len(dm.AssetModules) != 0 {
		t.Fatalf("收窄设备未勾 asset 模块，asset_modules 应空: %v", dm.AssetModules)
	}
}

// TestGenerateDefaultArtifactMeta 对照腿：无勾选设备产物=默认集全量（5 模块；轮询 3+asset 2），
// selection_mode=default——收窄与默认两形态产物事实源逐项可辨。
func TestGenerateDefaultArtifactMeta(t *testing.T) {
	db, svc := narrowDB(t)
	verID := seedLockedVersion(t, db, 1, model.BaselineExporterVersion)
	instID := int64(1)
	res, err := svc.Generate(&Request{Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{1},
		TargetInstanceID: &instID, VersionID: &verID}, repo.AuditActor{Name: "narrow-test"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	var vr struct {
		Artifact struct {
			Modules []struct {
				Name string `json:"name"`
			} `json:"modules"`
			Devices []struct {
				Modules       []string `json:"modules"`
				AssetModules  []string `json:"asset_modules"`
				SelectionMode string   `json:"selection_mode"`
			} `json:"devices"`
		} `json:"artifact"`
	}
	if err := json.Unmarshal(res.Artifact, &vr); err != nil {
		t.Fatalf("解析产物元数据: %v\n%s", err, res.Artifact)
	}
	if len(vr.Artifact.Modules) != 5 {
		t.Fatalf("默认集产物应 5 模块: %d", len(vr.Artifact.Modules))
	}
	dm := vr.Artifact.Devices[0]
	if dm.SelectionMode != "default" {
		t.Fatalf("devices[0].selection_mode 应=default: %q", dm.SelectionMode)
	}
	if !reflect.DeepEqual(dm.Modules, []string{"entity_health", "if_mib", "system_poll"}) {
		t.Fatalf("默认集轮询模块应=entity_health/if_mib/system_poll: %v", dm.Modules)
	}
	if !reflect.DeepEqual(dm.AssetModules, []string{"entity_assets", "system_assets"}) {
		t.Fatalf("默认集 asset 模块应=entity_assets/system_assets: %v", dm.AssetModules)
	}
}
