// channel.go —— 下发链通道层（复用一期 SSH HostChannel——SPEC 10.3 同通道）：
// 通道材料（凭据解密/指纹）与部署引擎同一套纪律；试加载经通道在目标机执行（禁真抓取）；
// module 引用闭合对同主机 vmagent 抓取配置产物直查平台库。
package dispatch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// openChannel 通道开启（与 deploy 引擎 channelForHost 同款纪律：指纹来自登记、解密必经审计）。
func (s *Service) openChannel(hostID int64) (sshx.Channel, func(), error) {
	if s.cfg.ChanOpen != nil {
		return s.cfg.ChanOpen(hostID)
	}
	h, err := s.db.GetHost(hostID)
	if err != nil || h == nil {
		return nil, nil, fmt.Errorf("主机 %d 不可读", hostID)
	}
	cfg := sshx.DialConfig{Host: h.MgmtIP, Port: h.SSHPort, User: h.SSHUser}
	if h.HostKeyFingerprint != nil {
		cfg.HostKeyFingerprint = *h.HostKeyFingerprint
	}
	if h.CredentialID != nil {
		row, err := s.db.GetCredentialFullByID(*h.CredentialID)
		if err != nil || row == nil {
			return nil, nil, fmt.Errorf("SSH 凭据档案 %d 不可读", *h.CredentialID)
		}
		plain, err := s.mk.DecryptWithAudit(s.db, nil, "dispatch-channel",
			model.AuditTargetCredential, fmt.Sprintf("%d", *h.CredentialID), row.SecretEnc)
		if err != nil {
			return nil, nil, fmt.Errorf("SSH 凭据解密失败（已审计）")
		}
		sshx.ApplyCredentialSecret(&cfg, row.Kind == model.CredentialKindSSHPassword, plain)
	}
	client, err := s.cfg.Pool.Get(cfg)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Probe(ctx); err != nil {
		_ = client.Close()
		return nil, nil, err
	}
	return client, func() { _ = client.Close() }, nil
}

// exporterBinFor 目标机 exporter 二进制路径（部署约定 <deploy_root>/bin/<component_key>/component-binary）。
func (s *Service) exporterBinFor(target *model.ConfigTarget) string {
	if s.cfg.TrialExporterBin != "" {
		return s.cfg.TrialExporterBin
	}
	if target.ComponentKey == "" {
		return ""
	}
	return fmt.Sprintf("%s/bin/%s/component-binary", s.cfg.DeployRoot, target.ComponentKey)
}

