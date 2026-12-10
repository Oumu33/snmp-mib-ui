// events_wiring_test.go —— 健康合成事件产生方接线单测（R7 低项收尾）：
// Engine.Run 每轮完成落 health_synthesis_round 一行（ 起同签名 60 分钟内
// 去重收敛、状态变化立即落行）；终判含 down 时 severity=error，
// 字段口径同 deploy 产生方（kind/severity/title/detail/source/ref_type/ref_id/created_at），
// 事件经 repo.ListPlatformEvents（/api/events 读侧同一存储）可读回。
package healthsynth

import (
	"context"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func TestRunEmitsRoundEvent(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics", "dead-comp"})
	fvm := &fakeVM{healthOK: true}
	srv := fvm.server(t)
	eng := &Engine{DB: db, Prober: fakeProber{okPrefix: "/health"}, DownCycles: 3, WarnCycles: 2,
		Route: RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}}

	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Counts[model.HealthDown] == 0 {
		t.Fatalf("夹具应产 down 节点（dead-comp 探活断），counts=%v", rep.Counts)
	}

	evs, total, err := db.ListPlatformEvents(repo.PlatformEventFilter{Kind: "health_synthesis_round"}, 1, 50)
	if err != nil {
		t.Fatalf("读事件: %v", err)
	}
	if total != 1 || len(evs) != 1 {
		t.Fatalf("一轮应产 1 条 health_synthesis_round 事件，实得 total=%d", total)
	}
	ev := evs[0]
	if ev.Severity != "error" {
		t.Fatalf("终判含 down 时 severity 应 error，实得 %q", ev.Severity)
	}
	if ev.Source != "healthsynth" || ev.RefType != "health_synthesis_run" {
		t.Fatalf("事件来源/关联类型不符: source=%q ref_type=%q", ev.Source, ev.RefType)
	}
	if ev.RefID == nil || *ev.RefID != rep.ComputedAt {
		t.Fatalf("事件 ref_id 应为本轮 computed_at %d，实得 %v", rep.ComputedAt, ev.RefID)
	}
	if ev.Title == "" || ev.Detail == "" || ev.CreatedAt <= 0 {
		t.Fatalf("事件字段不齐: title=%q detail=%q created_at=%d", ev.Title, ev.Detail, ev.CreatedAt)
	}
	if !strings.Contains(ev.Detail, "非绿节点") {
		t.Fatalf("有非绿节点时 detail 应含非绿清单，实得 %q", ev.Detail)
	}

	//  去重：第二轮与首轮签名全同且距今 <60 分钟 → 收敛不刷条（仍 1 条）。
	if _, err := eng.Run(context.Background()); err != nil {
		t.Fatalf("Run 第二轮: %v", err)
	}
	_, total, err = db.ListPlatformEvents(repo.PlatformEventFilter{Kind: "health_synthesis_round"}, 1, 50)
	if err != nil {
		t.Fatalf("读事件: %v", err)
	}
	if total != 1 {
		t.Fatalf("同签名连续轮应收敛为 1 条，实得 total=%d", total)
	}

	// 把上一条人为老化 2 小时 → 同签名再轮应补一条存续提醒（每小时至多一条）。
	if _, err := db.Exec(`UPDATE platform_events SET created_at=created_at-2*3600*1000 WHERE kind='health_synthesis_round'`); err != nil {
		t.Fatalf("老化事件: %v", err)
	}
	if _, err := eng.Run(context.Background()); err != nil {
		t.Fatalf("Run 第三轮: %v", err)
	}
	_, total, err = db.ListPlatformEvents(repo.PlatformEventFilter{Kind: "health_synthesis_round"}, 1, 50)
	if err != nil {
		t.Fatalf("读事件: %v", err)
	}
	if total != 2 {
		t.Fatalf("上一条老化超 60 分钟后应补 1 条存续提醒，实得 total=%d", total)
	}
}
