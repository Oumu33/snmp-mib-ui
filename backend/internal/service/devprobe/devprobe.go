// Package devprobe —— 设备主动探活（H15，2026-11-24 用户亲令第 4 件）。
//
// 设备状态此前只靠采集数据回流合成（healthsynth），没部署采集的设备永远
// 「未知」。本包补平台侧主动探活证据线：
//   - 设备绑了 SNMP 凭据（snmp_v2c/snmp_v3）→ SNMP GET sysUpTime.0（分类与
//     凭据巡检共用 snmpx 四类口径）；
//   - 其余（无凭据/凭据非 SNMP 类）→ ICMP echo（不可用时如实记 unsupported）。
//
// 边界（红线）：探活证据落 device_probe_states 表并经出参呈现「最近探活」；
// F-D2（2026-12-07 校验线定版）起探活结果按轮回填 devices.status 与 last_seen_at
// ——设备页读存储字段、此前无人回填致 34 台恒「未知」。回填口径见 statusFromProbe：
// 未知不涂绿不变（未探活/探法不可用恒 unknown），组件/实例健康权威仍是
// healthsynth，与设备可达性分开。探活 ok 只表示该探法此刻通，不等于设备业务健康。
package devprobe

import (
	"fmt"
	"net"
	"os"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/credcheck"
	"mibui-fusion/backend/internal/snmpx"
)

// Prober 探活执行器（无状态，手动端点与调度共用）。
type Prober struct {
	DB *repo.DB
	MK *masterkey.Manager
	// EchoFunc ICMP echo 实现（缺省 ICMPEcho；测试可注入）。
	EchoFunc func(ip string, timeout time.Duration) (bool, error)
	// NowFunc 时钟（缺省真实时钟；测试可注入）。
	NowFunc func() time.Time
}

func (p *Prober) now() time.Time {
	if p.NowFunc != nil {
		return p.NowFunc()
	}
	return time.Now()
}

func (p *Prober) echo(ip string, timeout time.Duration) (bool, error) {
	if p.EchoFunc != nil {
		return p.EchoFunc(ip, timeout)
	}
	return ICMPEcho(ip, timeout)
}

// ProbeOne 对一台设备立即探活一次并落库，返回落库后的状态。
func (p *Prober) ProbeOne(dev model.Device) (*model.DeviceProbeState, error) {
	prev, _ := p.DB.GetDeviceProbeState(dev.ID)
	st := &model.DeviceProbeState{DeviceID: dev.ID, LastProbeAt: p.now().UnixMilli()}
	if prev != nil {
		st.ConsecutiveFailures = prev.ConsecutiveFailures
	}
	switch {
	case dev.MgmtIP == "":
		st.Method, st.LastResult, st.LastNote = "icmp", model.ProbeUnsupported, "设备无管理 IP，无法探活"
	default:
		if auth, method, note := p.snmpAuthFor(dev); auth != nil {
			st.Method = method
			pdus, err := snmpx.Get(snmpx.Target{Address: dev.MgmtIP, Port: dev.Port},
				snmpx.Params{Timeout: 2 * time.Second, Retries: 1}, auth, []string{"1.3.6.1.2.1.1.3.0"})
			cls := snmpx.ClassifyCheck(err, pdus)
			st.LastResult = string(cls)
			st.LastNote = snmpx.CheckNote(cls)
			if cls == model.CheckOK && len(pdus) == 1 {
				v := pdus[0].Int
				st.SysUpTimeTicks = &v
			}
		} else {
			st.Method = "icmp"
			if note != "" {
				st.LastNote = note
			}
			ok, err := p.echo(dev.MgmtIP, 2*time.Second)
			switch {
			case err != nil:
				st.LastResult, st.LastNote = model.ProbeUnsupported, joinNote(st.LastNote, "ICMP 探活不可用："+errKind(err))
			case ok:
				st.LastResult = model.CheckOK
			default:
				st.LastResult, st.LastNote = model.CheckTimeoutUnreach, joinNote(st.LastNote, "ICMP echo 无应答")
			}
		}
	}
	if st.LastResult == model.CheckOK {
		st.ConsecutiveFailures = 0
	} else if st.LastResult != model.ProbeUnsupported {
		st.ConsecutiveFailures++
	}
	st.UpdatedAt = st.LastProbeAt
	if err := p.DB.UpsertDeviceProbeState(st); err != nil {
		return nil, err
	}
	// F-D2 状态回填：探活结果写回 devices.status（设备页读存储字段）；ok 时同步
	// 推进 last_seen_at（设备最近一次被确认存活的时刻），失败轮次不覆盖。
	var seenAt *int64
	if st.LastResult == model.CheckOK {
		seenAt = &st.LastProbeAt
	}
	if err := p.DB.UpdateDeviceStatusFromProbe(dev.ID, statusFromProbe(st), seenAt); err != nil {
		return nil, fmt.Errorf("探活状态回填 devices 失败（设备 %d）: %w", dev.ID, err)
	}
	return st, nil
}