// trialLoadViaChannel 试加载执行体（可单测注入）：候选内容投递 0600 临时文件 →
// timeout 短跑目标机二进制 → 加载通过判定；用后即删临时文件。
// 禁真抓取：snmp-exporter 试加载只带 --config.file 与 --web.listen-address（无任何采集目标参数）；
// vmagent 用官方 -promscrape.config.dryRun（只校验配置即退出，exit 0）；telegraf/categraf 用
// --test（单轮 gather、不落输出）；vmalert 用 --rule + 临时监听口短跑（存活至超时 exit 124）。
// （真机实测发现即修：原实现对全部引擎硬编码 snmp-exporter 旗标，vmagent 二进制
// 不认 --config.file 必然 exit 2 拦死——按引擎分派试加载形态。）
func trialLoadViaChannel(ch sshx.Channel, bin string, versionID int64, content, engine string) (*CheckResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ext := "yml"
	switch engine {
	case model.GenEngineTelegraf, model.GenEngineCategraf:
		ext = "conf"
	}
	tmp := fmt.Sprintf("/tmp/mibui-dispatch-trial-%d.%s", versionID, ext)
	if err := ch.PutFile(ctx, tmp, []byte(content), 0o600); err != nil {
		return nil, fmt.Errorf("候选文件投递失败: %w", err)
	}
	defer func() {
		c2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel2()
		_, _ = ch.Run(c2, "/bin/rm -f "+tmp, sshx.RunOpts{Timeout: 5 * time.Second})
	}()
	var cmd string
	if engine == model.GenEngineTemplateFlags {
		// ：旗标型候选无「配置文件」可加载——试加载=目标机二进制带候选
		// 旗标短跑；监听口与数据路径覆到试加载位（不抢生产口、不碰生产数据），
		// 其余旗标逐字用候选（未知旗标/坏值由二进制自己报错拦下）。
		compKey := componentKeyOfBin(bin)
		if compKey == "vmagent" {
			// 部分旗标集（写入指向）须同步投递抓取桩，否则二进制无 config 可读
			if err := ch.PutFile(ctx, tmp+"-scrape.yml", []byte(vmagentTrialScrapeStub), 0o600); err != nil {
				return nil, fmt.Errorf("vmagent 试加载抓取桩投递失败: %w", err)
			}
			defer func() {
				c2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel2()
				_, _ = ch.Run(c2, "/bin/rm -rf "+tmp+"-scrape.yml "+tmp+"-rwdata "+tmp+"-data", sshx.RunOpts{Timeout: 5 * time.Second})
			}()
		}
		fcmd, ferr := flagsTrialCommandFor(bin, tmp, content, int(19200+versionID%500), compKey)
		if ferr != nil {
			return nil, ferr
		}
		cmd = fcmd
	} else {
		cmd = trialCommandFor(engine, bin, tmp, int(19200+versionID%500))
	}
	// exit 124 = timeout 杀掉仍在服务的进程 = 加载通过且持续存活（常驻形态）；
	// exit 0 = 只校验即退出的形态（vmagent dryRun / telegraf --test）加载通过；
	// 提前退出（exit 1/2）= 解析/加载失败；127 = 二进制缺失。
	// 注意：sshx.Run 对非零退出同时返回 (RunResult, ErrKindExit)——退出码以 RunResult 为准。
	run, runErr := ch.Run(ctx, cmd, sshx.RunOpts{Timeout: 20 * time.Second, MaxOutputKB: 16})
	if run == nil {
		return nil, fmt.Errorf("试加载执行失败: %w", runErr)
	}
	tail := strings.TrimSpace(lastLines(run.Stdout+"\n"+run.Stderr, 3))
	switch run.ExitCode {
	case 124, 0:
		return &CheckResult{Code: "p0_trial_load", Result: "pass",
			Detail: fmt.Sprintf("目标机试加载通过（引擎 %s；二进制 %s；候选与版本逐字节一致；exit %d=加载校验通过；试加载进程无生产采集语义）", engine, bin, run.ExitCode)}, nil
	case 127:
		return nil, fmt.Errorf("目标机二进制不可执行（exit 127）——试加载校验环境缺失，禁降级放行（11.13.15）: %s", tail)
	default:
		return nil, fmt.Errorf("目标机二进制提前退出（exit %d）——解析/加载失败: %s", run.ExitCode, tail)
	}
}

