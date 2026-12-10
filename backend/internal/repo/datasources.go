package repo

import (
	"database/sql"

	"mibui-fusion/backend/internal/model"
)

// datasources.go —— 数据源实体落库（0027）。platform 行由同步器维护
// （UpsertPlatformDatasource/DeletePlatformDatasource），manual 行走 CRUD。

const datasourceCols = `id,name,kind,base_url,write_url,auth_type,credential_id,note,
	origin,instance_id,status,last_probe_at,last_error,created_at,updated_at`

func scanDatasource(row interface{ Scan(...any) error }) (*model.Datasource, error) {
	var ds model.Datasource
	var cred, inst sql.NullInt64
	if err := row.Scan(&ds.ID, &ds.Name, &ds.Kind, &ds.BaseURL, &ds.WriteURL, &ds.AuthType,
		&cred, &ds.Note, &ds.Origin, &inst, &ds.Status, &ds.LastProbeAt, &ds.LastError,
		&ds.CreatedAt, &ds.UpdatedAt); err != nil {
		return nil, err
	}
	if cred.Valid {
		ds.CredentialID = &cred.Int64
	}
	if inst.Valid {
		ds.InstanceID = &inst.Int64
	}
	return &ds, nil
}

func (d *DB) ListDatasources() ([]model.Datasource, error) {
	rows, err := d.Query(`SELECT ` + datasourceCols + ` FROM datasources ORDER BY origin DESC, kind, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Datasource{}
	for rows.Next() {
		ds, err := scanDatasource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ds)
	}
	return out, rows.Err()
}

func (d *DB) GetDatasource(id int64) (*model.Datasource, error) {
	row := d.QueryRow(`SELECT `+datasourceCols+` FROM datasources WHERE id=?`, id)
	ds, err := scanDatasource(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return ds, err
}

func (d *DB) GetDatasourceByName(name string) (*model.Datasource, error) {
	row := d.QueryRow(`SELECT `+datasourceCols+` FROM datasources WHERE name=?`, name)
	ds, err := scanDatasource(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return ds, err
}

func (d *DB) GetDatasourceByInstance(instanceID int64) (*model.Datasource, error) {
	row := d.QueryRow(`SELECT `+datasourceCols+` FROM datasources WHERE instance_id=?`, instanceID)
	ds, err := scanDatasource(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return ds, err
}

func (d *DB) CreateDatasource(ds *model.Datasource) error {
	res, err := d.Exec(`INSERT INTO datasources
		(name,kind,base_url,write_url,auth_type,credential_id,note,origin,instance_id,
		 status,last_probe_at,last_error,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		ds.Name, ds.Kind, ds.BaseURL, ds.WriteURL, ds.AuthType, ds.CredentialID, ds.Note,
		ds.Origin, ds.InstanceID, ds.Status, ds.LastProbeAt, ds.LastError, ds.CreatedAt, ds.UpdatedAt)
	if err != nil {
		return err
	}
	ds.ID, _ = res.LastInsertId()
	return nil
}

// UpdateDatasource 更新可编辑字段（manual 行全部；platform 行只许 note——调用方把关）。
func (d *DB) UpdateDatasource(ds *model.Datasource) error {
	_, err := d.Exec(`UPDATE datasources SET name=?,kind=?,base_url=?,write_url=?,
		auth_type=?,credential_id=?,note=?,updated_at=? WHERE id=?`,
		ds.Name, ds.Kind, ds.BaseURL, ds.WriteURL, ds.AuthType, ds.CredentialID,
		ds.Note, ds.UpdatedAt, ds.ID)
	return err
}

// UpdateDatasourceProbe 探活结果回写（状态只许从这里变）。
func (d *DB) UpdateDatasourceProbe(id int64, status string, lastError string, at int64) error {
	_, err := d.Exec(`UPDATE datasources SET status=?,last_error=?,last_probe_at=?,updated_at=? WHERE id=?`,
		status, lastError, at, at, id)
	return err
}

func (d *DB) DeleteDatasource(id int64) error {
	_, err := d.Exec(`DELETE FROM datasources WHERE id=?`, id)
	return err
}

// UpsertPlatformDatasource 同步器：按 instance_id 幂等登记/刷新平台数据源。
// 名称/地址随实例现状更新；status/last_probe 不动（探活面维护）。
func (d *DB) UpsertPlatformDatasource(ds *model.Datasource) error {
	existing, err := d.GetDatasourceByInstance(*ds.InstanceID)
	if err != nil {
		return err
	}
	if existing == nil {
		return d.CreateDatasource(ds)
	}
	// ：仅当同步行带凭据（集群组 vmauth 自动挂只读凭据）时才写 auth 两列，
	// 其余情形不触碰——人工在数据源上改挂的凭据不许被周期同步冲掉。
	if ds.CredentialID != nil {
		_, err = d.Exec(`UPDATE datasources SET name=?,kind=?,base_url=?,write_url=?,auth_type=?,credential_id=?,updated_at=? WHERE id=?`,
			ds.Name, ds.Kind, ds.BaseURL, ds.WriteURL, ds.AuthType, *ds.CredentialID, ds.UpdatedAt, existing.ID)
	} else {
		_, err = d.Exec(`UPDATE datasources SET name=?,kind=?,base_url=?,write_url=?,updated_at=? WHERE id=?`,
			ds.Name, ds.Kind, ds.BaseURL, ds.WriteURL, ds.UpdatedAt, existing.ID)
	}
	if err != nil {
		return err
	}
	ds.ID = existing.ID
	return nil
}

// DeletePlatformDatasourceForInstance 实例消失时摘除其平台数据源行。
func (d *DB) DeletePlatformDatasourceForInstance(instanceID int64) error {
	_, err := d.Exec(`DELETE FROM datasources WHERE origin='platform' AND instance_id=?`, instanceID)
	return err
}

// ListLinksForDatasource 指向某数据源的关联（删除数据源前的占用检查）。
func (d *DB) ListLinksForDatasource(datasourceID int64) ([]model.ComponentLink, error) {
	rows, err := d.Query(`SELECT `+linkCols+` FROM component_links WHERE target_datasource_id=? ORDER BY id`, datasourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ComponentLink{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}
