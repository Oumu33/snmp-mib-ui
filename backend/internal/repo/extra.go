package repo

import (
	"database/sql"

	"mibui-fusion/backend/internal/model"
)

// GetInstanceByID 单实例查询（图节点下钻用）。
func (d *DB) GetInstanceByID(id int64) (*model.ComponentInstance, error) {
	row := d.QueryRow(`SELECT i.id,i.component_id,c.key,i.version_id,i.host_id,COALESCE(h.name,''),
	      COALESCE(i.name,''),COALESCE(i.data_mode,'na'),COALESCE(i.expected_version,''),i.agent_managed,
	      COALESCE(i.unit_name,''),COALESCE(i.container_name,''),COALESCE(i.health_probe,'{}'),i.status,
	      i.created_at,i.updated_at
	      FROM component_instances i
	      JOIN components c ON c.id=i.component_id
	      JOIN hosts h ON h.id=i.host_id
	      WHERE i.id=?`, id)
	var i model.ComponentInstance
	var vid sql.NullInt64
	var probe string
	err := row.Scan(&i.ID, &i.ComponentID, &i.ComponentKey, &vid, &i.HostID, &i.HostName,
		&i.Name, &i.DataMode, &i.ExpectedVersion, &i.AgentManaged,
		&i.UnitName, &i.ContainerName, &probe, &i.Status, &i.CreatedAt, &i.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := decodeInstanceProbe(&i, probe); err != nil {
		return nil, err
	}
	if vid.Valid {
		i.VersionID = &vid.Int64
	}
	return &i, nil
}

// GetDeviceByID 单设备查询（图节点下钻用；WP-03 起为 6.1.1 全列出参）。
func (d *DB) GetDeviceByID(id int64) (*model.Device, error) {
	return d.GetDeviceFull(id)
}

// ConfigTargetsForInstance 实例的受管配置目标（图下钻「关联配置」出参；WP-01 库中通常为空）。
type ConfigTargetLite struct {
	ID            int64  `json:"id"`
	InstanceID    int64  `json:"instance_id"`
	FilePath      string `json:"file_path"`
	Format        string `json:"format"`
	ActiveVersion *int64 `json:"active_version_id"`
	DriftStatus   string `json:"drift_status"`
}

func (d *DB) ConfigTargetsForInstance(instanceID int64) ([]ConfigTargetLite, error) {
	rows, err := d.Query(`SELECT id,instance_id,file_path,format,active_version_id,drift_status
	      FROM config_targets WHERE instance_id=? ORDER BY id`, instanceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConfigTargetLite{}
	for rows.Next() {
		var t ConfigTargetLite
		var av sql.NullInt64
		if err := rows.Scan(&t.ID, &t.InstanceID, &t.FilePath, &t.Format, &av, &t.DriftStatus); err != nil {
			return nil, err
		}
		if av.Valid {
			v := av.Int64
			t.ActiveVersion = &v
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