// flagsArgsOf 旗标内容 → args（一行一旗标、跳空行与 # 注释；含单引号的值
// 无法安全拼 shell——显形拒绝，不静默变形）。
func flagsArgsOf(content string) ([]string, error) {
	out := []string{}
	for _, ln := range strings.Split(content, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.Contains(t, "'") {
			return nil, fmt.Errorf("旗标行含单引号，试加载命令无法安全拼接: %s", t)
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("旗标内容无任何旗标行")
	}
	return out, nil
}

// overrideFlagArg 覆盖同名旗标（无则不动——组件不用该旗标时不强加）。
func overrideFlagArg(args []string, name, value string) []string {
	for i, a := range args {
		if a == "-"+name || strings.HasPrefix(a, "-"+name+"=") {
			args[i] = "-" + name + "=" + value
		}
	}
	return args
}

// setFlagArg 覆盖同名旗标，无则追加（部分旗标集试加载用：候选只含增量旗标时，
// 试加载位必需的旗标不在候选里也要落到试加载值，不许回落生产缺省）。
func setFlagArg(args []string, name, value string) []string {
	for i, a := range args {
		if a == "-"+name || strings.HasPrefix(a, "-"+name+"=") {
			args[i] = "-" + name + "=" + value
			return args
		}
	}
	return append(args, "-"+name+"="+value)
}

// flagsTrialCommand 旗标试加载命令（主机通道形态）：候选旗标逐字 + 试加载位覆盖。
func flagsTrialCommand(bin, tmp, content string, port int) (string, error) {
	return flagsTrialCommandFor(bin, tmp, content, port, "")
}

// flagsTrialCommandFor 组件感知版（2026-12-04 收回实测补）：
// vmagent 的写入指向旗标（remote-write.flags）是**部分旗标集**（只含
// -remoteWrite.url），与  的整集 .effective.flags 不同——缺省
// -httpListenAddr 会撞生产 :8429、缺 -promscrape.config 与 tmpDataPath 会碰
// 生产数据位。vmagent 试加载须强制补齐三者到试加载位（抓取桩文件由
// trialLoadViaChannel 同步投递，见 vmagentTrialScrapeStub）。
func flagsTrialCommandFor(bin, tmp, content string, port int, componentKey string) (string, error) {
	args, err := flagsArgsOf(content)
	if err != nil {
		return "", err
	}
	args = overrideFlagArg(args, "httpListenAddr", fmt.Sprintf("127.0.0.1:%d", port))
	args = overrideFlagArg(args, "storageDataPath", tmp+"-data")
	if componentKey == "vmagent" {
		args = setFlagArg(args, "httpListenAddr", fmt.Sprintf("127.0.0.1:%d", port))
		args = setFlagArg(args, "remoteWrite.tmpDataPath", tmp+"-rwdata")
		args = setFlagArg(args, "promscrape.config", tmp+"-scrape.yml")
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + a + "'"
	}
	return fmt.Sprintf("/usr/bin/timeout 8 %s %s", bin, strings.Join(quoted, " ")), nil
}

// vmagentTrialScrapeStub vmagent 旗标试加载的抓取桩（零 job：只证二进制能带
// 候选旗标起进程，不产生任何采集语义）。
const vmagentTrialScrapeStub = "global:\n  scrape_interval: 30s\nscrape_configs: []\n"

// componentKeyOfBin 从二进制路径派生组件 key（<root>/bin/<key>/component-binary，
// 与 exporterBinFor 的部署约定同源）；派生不出返回空串（按通用旗标口径走）。
func componentKeyOfBin(bin string) string {
	parts := strings.Split(bin, "/")
	for i, p := range parts {
		if p == "component-binary" && i >= 1 {
			return parts[i-1]
		}
	}
	return ""
}

// trialCommandFor 试加载命令按引擎分派（测试锚点）。
func trialCommandFor(engine, bin, tmp string, port int) string {
	switch engine {
	case model.GenEngineVMAgent:
		return fmt.Sprintf("/usr/bin/timeout 8 %s -promscrape.config=%s -promscrape.config.dryRun", bin, tmp)
	case model.GenEngineTelegraf, model.GenEngineCategraf:
		// 常驻形态：解析+插件装配通过即存活（timeout 124）；cred:// 未解析态下采集必失败，
		// 不构成真采集（凭据明文不出平台——试加载语义仍为"可解析可装配"）。
		return fmt.Sprintf("/usr/bin/timeout 8 %s --config %s", bin, tmp)
	case model.GenEngineVMAlert:
		return fmt.Sprintf("/usr/bin/timeout 8 %s --rule=%s --datasource.url=http://127.0.0.1:1 -remoteWrite.url=http://127.0.0.1:1 -notifier.blackhole --httpListenAddr=127.0.0.1:%d", bin, tmp, port)
	default:
		return fmt.Sprintf("/usr/bin/timeout 8 %s --config.file=%s --web.listen-address=127.0.0.1:%d", bin, tmp, port)
	}
}

// ---- ：docker 通道实例的试加载（容器镜像执行，同一闸不同执行通道）----

// categrafDockerTrialConfig docker 试加载沙盘主配置（试加载专用临时产物，非配置版本）：
// providers=["local"] 显式声明（插件配置目录确定性加载——禁默认 providers 不确定的空转假绿）、
// writers=黑洞地址（无生产语义，与既有试加载黑洞纪律同款）；产物候选置于同目录 input.snmp/
// 子目录，local 提供方按加载口径（conf/<input.*>/）读取。
const categrafDockerTrialConfig = `# mibui-fusion dispatch 试加载沙盘（非配置版本——用后即删；）
[global]
print_configs = false
hostname = "mibui-dispatch-trial"
interval = 60
providers = ["local"]

[log]
file_name = "stdout"
level = "INFO"

[writer_opt]
batch = 1000
chan_size = 1000000

[[writers]]
url = "http://127.0.0.1:1/api/v1/write"
`

// trialLoadDocker docker 通道实例试加载：候选插件配置投递到临时沙盘目录
// （<configs>/input.snmp/snmp.toml + 沙盘 config.toml）→ timeout 8 docker run --rm
// 按实例锁定摘要镜像短跑——镜像 entrypoint.sh 内置 exec categraf -configs=/etc/categraf/conf
// （2026-11-26 专线实拉 inspect 定版），沙盘目录挂载到该路径即以生产同款加载形态执行；
// 存活至超时（exit 124）=解析+插件装配+local 加载通过；提前退出=加载失败（stderr 回显）。
// 纪律同既有试加载：cred:// 引用态不回填（明文不出平台）；试加载容器不指向任何生产采集
// 目标语义（writers 黑洞）；--name 命名 + 事后 docker rm -f 兜底清理（timeout 杀掉 docker
// run 客户端后容器仍在跑，禁留孤儿试加载容器在靶机）。
func (s *Service) trialLoadDocker(ctx *planCtx, ch sshx.Channel) error {
	// 镜像锁定面：锚实例组件的注册表默认版（与部署通道引用同源——摘要未锁=试加载不可执行，
	// 如实拦截不降级放行）。
	comp, err := s.db.GetComponentByKey(ctx.target.ComponentKey)
	if err != nil {
		return err
	}
	if comp == nil {
		return &GateError{Code: "trial_load_binary_missing", HTTP: 422,
			Message: "试加载不可执行：组件不在注册表（docker 通道试加载须按锁定摘要镜像执行）——校验环境坏了就停单报错（11.13.15）"}
	}
	v, err := s.db.DefaultVersion(comp.ID)
	if err != nil {
		return err
	}
	if v == nil || v.ImageDigestOCI == "" {
		return &GateError{Code: "trial_load_binary_missing", HTTP: 422,
			Message: "试加载不可执行：docker 通道实例的组件版本未锁定镜像摘要（image_digest_oci 空）——无锁定镜像不许部署也不许试加载（SPEC 10.1.0）"}
	}
	imageRef := comp.ImageRef
	if imageRef == "" {
		return &GateError{Code: "trial_load_binary_missing", HTTP: 422,
			Message: "试加载不可执行：组件注册表无 image_ref（docker 通道试加载无从执行）——校验环境坏了就停单报错（11.13.15）"}
	}
	engine := engineOf(ctx.ver)
	if engine == model.GenEngineTemplateFlags {
		return s.trialLoadDockerFlags(ctx, ch, comp, v)
	}
	if engine == model.GenEngineSnmpYml || engine == model.GenEngineVMAgent || engine == model.GenEngineTelegraf {
		return s.trialLoadDockerConfigFile(ctx, ch, comp, v, engine)
	}
	if engine != model.GenEngineCategraf {
		return &GateError{Code: "trial_load_binary_missing", HTTP: 422,
			Message: fmt.Sprintf("docker 通道试加载未适配引擎 %s——显形失败不冒充校验通过（11.13.15）", engine)}
	}
	name := fmt.Sprintf("mibui-dispatch-trial-%d", ctx.ver.ID)
	dir := fmt.Sprintf("/tmp/mibui-dispatch-trial-%d", ctx.ver.ID)
	cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// 沙盘目录：候选放 input.snmp/snmp.toml（local 提供方按 conf/<input.*>/ 加载口径读取）
	if _, err := ch.Run(cctx, "/bin/rm -rf "+dir, sshx.RunOpts{Timeout: 10 * time.Second}); err != nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "试加载沙盘目录清理失败: " + err.Error()}
	}
	if _, err := ch.Run(cctx, "/bin/mkdir -p "+dir+"/input.snmp", sshx.RunOpts{Timeout: 10 * time.Second}); err != nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "试加载沙盘目录创建失败: " + err.Error()}
	}
	candidate := dir + "/input.snmp/snmp.toml"
	if err := ch.PutFile(cctx, candidate, []byte(ctx.ver.Content), 0o600); err != nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "候选文件投递失败: " + err.Error()}
	}
	if err := ch.PutFile(cctx, dir+"/config.toml", []byte(categrafDockerTrialConfig), 0o600); err != nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "试加载沙盘主配置投递失败: " + err.Error()}
	}
	digestRef := fmt.Sprintf("%s@sha256:%s", imageRef, v.ImageDigestOCI)
	cmd := fmt.Sprintf("/usr/bin/timeout 8 /usr/bin/docker run --rm --name %s -v %s:/etc/categraf/conf %s", name, dir, digestRef)
	run, runErr := ch.Run(cctx, cmd, sshx.RunOpts{Timeout: 20 * time.Second, MaxOutputKB: 16})
	// 兜底清理（无论成败）：timeout 杀掉 docker run 客户端后容器仍在跑，禁留孤儿容器
	cc, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	_, _ = ch.Run(cc, "/usr/bin/docker rm -f "+name, sshx.RunOpts{Timeout: 10 * time.Second})
	_, _ = ch.Run(cc, "/bin/rm -rf "+dir, sshx.RunOpts{Timeout: 10 * time.Second})
	if run == nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "试加载执行失败: " + errTextOr(runErr)}
	}
	tail := strings.TrimSpace(lastLines(run.Stdout+"\n"+run.Stderr, 3))
	switch run.ExitCode {
	case 124, 0:
		ctx.report.append(CheckResult{Code: "p0_trial_load", Result: "pass",
			Detail: fmt.Sprintf("目标机试加载通过（引擎 %s；docker 通道=锁定摘要镜像 %s… 容器短跑，沙盘 conf 目录挂载 /etc/categraf/conf 生产同款加载形态；候选与版本逐字节一致；exit %d=加载校验通过；writers 黑洞无生产语义）",
				engine, shortDigest(v.ImageDigestOCI), run.ExitCode)})
		return nil
	case 127:
		return &GateError{Code: "trial_load_failed", HTTP: 422,
			Message: "五项校验①目标机试加载未过（docker 通道）——镜像/容器运行时不可执行，禁降级放行（11.13.15）", Details: []string{tail}}
	default:
		return &GateError{Code: "trial_load_failed", HTTP: 422,
			Message: "五项校验①目标机试加载未过（docker 通道；插件配置解析/装配失败不许下发——8.3①）", Details: []string{tail}}
	}
}

