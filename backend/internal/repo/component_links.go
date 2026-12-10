package repo

import (
	"database/sql"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// component_links.go —— 组件一键关联落库（0024）。一组关联以
// (source_host_id, source_component_key, field_id) 为集合整体替换：
// 勾选即全量提交该字段的对端集合，解绑=集合删一项后重提交/单删。

const linkCols = `id,source_host_id,source_component_key,source_instance_id,field_id,
	target_instance_id,target_host_id,target_component_key,target_endpoint,rendered_url,
	prior_value,created_at,updated_at,target_kind,target_datasource_id,credential_id`

func scanLink(row interface{ Scan(...any) error }) (*model.ComponentLink, error) {
	var l model.ComponentLink
	var srcInst, tgtDS, cred sql.NullInt64
	if err := row.Scan(&l.ID, &l.SourceHostID, &l.SourceComponentKey, &srcInst, &l.FieldID,
		&l.TargetInstanceID, &l.TargetHostID, &l.TargetComponentKey, &l.TargetEndpoint,
		&l.RenderedURL, &l.PriorValue, &l.CreatedAt, &l.UpdatedAt, &l.TargetKind, &tgtDS, &cred); err != nil {
		return nil, err
	}
	if srcInst.Valid {
		l.SourceInstanceID = &srcInst.Int64
	}
	if tgtDS.Valid {
		l.TargetDatasourceID = &tgtDS.Int64
	}
	if cred.Valid {
		l.CredentialID = &cred.Int64
	}
	if l.TargetKind == "" {
		l.TargetKind = "instance"
	}
	return &l, nil
}

// ListLinksForSource 某台主机上某组件的全部关联（面板展示/过期判定用）。
func (d *DB) ListLinksForSource(sourceHostID int64, sourceKey string) ([]model.ComponentLink, error) {
	rows, err := d.Query(`SELECT `+linkCols+` FROM component_links
		WHERE source_host_id=? AND source_component_key=? ORDER BY field_id, id`, sourceHostID, sourceKey)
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

// ListLinksForField 某字段当前的关联集合（重组配置值/解绑回写用）。
func (d *DB) ListLinksForField(sourceHostID int64, sourceKey, fieldID string) ([]model.ComponentLink, error) {
	rows, err := d.Query(`SELECT `+linkCols+` FROM component_links
		WHERE source_host_id=? AND source_component_key=? AND field_id=? ORDER BY id`, sourceHostID, sourceKey, fieldID)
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

func (d *DB) GetLink(id int64) (*model.ComponentLink, error) {
	l, err := scanLink(d.QueryRow(`SELECT `+linkCols+` FROM component_links WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return l, err
}

// ReplaceLinksForField 整体替换一个字段的关联集合（空集合=全部解绑，删行）。
func (d *DB) ReplaceLinksForField(sourceHostID int64, sourceKey, fieldID string, links []model.ComponentLink) error {
	return d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM component_links
			WHERE source_host_id=? AND source_component_key=? AND field_id=?`, sourceHostID, sourceKey, fieldID); err != nil {
			return err
		}
		now := now()
		for _, l := range links {
			var srcInst any
			if l.SourceInstanceID != nil {
				srcInst = *l.SourceInstanceID
			}
			kind := l.TargetKind
			if kind == "" {
				kind = "instance"
			}
			var tgtDS, linkCred any
			if l.TargetDatasourceID != nil {
				tgtDS = *l.TargetDatasourceID
			}
			if l.CredentialID != nil {
				linkCred = *l.CredentialID
			}
			if _, err := tx.Exec(`INSERT INTO component_links(source_host_id,source_component_key,source_instance_id,
				field_id,target_instance_id,target_host_id,target_component_key,target_endpoint,rendered_url,
				prior_value,created_at,updated_at,target_kind,target_datasource_id,credential_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				sourceHostID, sourceKey, srcInst, fieldID, l.TargetInstanceID, l.TargetHostID,
				l.TargetComponentKey, l.TargetEndpoint, l.RenderedURL, l.PriorValue, now, now, kind, tgtDS, linkCred); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) DeleteLink(id int64) error {
	return d.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM component_links WHERE id=?`, id)
		return err
	})
}

// InstanceByHostKey 主机+组件键 → 实例行（同主机同组件多实例时取最新一行）。
func (d *DB) InstanceByHostKey(hostID int64, key string) (*model.ComponentInstance, error) {
	row := d.QueryRow(`SELECT i.id FROM component_instances i
		JOIN components c ON c.id=i.component_id
		WHERE i.host_id=? AND c.key=? ORDER BY i.id DESC LIMIT 1`, hostID, key)
	var id int64
	if err := row.Scan(&id); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return d.GetInstanceByID(id)
}

// ---- 链路图关联边（origin=association；节点 ref 与图投影同构 component_instance:<id>）----

func ensureInstanceNode(tx *sql.Tx, inst *model.ComponentInstance) (int64, error) {
	ref := "component_instance:" + itoa64(inst.ID)
	now := now()
	if _, err := tx.Exec(`INSERT INTO graph_nodes(kind,ref_id,label,layer,host_id,created_at,updated_at)
	    VALUES(?,?,?,?,?,?,?) ON CONFLICT(kind,ref_id) DO NOTHING`,
		"component_instance", ref, inst.ComponentKey, layerOfComponent(inst.ComponentKey), inst.HostID, now, now); err != nil {
		return 0, err
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM graph_nodes WHERE kind=? AND ref_id=?`, "component_instance", ref).Scan(&id)
	return id, err
}

// UpsertAssociationEdge 关联边幂等写入（src/dst/relation/origin 四元组查后插）。
func (d *DB) UpsertAssociationEdge(srcInstanceID, dstInstanceID int64, relation string) error {
	src, err := d.GetInstanceByID(srcInstanceID)
	if err != nil || src == nil {
		return err
	}
	dst, err := d.GetInstanceByID(dstInstanceID)
	if err != nil || dst == nil {
		return err
	}
	return d.Write(func(tx *sql.Tx) error {
		srcNode, err := ensureInstanceNode(tx, src)
		if err != nil {
			return err
		}
		dstNode, err := ensureInstanceNode(tx, dst)
		if err != nil {
			return err
		}
		var existing int64
		if err := tx.QueryRow(`SELECT id FROM graph_edges
			WHERE src_node_id=? AND dst_node_id=? AND relation=? AND origin=?`,
			srcNode, dstNode, relation, model.EdgeOriginAssociation).Scan(&existing); err == nil {
			return nil
		}
		_, err = tx.Exec(`INSERT INTO graph_edges(src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?)`,
			srcNode, dstNode, model.EdgeOriginAssociation, relation, model.EdgeStateUnilateral, now(), now())
		return err
	})
}

// DeleteAssociationEdge 解绑删边（节点不存在即无边可删，静默成功）。
func (d *DB) DeleteAssociationEdge(srcInstanceID, dstInstanceID int64, relation string) error {
	return d.Write(func(tx *sql.Tx) error {
		var srcNode, dstNode int64
		if err := tx.QueryRow(`SELECT id FROM graph_nodes WHERE kind='component_instance' AND ref_id=?`,
			"component_instance:"+itoa64(srcInstanceID)).Scan(&srcNode); err != nil {
			return nil
		}
		if err := tx.QueryRow(`SELECT id FROM graph_nodes WHERE kind='component_instance' AND ref_id=?`,
			"component_instance:"+itoa64(dstInstanceID)).Scan(&dstNode); err != nil {
			return nil
		}
		_, err := tx.Exec(`DELETE FROM graph_edges WHERE src_node_id=? AND dst_node_id=? AND relation=? AND origin=?`,
			srcNode, dstNode, relation, model.EdgeOriginAssociation)
		return err
	})
}

// MaterializeAssociationEdges 部署回写后补齐关联边：某主机相关联的源/目标实例
// 此前不存在（如先在向导里关联、随后才部署源组件）时，部署落库后把边补上。
func (d *DB) MaterializeAssociationEdges(hostID int64) error {
	rows, err := d.Query(`SELECT `+linkCols+` FROM component_links
		WHERE source_host_id=? OR target_host_id=?`, hostID, hostID)
	if err != nil {
		return err
	}
	defer rows.Close()
	links := []model.ComponentLink{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return err
		}
		links = append(links, *l)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, l := range links {
		src, err := d.InstanceByHostKey(l.SourceHostID, l.SourceComponentKey)
		if err != nil || src == nil {
			continue
		}
		if _, err := d.GetInstanceByID(l.TargetInstanceID); err != nil {
			continue
		}
		_ = d.UpsertAssociationEdge(src.ID, l.TargetInstanceID, l.FieldID)
	}
	return nil
}

// ──  写入凭据解析（纯 DB、只回凭据档案 id，不解密）─────────────────────
// 凭据单一事实源：写入端经关联/数据源取目标端 Basic 凭据。解析序（定死）：
//  1. 关联行直挂 credential_id（0033；无数据源可依时兜底）；
//  2. 目标数据源 credential_id。
// 集群例外：目标数据源是集群组 vmauth 数据源时，其 credential_id 承载只读
// （/select）凭据（消费侧用）；写入凭据取组账 auth_credential_id（经
// ClusterMembership 按 vmauth 实例主机反推组）。旧组未分用户时组凭据即读写凭据。

// ResolveDatasourceWriteCredentialID 数据源 → 写入凭据档案 id。
func (d *DB) ResolveDatasourceWriteCredentialID(ds *model.Datasource) (int64, bool) {
	if ds == nil {
		return 0, false
	}
	if ds.InstanceID != nil {
		if inst, err := d.GetInstanceByID(*ds.InstanceID); err == nil && inst != nil && inst.ComponentKey == "vmauth" {
			if membership, err := d.ClusterMembership(); err == nil {
				if gid, ok := membership[fmt.Sprintf("%d|vmauth", inst.HostID)]; ok {
					if g, err := d.GetClusterDeployGroup(gid); err == nil && g != nil && g.AuthCredentialID != nil {
						return *g.AuthCredentialID, true
					}
				}
			}
		}
	}
	if ds.CredentialID != nil {
		return *ds.CredentialID, true
	}
	return 0, false
}

// ResolveLinkWriteCredentialID 关联行 → 写入凭据档案 id（序见上）。
// 目标为实例形态（存量关联的主形态）时，经该实例登记的数据源解析。
func (d *DB) ResolveLinkWriteCredentialID(l model.ComponentLink) (int64, bool) {
	if l.CredentialID != nil {
		return *l.CredentialID, true
	}
	if l.TargetDatasourceID != nil {
		ds, err := d.GetDatasource(*l.TargetDatasourceID)
		if err != nil || ds == nil {
			return 0, false
		}
		return d.ResolveDatasourceWriteCredentialID(ds)
	}
	if l.TargetInstanceID > 0 {
		ds, err := d.GetDatasourceByInstance(l.TargetInstanceID)
		if err != nil || ds == nil {
			return 0, false
		}
		return d.ResolveDatasourceWriteCredentialID(ds)
	}
	return 0, false
}
