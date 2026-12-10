// oidtests.go —— OID 点测台账数据层（P0-2，0031）：点测留值/留时间可查，
// 并为选集闸提供「哪些 verified 勾选缺通过记录」的判定（纯数据层，可单测）。
package repo

import (
	"database/sql"
	"strings"
)

// OIDTestRecord 台账行。
type OIDTestRecord struct {
	ID             int64  `json:"id"`
	DeviceID       int64  `json:"device_id"`
	OID            string `json:"oid"`
	Walk           bool   `json:"walk"`
	Classification string `json:"classification"`
	ValueSample    string `json:"value_sample"`
	ValueCount     int    `json:"value_count"`
	DurationMs     int64  `json:"duration_ms"`
	TestedBy       string `json:"tested_by"`
	TestedAt       int64  `json:"tested_at"`
}

// RecordOIDTest 落一笔点测台账。
func (d *DB) RecordOIDTest(r *OIDTestRecord) error {
	walk := 0
	if r.Walk {
		walk = 1
	}
	return d.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO oid_test_records(device_id,oid,walk,classification,value_sample,value_count,duration_ms,tested_by,tested_at)
			VALUES(?,?,?,?,?,?,?,?,?)`,
			r.DeviceID, r.OID, walk, r.Classification, r.ValueSample, r.ValueCount, r.DurationMs, r.TestedBy, now())
		return err
	})
}

// LatestOIDTest 取 (设备, OID) 最近一笔台账（无则 nil）。
func (d *DB) LatestOIDTest(deviceID int64, oid string) (*OIDTestRecord, error) {
	row := d.QueryRow(`SELECT id,device_id,oid,walk,classification,value_sample,value_count,duration_ms,tested_by,tested_at
		FROM oid_test_records WHERE device_id=? AND oid=? ORDER BY tested_at DESC, id DESC LIMIT 1`, deviceID, oid)
	r := &OIDTestRecord{}
	var walk int
	err := row.Scan(&r.ID, &r.DeviceID, &r.OID, &walk, &r.Classification, &r.ValueSample, &r.ValueCount, &r.DurationMs, &r.TestedBy, &r.TestedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Walk = walk == 1
	return r, nil
}

// OIDTestPassed 台账通过口径：最近一笔分类 ok 且确有出值。
func OIDTestPassed(r *OIDTestRecord) bool {
	return r != nil && r.Classification == "ok" && r.ValueCount > 0
}

// MissingOIDTests 返回入参 OID 里缺通过记录的那些（保序、去重）——选集闸用。
// 标量 OID 的点测台账记的是实例形（基 OID + ".0"，SNMP 标量 GET 的正确形，
// 向导实测即如此落账），而选择集行用目录原形——两形同指一个标量，任一形的
// 最近一笔通过即算通过（2026-12-04 口径分裂修复：此前逐字对原形查账，标量
// 永远查不到自己刚测过的台账、verified 闸误杀）。
func (d *DB) MissingOIDTests(deviceID int64, oids []string) ([]string, error) {
	seen := map[string]bool{}
	var missing []string
	for _, oid := range oids {
		oid = strings.TrimPrefix(strings.TrimSpace(oid), ".")
		if oid == "" || seen[oid] {
			continue
		}
		seen[oid] = true
		rec, err := d.LatestOIDTest(deviceID, oid)
		if err != nil {
			return nil, err
		}
		if OIDTestPassed(rec) {
			continue
		}
		instRec, err := d.LatestOIDTest(deviceID, oid+".0")
		if err != nil {
			return nil, err
		}
		if !OIDTestPassed(instRec) {
			missing = append(missing, oid)
		}
	}
	return missing, nil
}

// ListOIDTestRecords 某设备台账全量（按时刻倒序，上限 2000）。
func (d *DB) ListOIDTestRecords(deviceID int64) ([]*OIDTestRecord, error) {
	rows, err := d.Query(`SELECT id,device_id,oid,walk,classification,value_sample,value_count,duration_ms,tested_by,tested_at
		FROM oid_test_records WHERE device_id=? ORDER BY tested_at DESC, id DESC LIMIT 2000`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*OIDTestRecord
	for rows.Next() {
		r := &OIDTestRecord{}
		var walk int
		if err := rows.Scan(&r.ID, &r.DeviceID, &r.OID, &walk, &r.Classification, &r.ValueSample, &r.ValueCount, &r.DurationMs, &r.TestedBy, &r.TestedAt); err != nil {
			return nil, err
		}
		r.Walk = walk == 1
		out = append(out, r)
	}
	return out, rows.Err()
}