// trialLoadDockerFlags docker 通道旗标型试加载：锁定摘要镜像 + 候选
// 旗标逐字作容器 args 短跑（镜像 entrypoint 即组件二进制）；监听口覆到容器内
// 试加载位（不发布端口、与生产容器隔离），数据路径保持候选原值（一次性容器
// 内的临时文件系统，用后即弃）。存活至超时（124）或正常退出（0）=旗标被真
// 二进制接受；提前退出=旗标非法/加载失败，stderr 回显拦下。
func (s *Service) trialLoadDockerFlags(ctx *planCtx, ch sshx.Channel, comp *model.Component, v *model.ComponentVersion) error {
	args, err := flagsArgsOf(ctx.ver.Content)
	if err != nil {
		return &GateError{Code: "trial_load_failed", HTTP: 422,
			Message: "五项校验①目标机试加载未过（docker 旗标通道）: " + err.Error()}
	}
	args = overrideFlagArg(args, "httpListenAddr", fmt.Sprintf("127.0.0.1:%d", 19200+ctx.ver.ID%500))
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + a + "'"
	}
	name := fmt.Sprintf("mibui-dispatch-trial-%d", ctx.ver.ID)
	digestRef := fmt.Sprintf("%s@sha256:%s", comp.ImageRef, v.ImageDigestOCI)
	cmd := fmt.Sprintf("/usr/bin/timeout 8 /usr/bin/docker run --rm --name %s %s %s", name, digestRef, strings.Join(quoted, " "))
	cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run, runErr := ch.Run(cctx, cmd, sshx.RunOpts{Timeout: 20 * time.Second, MaxOutputKB: 16})
	cc, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	_, _ = ch.Run(cc, "/usr/bin/docker rm -f "+name, sshx.RunOpts{Timeout: 10 * time.Second})
	if run == nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "试加载执行失败: " + errTextOr(runErr)}
	}
	tail := strings.TrimSpace(lastLines(run.Stdout+"\n"+run.Stderr, 3))
	switch run.ExitCode {
	case 124, 0:
		ctx.report.append(CheckResult{Code: "p0_trial_load", Result: "pass",
			Detail: fmt.Sprintf("目标机试加载通过（引擎 template_flags；docker 通道=锁定摘要镜像 %s… 容器带候选旗标短跑，监听覆试加载位；候选与版本逐字节一致；exit %d=旗标被真二进制接受；一次性容器无生产语义）",
				shortDigest(v.ImageDigestOCI), run.ExitCode)})
		return nil
	case 127:
		return &GateError{Code: "trial_load_failed", HTTP: 422,
			Message: "五项校验①目标机试加载未过（docker 旗标通道）——镜像/容器运行时不可执行，禁降级放行（11.13.15）", Details: []string{tail}}
	default:
		return &GateError{Code: "trial_load_failed", HTTP: 422,
			Message: "五项校验①目标机试加载未过（docker 旗标通道；旗标解析/加载失败不许下发——8.3①）", Details: []string{tail}}
	}
}

