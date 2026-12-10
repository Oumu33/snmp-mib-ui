// search.go —— 全局搜索一口（SPEC B14）的库侧投影：设备/主机/组件三组 SQL 子串检索。
// 口径：只查现行名册（软删行 deleted_at 非空不查——与 ListDevicesFull/ListHosts 同口径）；
// 匹配=多字段 LIKE 子串（关键词转义走 logs.go 的 likePattern，%/_ 按字面、禁通配注入）；
// 排序按名称稳定序；每组 LIMIT 由调用方钳制（契约默认 10、上限 50）。OID 组不在本
// 文件——其权威是 MIB 库解析面（verified+enabled 包+预设种子），由 api 层经 mibsvc
// 扫描，见 api/search.go。
package repo

// SearchDeviceHit 设备组命中（搜索投影列：定位+识别字段，不带全列档案）。
type SearchDeviceHit struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	MgmtIP     string `json:"mgmt_ip"`
	Vendor     string `json:"vendor,omitempty"`
	Model      string `json:"model,omitempty"`
	DeviceType string `json:"device_type,omitempty"`
	Site       string `json:"site,omitempty"`
	Status     string `json:"status"`
}

// SearchHostHit 主机组命中。
type SearchHostHit struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	MgmtIP string `json:"mgmt_ip,omitempty"`
	OS     string `json:"os,omitempty"`
	Site   string `json:"site,omitempty"`
	Status string `json:"status"`
}

// SearchComponentHit 组件组命中。
type SearchComponentHit struct {
	ID          int64  `json:"id"`
	Key         string `json:"key"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Category    string `json:"category"`
	Role        string `json:"role,omitempty"`
}

// SearchDevices 设备组：name/mgmt_ip/business_ip/vendor/model/serial_number/sys_descr 子串。
func (d *DB) SearchDevices(q string, limit int) ([]SearchDeviceHit, error) {
	p := likePattern(q)
	rows, err := d.Query(`SELECT id, name, mgmt_ip, COALESCE(vendor,''), COALESCE(model,''),
		COALESCE(device_type,''), COALESCE(site,''), status
		FROM devices
		WHERE deleted_at IS NULL AND (
			name LIKE ? ESCAPE '\' OR mgmt_ip LIKE ? ESCAPE '\' OR COALESCE(business_ip,'') LIKE ? ESCAPE '\'
			OR COALESCE(vendor,'') LIKE ? ESCAPE '\' OR COALESCE(model,'') LIKE ? ESCAPE '\'
			OR COALESCE(serial_number,'') LIKE ? ESCAPE '\' OR COALESCE(sys_descr,'') LIKE ? ESCAPE '\')
		ORDER BY name, id LIMIT ?`, p, p, p, p, p, p, p, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SearchDeviceHit{}
	for rows.Next() {
		var h SearchDeviceHit
		if err := rows.Scan(&h.ID, &h.Name, &h.MgmtIP, &h.Vendor, &h.Model, &h.DeviceType, &h.Site, &h.Status); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SearchHosts 主机组：name/mgmt_ip/os/site 子串。
func (d *DB) SearchHosts(q string, limit int) ([]SearchHostHit, error) {
	p := likePattern(q)
	rows, err := d.Query(`SELECT id, name, COALESCE(mgmt_ip,''), COALESCE(os,''), COALESCE(site,''), status
		FROM hosts
		WHERE deleted_at IS NULL AND (
			name LIKE ? ESCAPE '\' OR COALESCE(mgmt_ip,'') LIKE ? ESCAPE '\'
			OR COALESCE(os,'') LIKE ? ESCAPE '\' OR COALESCE(site,'') LIKE ? ESCAPE '\')
		ORDER BY name, id LIMIT ?`, p, p, p, p, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SearchHostHit{}
	for rows.Next() {
		var h SearchHostHit
		if err := rows.Scan(&h.ID, &h.Name, &h.MgmtIP, &h.OS, &h.Site, &h.Status); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SearchComponents 组件组：key/name/display_name/category/description 子串。
func (d *DB) SearchComponents(q string, limit int) ([]SearchComponentHit, error) {
	p := likePattern(q)
	rows, err := d.Query(`SELECT id, key, name, COALESCE(display_name,''), category, COALESCE(role,'')
		FROM components
		WHERE key LIKE ? ESCAPE '\' OR name LIKE ? ESCAPE '\' OR COALESCE(display_name,'') LIKE ? ESCAPE '\'
			OR category LIKE ? ESCAPE '\' OR COALESCE(description,'') LIKE ? ESCAPE '\'
		ORDER BY key, id LIMIT ?`, p, p, p, p, p, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SearchComponentHit{}
	for rows.Next() {
		var h SearchComponentHit
		if err := rows.Scan(&h.ID, &h.Key, &h.Name, &h.DisplayName, &h.Category, &h.Role); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
