package credcheck

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// Scheduler 凭据定时自动巡检（H14）：周期遍历全部 active 档案，按自动目标
// （SNMP→引用设备、SSH→引用主机）检活并经 RecordCheckResult 落最近巡检与
// 分类突变审计。无自动目标的档案跳过（指定目标巡检只走手动端点）；api_token
// 不支持巡检、恒跳过。解密走 Manager.Decrypt 不逐次落审计（逐轮逐档解密审计
// 会泛滥审计表）；结果落库与突变审计即为定时巡检的留痕面。
type Scheduler struct {
	DB       *repo.DB
	MK       *masterkey.Manager
	Interval time.Duration
	// InitialDelay 首轮延迟（缺省 45s：与健康合成 10s 首轮错峰，不与整点轮询高峰撞车）。
	InitialDelay time.Duration
	Logf         func(format string, args ...any)
}

const (
	defaultCheckInterval     = 1800 * time.Second
	defaultCheckInitialDelay = 45 * time.Second
	checkRoundTimeout        = 10 * time.Minute
)

func (s *Scheduler) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// Run 周期主循环（ctx 取消即退出）。
func (s *Scheduler) Run(ctx context.Context) {
	interval := s.Interval
	if interval <= 0 {
		interval = defaultCheckInterval
	}
	delay := s.InitialDelay
	if delay <= 0 {
		delay = defaultCheckInitialDelay
	}
	s.logf("凭据定时巡检已启动（周期 %s，首轮延迟 %s）", interval, delay)
	t := time.NewTimer(delay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		roundCtx, cancel := context.WithTimeout(ctx, checkRoundTimeout)
		checked, skipped := s.RunOnce(roundCtx)
		cancel()
		if checked > 0 || skipped > 0 {
			s.logf("凭据定时巡检一轮完成：检活 %d 档、跳过 %d 档", checked, skipped)
		}
		t.Reset(interval)
	}
}

// RunOnce 执行一轮：返回（已检活档数, 跳过档数）。
func (s *Scheduler) RunOnce(ctx context.Context) (int, int) {
	creds, err := s.DB.ListCredentials()
	if err != nil {
		s.logf("凭据定时巡检：档案列表读取失败: %v", err)
		return 0, 0
	}
	checked, skipped := 0, 0
	for _, cred := range creds {
		if ctx.Err() != nil {
			break
		}
		if cred.Status != "active" || cred.RevokedAt != nil {
			skipped++
			continue
		}
		if ok, _ := Supported(cred.Kind); !ok {
			skipped++
			continue
		}
		targets, err := ResolveAutoTargets(s.DB, cred)
		if err != nil || len(targets) == 0 {
			skipped++
			continue
		}
		full, err := s.DB.GetCredentialFullByID(cred.ID)
		if err != nil || full == nil {
			skipped++
			continue
		}
		plain, err := s.MK.Decrypt(full.SecretEnc)
		if err != nil {
			skipped++
			continue
		}
		results, worst, err := CheckTargets(cred, plain, targets)
		if err != nil {
			skipped++
			continue
		}
		detail, _ := json.Marshal(map[string]any{"results": results, "worst": worst,
			"note": "定时自动巡检（credcheck 调度）；分类突变经 last_check_result 对比落 credential_check_flap 审计",
			"values_present": worst == model.CheckOK,
			"redline":        "巡检记录只记档案名与结果分类，永不记值（6.1.2.3）——本 detail 不含任何取值"})
		if err := s.DB.RecordCheckResult(cred.ID, worst, detail,
			repo.AuditActor{Name: "system-credcheck"}); err != nil {
			s.logf("凭据定时巡检：档案 %d 结果落库失败: %v", cred.ID, err)
			skipped++
			continue
		}
		checked++
	}
	return checked, skipped
}