// statusFromProbe 探活结果→设备状态回填口径（F-D2，校验线定版）：
// ok→ok（正常）；失败未连续（单轮）→warn（异常、未确认宕机）；连续失败 ≥2 轮→
// down（宕机）；探法不可用（unsupported）→unknown（未知，与未探活同态、不涂绿）。
func statusFromProbe(st *model.DeviceProbeState) string {
	switch {
	case st.LastResult == model.CheckOK:
		return "ok"
	case st.LastResult == model.ProbeUnsupported:
		return "unknown"
	case st.ConsecutiveFailures >= 2:
		return "down"
	default:
		return "warn"
	}
}

// snmpAuthFor 设备凭据→SNMP 会话；非 SNMP 路径时返回 (nil, "", 回退注记)。
func (p *Prober) snmpAuthFor(dev model.Device) (*snmpx.Auth, string, string) {
	if dev.CredentialID == nil {
		return nil, "", "无 SNMP 凭据，ICMP 探活"
	}
	full, err := p.DB.GetCredentialFullByID(*dev.CredentialID)
	if err != nil || full == nil {
		return nil, "", "绑定凭据不存在，ICMP 探活"
	}
	if full.Kind != model.CredentialKindSNMPv2c && full.Kind != model.CredentialKindSNMPv3 {
		return nil, "", "绑定凭据非 SNMP 类，ICMP 探活"
	}
	if p.MK == nil {
		return nil, "", "主密钥未就绪，ICMP 探活"
	}
	plain, err := p.MK.Decrypt(full.SecretEnc)
	if err != nil {
		return nil, "", "凭据解密失败，ICMP 探活"
	}
	auth, err := credcheck.BuildSNMPAuth(full.Credential, plain)
	if err != nil {
		return nil, "", "SNMP 会话构建失败，ICMP 探活"
	}
	return auth, "snmp", ""
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "；" + b
}

func errKind(err error) string {
	if opErr, ok := err.(*net.OpError); ok && opErr.Op == "listen" {
		return "平台进程无 ICMP 套接字权限"
	}
	return fmt.Sprintf("%T", err)
}

// ICMPEcho 单次 ICMP echo 探测（udp4 数据报式，无需 root；内核 ping_group_range
// 不许可时 ListenPacket 失败，调用方记 unsupported）。
func ICMPEcho(ip string, timeout time.Duration) (bool, error) {
	dst := net.ParseIP(ip)
	if dst == nil || dst.To4() == nil {
		return false, fmt.Errorf("非 IPv4 地址: %s", ip)
	}
	c, err := icmp.ListenPacket("udp4", "0.0.0.0")
	if err != nil {
		return false, err
	}
	defer c.Close()
	msg := icmp.Message{
		Type: ipv4.ICMPTypeEcho, Code: 0,
		Body: &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: 1, Data: []byte("mibui-probe")},
	}
	wb, err := msg.Marshal(nil)
	if err != nil {
		return false, err
	}
	if err := c.SetDeadline(time.Now().Add(timeout)); err != nil {
		return false, err
	}
	if _, err := c.WriteTo(wb, &net.UDPAddr{IP: dst}); err != nil {
		return false, err
	}
	buf := make([]byte, 256)
	for {
		n, peer, err := c.ReadFrom(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return false, nil
			}
			return false, err
		}
		rm, err := icmp.ParseMessage(ipv4.ICMPTypeEchoReply.Protocol(), buf[:n])
		if err != nil {
			continue
		}
		if rm.Type != ipv4.ICMPTypeEchoReply {
			continue
		}
		if udpPeer, ok := peer.(*net.UDPAddr); ok && !udpPeer.IP.Equal(dst) {
			continue
		}
		return true, nil
	}
}