// trialLoadDockerConfigFile docker 通道配置文件型试加载（ 补齐 snmp_yml/vmagent）：
// 候选投沙盘目录 → 锁定摘要镜像短跑，命令与 systemd 通道 trialCommandFor 同语义：
//   - vmagent：-promscrape.config.dryRun（解析通过即退出 0；抓取配置无凭据、无生产语义）
//   - snmp_yml：--config.file + 容器内监听位常驻（存活至 timeout=124 即解析/装配通过；
//     cred:// 引用态不回填——auth 在产物里只是字符串引用，解析不受影响，明文不出平台）
//
// 退出码口径与既有三通道统一：124/0 通过、127 环境缺失、其余=解析/加载失败；
// 容器与沙盘目录事后兜底清理，禁留孤儿。
func (s *Service) trialLoadDockerConfigFile(ctx *planCtx, ch sshx.Channel, comp *model.Component, v *model.ComponentVersion, engine string) error {
	name := fmt.Sprintf("mibui-dispatch-trial-%d", ctx.ver.ID)
	dir := fmt.Sprintf("/tmp/mibui-dispatch-trial-%d", ctx.ver.ID)
	fileName, args := "", ""
	switch engine {
	case model.GenEngineVMAgent:
		fileName = "vmagent.yml"
		args = "-promscrape.config=/trial/" + fileName + " -promscrape.config.dryRun"
	case model.GenEngineSnmpYml:
		fileName = "snmp.yml"
		args = "--config.file=/trial/" + fileName + " --web.listen-address=127.0.0.1:19116"
	case model.GenEngineTelegraf:
		// telegraf/telegraf-gnmi（同引擎）：官方 entrypoint 对以 - 开头的参数自动补
		// telegraf 主命令（deploy/docker.go 实测口径）；常驻形态——解析+插件装配
		// 通过即存活至超时（exit 124），坏配置立即退出。与 systemd 通道的
		// trialCommandFor telegraf 形态同语义（--config 短跑）；cred:// 引用态不
		// 回填，采集失败不影响装配判定；outputs 监听口在试加载容器内隔离。
		fileName = "telegraf.conf"
		args = "--config=/trial/" + fileName
	}
	cctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if _, err := ch.Run(cctx, "/bin/rm -rf "+dir, sshx.RunOpts{Timeout: 10 * time.Second}); err != nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "试加载沙盘目录清理失败: " + err.Error()}
	}
	if _, err := ch.Run(cctx, "/bin/mkdir -p "+dir, sshx.RunOpts{Timeout: 10 * time.Second}); err != nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "试加载沙盘目录创建失败: " + err.Error()}
	}
	if err := ch.PutFile(cctx, dir+"/"+fileName, []byte(ctx.ver.Content), 0o600); err != nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "候选文件投递失败: " + err.Error()}
	}
	// telegraf 官方镜像 entrypoint 会降权到非 root 用户运行，0600（mibdeploy 属主）
	// 的沙盘文件读不到（2026-12-04 真机实测 permission denied）；沙盘文件只含
	// cred:// 引用态（凭据明文不出平台）、试加载后即删，统一放 0644 供容器内
	// 任意 uid 读取（其余引擎镜像以 root 运行，不受影响）。
	if _, err := ch.Run(cctx, "/bin/chmod 0644 "+dir+"/"+fileName, sshx.RunOpts{Timeout: 10 * time.Second}); err != nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "试加载沙盘文件权限放开失败: " + err.Error()}
	}
	digestRef := fmt.Sprintf("%s@sha256:%s", comp.ImageRef, v.ImageDigestOCI)
	cmd := fmt.Sprintf("/usr/bin/timeout 8 /usr/bin/docker run --rm --name %s -v %s:/trial:ro %s %s", name, dir, digestRef, args)
	run, runErr := ch.Run(cctx, cmd, sshx.RunOpts{Timeout: 25 * time.Second, MaxOutputKB: 16})
	cc, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	_, _ = ch.Run(cc, "/usr/bin/docker rm -f "+name, sshx.RunOpts{Timeout: 10 * time.Second})
	_, _ = ch.Run(cc, "/bin/rm -rf "+dir, sshx.RunOpts{Timeout: 10 * time.Second})
	if run == nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422, Message: "试加载执行失败: " + errTextOr(runErr)}
	}
	tail := strings.TrimSpace(lastLines(run.Stdout+"\n"+run.Stderr, 3))
	switch run.ExitCode {
	case 124, 0:
		ctx.report.append(CheckResult{Code: "p0_trial_load", Result: "pass",
			Detail: fmt.Sprintf("目标机试加载通过（引擎 %s；docker 通道=锁定摘要镜像 %s… 容器短跑，候选挂载 /trial 只读、与生产容器隔离；候选与版本逐字节一致；exit %d=解析/装配校验通过；试加载容器无生产采集语义）",
				engine, shortDigest(v.ImageDigestOCI), run.ExitCode)})
		return nil
	case 127:
		return &GateError{Code: "trial_load_failed", HTTP: 422,
			Message: "五项校验①目标机试加载未过（docker 通道）——镜像/容器运行时不可执行，禁降级放行（11.13.15）", Details: []string{tail}}
	default:
		return &GateError{Code: "trial_load_failed", HTTP: 422,
			Message: "五项校验①目标机试加载未过（docker 通道；配置解析/装配失败不许下发——8.3①）", Details: []string{tail}}
	}
}

