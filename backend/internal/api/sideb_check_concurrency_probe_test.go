// sideb_check_concurrency_probe_test.go —— 凭据巡检（POST /api/credentials/:id/check）串行点
// 与并发参数的确定性探针（副线 B 2026-10-31，不改任何业务代码；R4 遗留「巡检/实测并发化」的实测支线）。
//
// 串行点定位（代码层，见 内部台账 §3）：
//
//	credentials.go handleCheckCredential 逐台 for 循环同步 snmpx.Get——12 台黑洞靶实测
//	逐台耗时之和 48.03s ≈ 墙钟 48.11s（serial_ratio=0.998，零重叠，完全串行）。
//	对照：batch.go runProbeBatch 信号量（≤10）+分片（50/片）+错峰（100ms）模式，
//	同 12 台实测墙钟 10.21s（两波×5s，stagger 与信号量等待重叠）。
//
// 本测试用 UDP 黑洞（收包不应答——保证每次探测吃满超时，与「community 错被静默丢弃」
// 同型，而非关闭端口的 ICMP 快速拒绝）在小超时下复现两种模式的墙钟数学：
//
//	串行墙钟 ≈ N × 单台耗时；信号量 c 并发墙钟 ≈ ⌈N/c⌉ × 单台耗时（stagger 与等待重叠）。
//
// 断言用宽松界（只防模式错乱，不测精确毫秒）；生产参数（2s/5s/10）下的真值见证据文档。
//
// 门禁：MIBUI_SIDEB_PROBE=1（本机 UDP 探测约 7s，不拖慢常规 go test ./...；靶机口径同
// snmpx_test.go 的 MIBUI_TESTBED 门禁先例）。零外部依赖：黑洞由测试自身起停。
package api

import (
	"fmt"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"mibui-fusion/backend/internal/snmpx"
)

// startUDPSink 起一个本机 UDP 黑洞：绑定 127.0.0.1 随机端口、收包即弃、永不应答。
func startUDPSink(t *testing.T) (port int, stop func()) {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("UDP 黑洞绑定失败: %v", err)
	}
	done := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			if _, _, err := conn.ReadFromUDP(buf); err != nil {
				select {
				case <-done:
					return
				default:
					continue
				}
			}
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr).Port, func() { close(done); conn.Close() }
}

// probeOnce 单台探测（sysUpTime.0；黑洞不应答 → 吃满 timeout，返回实际耗时）。
func probeOnce(port int, timeout time.Duration) time.Duration {
	start := time.Now()
	_, _ = snmpx.Get(snmpx.Target{Address: "127.0.0.1", Port: port},
		snmpx.Params{Timeout: timeout, Retries: 0}, snmpx.NewV2C("sideb-probe"),
		[]string{"1.3.6.1.2.1.1.3.0"})
	return time.Since(start)
}

// TestSideBCheckSerialVsConcurrentProbe 复现巡检串行点与 batch 并发参数的墙钟数学。
func TestSideBCheckSerialVsConcurrentProbe(t *testing.T) {
	if os.Getenv("MIBUI_SIDEB_PROBE") != "1" {
		t.Skip("计时探针须显式 MIBUI_SIDEB_PROBE=1（本机 UDP 探测约 7s；门禁口径同 snmpx_test.go 的 MIBUI_TESTBED）")
	}
	const (
		n          = 20                     // 模拟设备数
		perTimeout = 200 * time.Millisecond // 单台超时（生产 check=2s×(1+1 retries)=4s/台；此处等比缩小）
		semCap     = 10                     // batch.go 护栏①并发硬顶
		stagger    = 100 * time.Millisecond // batch.go 护栏④逐台错峰
	)
	port, stop := startUDPSink(t)
	defer stop()

	// 预验：黑洞确实吃满超时（单台 ≈perTimeout；若端口被 ICMP 快速拒绝则耗时远小，断言即暴露）
	if d := probeOnce(port, perTimeout); d < perTimeout/2 {
		t.Fatalf("UDP 黑洞未生效（单台探测仅 %v，应≈%v——本机对该端口走了 ICMP 快速拒绝）", d, perTimeout)
	}

	// 模式一：巡检端点现状（credentials.go 逐台同步 for 循环）
	serialWall := time.Duration(0)
	serialSum := time.Duration(0)
	serialStart := time.Now()
	for i := 0; i < n; i++ {
		d := probeOnce(port, perTimeout)
		serialSum += d
	}
	serialWall = time.Since(serialStart)
	serialRatio := float64(serialSum) / float64(serialWall)

	// 模式二：batch 并发参数（信号量 ≤10，无错峰——纯波次数学）
	concStart := time.Now()
	var wg sync.WaitGroup
	sem := make(chan struct{}, semCap)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			probeOnce(port, perTimeout)
		}()
	}
	wg.Wait()
	concWall := time.Since(concStart)

	// 模式三：batch 完整模式（信号量 ≤10 + 逐台 100ms 错峰——错峰在取信号量前，与等待重叠）
	concStagStart := time.Now()
	var wg2 sync.WaitGroup
	sem2 := make(chan struct{}, semCap)
	for i := 0; i < n; i++ {
		wg2.Add(1)
		go func(i int) {
			defer wg2.Done()
			time.Sleep(time.Duration(i) * stagger)
			sem2 <- struct{}{}
			defer func() { <-sem2 }()
			probeOnce(port, perTimeout)
		}(i)
	}
	wg2.Wait()
	concStagWall := time.Since(concStagStart)

	t.Logf("串行  : wall=%v  sum(逐台)=%v  serial_ratio=%.3f（≈1 即完全串行）", serialWall, serialSum, serialRatio)
	t.Logf("并发  : wall=%v（sem=%d，理论 ⌈%d/%d⌉×%v=%v）", concWall, semCap, n, semCap, perTimeout, time.Duration((n+semCap-1)/semCap)*perTimeout)
	t.Logf("并发+错峰: wall=%v（stagger=%v×%d 与信号量等待重叠）", concStagWall, stagger, n)

	// 串行指纹：逐台耗时之和 ≈ 墙钟（容差 15%——调度噪声），与 12 台真值 serial_ratio=0.998 同判据
	if serialRatio < 0.85 {
		t.Errorf("串行模式指纹不成立：sum/wall=%.3f（<0.85——探测出现了重叠，模式失真）", serialRatio)
	}
	// 并发提速：无错峰并发墙钟应显著小于串行（≥3×；理论 ⌈20/10⌉×0.2s=0.4s vs 串行 4s=10×）
	if float64(serialWall)/float64(concWall) < 3.0 {
		t.Errorf("并发提速不足：serial=%v / conc=%v = %.1f×（应≥3×）", serialWall, concWall, float64(serialWall)/float64(concWall))
	}
	// 波次数学上界：无错峰并发 ≤ ⌈N/c⌉×t + 50% 容差（防调度异常放大）
	upper := time.Duration((n+semCap-1)/semCap)*perTimeout*3/2 + 200*time.Millisecond
	if concWall > upper {
		t.Errorf("并发墙钟超波次数学上界：conc=%v > %v（信号量未按 %d 并发生效？）", concWall, upper, semCap)
	}
	// 错峰模式仍在串行之下的显著区间（生产 60 台分片实测 31.8s 与该模式吻合）
	if concStagWall >= serialWall {
		t.Errorf("错峰并发不应劣化到串行量级：stagger-conc=%v ≥ serial=%v", concStagWall, serialWall)
	}
	fmt.Printf("sideb-probe: serial=%v sum=%v ratio=%.3f conc=%v conc+stagger=%v\n",
		serialWall, serialSum, serialRatio, concWall, concStagWall)
}
