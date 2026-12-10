package repo

import (
	"database/sql"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// panel_builds.go —— 面板构建定义存取（0028）。

func scanPanelBuild(row interface{ Scan(...any) error }) (*model.PanelBuild, error) {
	b := &model.PanelBuild{}
	var lastInst, lastAt sql.NullInt64
	err := row.Scan(&b.ID, &b.Name, &b.UID, &b.DatasourceID, &b.Definition,
		&lastInst, &b.LastGrafanaDSUID, &lastAt, &b.LastError,
		&b.CreatedBy, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if lastInst.Valid {
		b.LastGrafanaInstanceID = &lastInst.Int64
	}
	if lastAt.Valid {
		b.LastDispatchedAt = &lastAt.Int64
	}
	return b, nil
}

const panelBuildCols = `id, name, uid, datasource_id, definition,
	last_grafana_instance_id, last_grafana_ds_uid, last_dispatched_at, last_error,
	created_by, created_at, updated_at`

func (d *DB) ListPanelBuilds() ([]model.PanelBuild, error) {
	rows, err := d.Query(`SELECT ` + panelBuildCols + ` FROM panel_builds ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.PanelBuild{}
	for rows.Next() {
		b, err := scanPanelBuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (d *DB) GetPanelBuild(id int64) (*model.PanelBuild, error) {
	b, err := scanPanelBuild(d.QueryRow(`SELECT `+panelBuildCols+` FROM panel_builds WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return b, err
}

// CreatePanelBuild 先以占位 uid 落行取 id，再回填 mibui-build-<id> 稳定 uid。
func (d *DB) CreatePanelBuild(b *model.PanelBuild) error {
	res, err := d.Exec(`INSERT INTO panel_builds
		(name, uid, datasource_id, definition, created_by, created_at, updated_at)
		VALUES (?, '', ?, ?, ?, ?, ?)`,
		b.Name, b.DatasourceID, b.Definition, b.CreatedBy, b.CreatedAt, b.UpdatedAt)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	b.ID = id
	if b.UID == "" {
		b.UID = fmt.Sprintf("mibui-build-%d", id)
	}
	_, err = d.Exec(`UPDATE panel_builds SET uid = ? WHERE id = ?`, b.UID, id)
	return err
}

func (d *DB) UpdatePanelBuild(b *model.PanelBuild) error {
	_, err := d.Exec(`UPDATE panel_builds SET name = ?, datasource_id = ?, definition = ?, updated_at = ? WHERE id = ?`,
		b.Name, b.DatasourceID, b.Definition, b.UpdatedAt, b.ID)
	return err
}

func (d *DB) DeletePanelBuild(id int64) error {
	_, err := d.Exec(`DELETE FROM panel_builds WHERE id = ?`, id)
	return err
}

func (d *DB) UpdatePanelBuildDispatch(id, grafanaInstanceID int64, dsUID string, at int64, lastErr string) error {
	_, err := d.Exec(`UPDATE panel_builds SET last_grafana_instance_id = ?, last_grafana_ds_uid = ?,
		last_dispatched_at = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		grafanaInstanceID, dsUID, at, lastErr, at, id)
	return err
}