// moduleClosureCheck ② module 引用闭合：同主机 vmagent 抓取配置引用的 module 名
// 必须在本 snmp.yml 新版本 module 集内；删 module 前查引用（有引用先解绑——8.3②）。
func (s *Service) moduleClosureCheck(ctx *planCtx) error {
	newModules := map[string]bool{}
	for _, m := range ctx.newModules {
		newModules[m.Name] = true
	}
	refs, err := s.vmagentModuleRefsOnHost(ctx.primaryHostID())
	if err != nil {
		return err
	}
	dangling := []string{}
	for _, r := range refs {
		if !newModules[r] {
			dangling = append(dangling, r)
		}
	}
	if len(dangling) > 0 {
		return &GateError{Code: "module_closure", HTTP: 422,
			Message: "五项校验②：module 引用闭合未过——同主机抓取配置引用的 module 在本 snmp.yml 中不存在（悬空引用拦截；反向删 module 须先解绑引用，8.3②）",
			Details: dangling}
	}
	note := fmt.Sprintf("module 闭合同（本版本 module %d 个）", len(newModules))
	if len(refs) > 0 {
		note += fmt.Sprintf("；同主机 vmagent 抓取配置引用 module %d 个全部存在", len(refs))
	} else {
		note += "；同主机暂无 vmagent 抓取配置引用（如实记录）"
	}
	ctx.report.append(CheckResult{Code: "p0_module_closure", Result: "pass", Detail: note})
	return nil
}

