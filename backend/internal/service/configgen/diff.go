// diff.go —— module 粒度 diff 预览 + expected_sample_delta（8.2 步三对账依据，WP-04 消费）：
// 基准=目标现行版本（active 优先，否则最新）；模块清单比对自 validation_result.artifact.modules。
package configgen

import (
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/repo"
)

// ModuleDiff module 粒度差异（预览出参；不做下发判定——闸四归 WP-04）。
type ModuleDiff struct {
	BaseVersionID     *int64          `json:"base_version_id,omitempty"`
	BaseVersionNo     int64           `json:"base_version_no,omitempty"`
	BaseStatus        string          `json:"base_status,omitempty"`
	AddedModules      []string        `json:"added_modules"`
	RemovedModules    []string        `json:"removed_modules"`
	ChangedModules    []ModuleChange  `json:"changed_modules"`
	StoppedCollection []StoppedObject `json:"stopped_collection,omitempty"` // ③ 将停止采集清单
	StoppedNote       string          `json:"stopped_note,omitempty"`
	AffectedDevices   int             `json:"affected_devices"`
	SampleDelta       map[string]int  `json:"expected_sample_delta"` // 模块→期望样本变化（估算行差）
	LineChanges       []string        `json:"line_changes,omitempty"` // 参数级行变更（-/+ 前缀，截断200行）
}

type ModuleChange struct {
	Module   string   `json:"module"`
	Added    []string `json:"added_oids"`
	Removed  []string `json:"removed_oids"`
	BaseHash string   `json:"base_hash,omitempty"`
	NewHash  string   `json:"new_hash,omitempty"`
}

type StoppedObject struct {
	OID     string `json:"oid"`
	Module  string `json:"module"`
	EstRows int    `json:"est_rows_per_device"`
	Devices int    `json:"affected_devices"`
}

// diffAgainst 与基准版本比 module 清单（基准无版本=全新首次生成）。
func diffAgainst(content string, modules []ModuleMeta, base *repo.ConfigVersionMeta) *ModuleDiff {
	d := &ModuleDiff{SampleDelta: map[string]int{}, AddedModules: []string{}, RemovedModules: []string{}, ChangedModules: []ModuleChange{}}
	if base != nil {
		d.BaseVersionID = &base.ID
		d.BaseVersionNo = base.VersionNo
		d.BaseStatus = base.Status
	}
	newSet := map[string]ModuleMeta{}
	for _, m := range modules {
		newSet[m.Name] = m
	}
	baseSet := map[string]ModuleMeta{}
	if base != nil && len(base.Artifact) > 0 {
		var a artifactMeta
		if json.Unmarshal(base.Artifact, &a) == nil {
			for _, m := range a.Modules {
				baseSet[m.Name] = m
			}
		}
	}
	for name := range newSet {
		if _, ok := baseSet[name]; !ok {
			d.AddedModules = append(d.AddedModules, name)
		}
	}
	for name, bm := range baseSet {
		nm, ok := newSet[name]
		if !ok {
			d.RemovedModules = append(d.RemovedModules, name)
			for _, oid := range bm.OIDs {
				d.StoppedCollection = append(d.StoppedCollection, StoppedObject{OID: oid, Module: name, Devices: 1})
			}
			d.AffectedDevices++
			continue
		}
		baseOID := map[string]bool{}
		for _, o := range bm.OIDs {
			baseOID[o] = true
		}
		newOID := map[string]bool{}
		for _, o := range nm.OIDs {
			newOID[o] = true
		}
		var added, removed []string
		for o := range newOID {
			if !baseOID[o] {
				added = append(added, o)
			}
		}
		for o := range baseOID {
			if !newOID[o] {
				removed = append(removed, o)
				d.StoppedCollection = append(d.StoppedCollection, StoppedObject{OID: o, Module: name, Devices: 1})
			}
		}
		if len(added) > 0 || len(removed) > 0 || bm.Hash != nm.Hash {
			d.ChangedModules = append(d.ChangedModules, ModuleChange{Module: name, Added: added, Removed: removed, BaseHash: bm.Hash, NewHash: nm.Hash})
		}
		// 期望样本变化（估算：表列按设计假设行数、标量按 1——设计假设口径随 6.3.4 标注）
		delta := 0
		if n, ok := newSet[name]; ok {
			delta = estRows(n)
		}
		if b, ok := baseSet[name]; ok {
			delta -= estRows(b)
		}
		d.SampleDelta[name] = delta
	}
	for name := range newSet {
		if _, ok := baseSet[name]; !ok {
			d.SampleDelta[name] = estRows(newSet[name])
		}
	}
	return d
}

