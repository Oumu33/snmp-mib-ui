// metricdict.go —— 指标字典（metric_dictionary，SPEC 3.11/6.2.5）读写：
// V12 字典是可视化与判定的取数前置（无字典条目不许上图），round12 手册 14.1 起同时是告警规则
// 绑定校验的登记层事实源——平台外指标（如手工接入的外部 exporter 指标）唯一合法引用路径=
// 先在此登记来源、后引用（14.1.4：登记流程本身就是出处审查）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"mibui-fusion/backend/internal/model"
)

// MetricDictEntry 字典条目（type 枚举在登记层为 6.2.5 四值：gauge/counter/enum/discrete-count）。
type MetricDictEntry struct {
	ID              int64   `json:"id"`
	MetricKey       string  `json:"metric_key"`
	Name            string  `json:"name"`
	SourceOID       *string `json:"source_oid"`
	Type            string  `json:"type"`
	Unit            string  `json:"unit"`
	WrapBits        *int    `json:"wrap_bits"`
	CollectTier     *string `json:"collect_tier"`
	SourceComponent string  `json:"source_component"`
	Description     *string `json:"description"`
	CreatedAt       int64   `json:"created_at"`
}

const metricDictCols = `id,metric_key,COALESCE(name,''),source_oid,type,unit,wrap_bits,collect_tier,
	COALESCE(source_component,''),description,created_at`

func scanMetricDictEntry(scan func(...any) error) (*MetricDictEntry, error) {
	var e MetricDictEntry
	var oid, tier, descr sql.NullString
	var wrap sql.NullInt64
	if err := scan(&e.ID, &e.MetricKey, &e.Name, &oid, &e.Type, &e.Unit, &wrap, &tier, &e.SourceComponent, &descr, &e.CreatedAt); err != nil {
		return nil, err
	}
	if oid.Valid {
		v := oid.String
		e.SourceOID = &v
	}
	if tier.Valid {
		v := tier.String
		e.CollectTier = &v
	}
	if wrap.Valid {
		v := int(wrap.Int64)
		e.WrapBits = &v
	}
	if descr.Valid {
		v := descr.String
		e.Description = &v
	}
	return &e, nil
}

// ListMetricDictionary 全量字典条目（id 序）。
func (d *DB) ListMetricDictionary() ([]MetricDictEntry, error) {
	rows, err := d.Query(`SELECT ` + metricDictCols + ` FROM metric_dictionary ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MetricDictEntry{}
	for rows.Next() {
		e, err := scanMetricDictEntry(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// GetMetricDictionaryByKey 按指标名取条目（无则 nil，不报错）。
func (d *DB) GetMetricDictionaryByKey(key string) (*MetricDictEntry, error) {
	row := d.QueryRow(`SELECT `+metricDictCols+` FROM metric_dictionary WHERE metric_key=?`, key)
	e, err := scanMetricDictEntry(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return e, err
}

// MetricDictEntryChanged 同键两条目内容是否相异（登记幂等与冲突判定的对账字段集）。
func MetricDictEntryChanged(a, b *MetricDictEntry) bool {
	type sig struct {
		Name, OID, Type, Unit, Tier, Comp, Descr string
		Wrap                                     int
	}
	sigOf := func(e *MetricDictEntry) sig {
		s := sig{Name: e.Name, Type: e.Type, Unit: e.Unit, Comp: e.SourceComponent, Wrap: 0}
		if e.SourceOID != nil {
			s.OID = *e.SourceOID
		}
		if e.CollectTier != nil {
			s.Tier = *e.CollectTier
		}
		if e.Description != nil {
			s.Descr = *e.Description
		}
		if e.WrapBits != nil {
			s.Wrap = *e.WrapBits
		}
		return s
	}
	return sigOf(a) != sigOf(b)
}

// RegisterMetricDictionary 登记字典条目（追加式：同键同内容幂等返回既有 id；同键异内容在服务层
// 拦截后才会走到这里）。同事务审计——字典登记是出处审查动作，谁登记、登记了什么必须留痕。
func (d *DB) RegisterMetricDictionary(e *MetricDictEntry, actor AuditActor) (id int64, created bool, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO metric_dictionary(metric_key,name,source_oid,type,unit,wrap_bits,
			collect_tier,source_component,description,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			e.MetricKey, e.Name, e.SourceOID, e.Type, e.Unit, e.WrapBits, e.CollectTier,
			e.SourceComponent, e.Description, now())
		if err != nil {
			return fmt.Errorf("登记指标字典条目: %w", err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"metric_key": e.MetricKey, "type": e.Type, "unit": e.Unit,
			"source_component": e.SourceComponent, "note": "指标字典登记（出处审查动作——round12 14.1.4：先登记后引用）",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionMetricRegister,
			TargetType: model.AuditTargetMetricDict, TargetID: e.MetricKey, Detail: detail,
		})
	})
	return id, err == nil, err
}