// vmagentModuleRefsOnHost 同主机 vmagent 实例最新抓取配置引用的 module 集。
func (s *Service) vmagentModuleRefsOnHost(hostID int64) ([]string, error) {
	targets, err := s.db.ListConfigTargets()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []string{}
	for _, t := range targets {
		if t.ComponentKey != "vmagent" || t.InstanceID == nil {
			continue
		}
		inst, err := s.db.GetInstanceByID(*t.InstanceID)
		if err != nil || inst == nil || inst.HostID != hostID {
			continue
		}
		// 最新版本内容里抓取目标带的 module 参数（标签契约 6.3.2：module 标签写死落位）
		vers, err := s.db.ListConfigVersionsOfTarget(t.ID)
		if err != nil || len(vers) == 0 {
			continue
		}
		full, err := s.db.GetConfigVersion(vers[0].ID)
		if err != nil || full == nil {
			continue
		}
		for _, m := range extractScrapeModules(full.Content) {
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	return out, nil
}

// extractScrapeModules 从 vmagent scrape 配置中取 module 参数值（params.module 列表）。
func extractScrapeModules(content string) []string {
	out := []string{}
	lines := strings.Split(content, "\n")
	capture := false
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "params:" {
			capture = true
			continue
		}
		if capture {
			if strings.HasPrefix(t, "module:") {
				for _, v := range strings.Split(strings.TrimPrefix(t, "module:"), ",") {
					v = strings.TrimSpace(strings.Trim(v, "[]\"' "))
					if v != "" {
						out = append(out, v)
					}
				}
				capture = false
			} else if t != "" && !strings.HasPrefix(t, "-") && !strings.HasSuffix(t, ":") {
				capture = false
			}
		}
	}
	return out
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