// estRows 模块每设备估算样本数（设计假设口径随 6.3.4 标注：标量实例恒 1、表列×假设行数——
// 按本产物实际勾选列数计，非登记表全量；真机纳管后按档案回填真数）。
func estRows(m ModuleMeta) int {
	if _, ok := registry[m.Name]; !ok {
		return 0
	}
	scalars := len(m.GetOids)                 // 本产物纳入的标量数（get 段）
	tableCols := len(m.OIDs) - len(m.GetOids) // 本产物纳入的表列数
	rows := DefaultDeviceRows("switch")       // 设计假设行数（48 口算例）
	return scalars + tableCols*rows/48
}


// lineChanges 参数级行 diff（集合差，-/+ 前缀，截断200行）。
func lineChanges(baseContent, newContent string) []string {
	base := map[string]bool{}
	for _, l := range strings.Split(baseContent, "\n") { base[strings.TrimSpace(l)] = true }
	seen := map[string]bool{}
	var out []string
	for _, l := range strings.Split(newContent, "\n") {
		t := strings.TrimSpace(l)
		if t != "" && !base[t] && !seen[t] { seen[t]=true; out=append(out, "+ "+t) }
	}
	newSet := map[string]bool{}
	for _, l := range strings.Split(newContent, "\n") { newSet[strings.TrimSpace(l)] = true }
	for _, l := range strings.Split(baseContent, "\n") {
		t := strings.TrimSpace(l)
		if t != "" && !newSet[t] && !seen["-"+t] { seen["-"+t]=true; out=append(out, "- "+t) }
	}
	if len(out) > 200 { out = out[:200] }
	return out
}

// DiffBetween 任意两版本的 module diff（下发链用：与现行 active 比，非 latest——闸四差异清单
// 与 diff_summary 落库均以 active 为基准；6.4.4/8.3）。base=active（可为 nil=首次下发）。
func (s *Service) DiffBetween(versionID int64, base *repo.ConfigVersionMeta) (*ModuleDiff, error) {
	v, err := s.DB.GetConfigVersion(versionID)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, fmt.Errorf("版本不存在")
	}
	var vr struct {
		Artifact artifactMeta `json:"artifact"`
	}
	if len(v.ValidationResult) > 0 {
		_ = json.Unmarshal(v.ValidationResult, &vr)
	}
	d := diffAgainst(v.Content, vr.Artifact.Modules, base)
	if base != nil && base.ID == v.ID {
		d.AddedModules, d.RemovedModules, d.ChangedModules = []string{}, []string{}, []ModuleChange{}
		d.StoppedCollection = nil
		d.SampleDelta = map[string]int{}
	}
	return d, nil
}

// VersionArtifactMeta 版本产物元数据（artifact.modules；diffAgainst 的模块清单来源）。
func (s *Service) VersionArtifactMeta(versionID int64) ([]ModuleMeta, error) {
	v, err := s.DB.GetConfigVersion(versionID)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, fmt.Errorf("版本不存在")
	}
	var vr struct {
		Artifact artifactMeta `json:"artifact"`
	}
	if len(v.ValidationResult) > 0 {
		_ = json.Unmarshal(v.ValidationResult, &vr)
	}
	return vr.Artifact.Modules, nil
}

// DiffForVersion 指定版本与 active 的 module diff（GET diff 预览端点用）。
func (s *Service) DiffForVersion(versionID int64) (*ModuleDiff, error) {
	v, err := s.DB.GetConfigVersion(versionID)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, fmt.Errorf("版本不存在")
	}
	t, err := s.DB.GetConfigTarget(v.TargetID)
	if err != nil {
		return nil, err
	}
	// 从版本自身 validation_result.artifact 取模块清单
	var vr struct {
		Artifact artifactMeta `json:"artifact"`
	}
	if len(v.ValidationResult) > 0 {
		_ = json.Unmarshal(v.ValidationResult, &vr)
	}
	base := s.latestVersion(t)
	d := diffAgainst(v.Content, vr.Artifact.Modules, base)
	if base != nil && base.ID != v.ID {
		if bv, berr := s.DB.GetConfigVersion(base.ID); berr == nil && bv != nil {
			d.LineChanges = lineChanges(bv.Content, v.Content)
		}
	}
	if base != nil && base.ID == v.ID {
		d.AddedModules, d.RemovedModules, d.ChangedModules = []string{}, []string{}, []ModuleChange{}
		d.StoppedCollection = nil
		d.SampleDelta = map[string]int{}
	}
	return d, nil
}
