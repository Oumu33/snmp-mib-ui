package deploy

// 镜像拉取加速（2026-12-10 用户拍板）：官方源永远是默认与事实源；平台设置
// registry_mirror_prefix 可填一个加速前缀（镜像仓库主机[/路径]），留空=直连
// 官方。设置了前缀时拉取先走前缀地址，拉取后仍按版本库锁定摘要强制核验
// （RepoDigests 含锁定 digest 才算数，前缀源喂错内容一律拒收）；前缀拉取
// 失败或摘要不符自动回退官方源再拉一遍，官方仍不符才判败。前缀不写死在
// 代码里——任何公共镜像地址都不许硬编码，只认平台设置。

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// RegistryMirrorMetaKey seed_meta 键：镜像加速前缀（空=官方源直连）。
const RegistryMirrorMetaKey = "registry_mirror_prefix"

var mirrorPrefixRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(:[0-9]+)?(/[A-Za-z0-9._-]+)*$`)

// NormalizeMirrorPrefix 归一并校验加速前缀：允许带 http(s):// 前缀与尾随
// 斜杠（录入宽容），落库只存 主机[:端口][/路径] 形；其余字符（含空白、引号、
// shell 元字符）一律拒绝——该值会拼进目标机 docker pull 命令，不许注入。
func NormalizeMirrorPrefix(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	p = strings.TrimPrefix(p, "https://")
	p = strings.TrimPrefix(p, "http://")
	p = strings.TrimRight(p, "/")
	if p == "" {
		if strings.TrimSpace(raw) != "" {
			return "", fmt.Errorf("镜像加速前缀格式不合法（应为 仓库主机[:端口][/路径]）: %q", raw)
		}
		return "", nil
	}
	if len(p) > 200 || !mirrorPrefixRe.MatchString(p) {
		return "", fmt.Errorf("镜像加速前缀格式不合法（应为 仓库主机[:端口][/路径]，如 mirror.local:5000 或 hub.example.com/dockerhub）: %q", raw)
	}
	return p, nil
}

// registryMirrorPrefix 读当前设置（每步现读，设置改了下一单即生效）。
func (e *Engine) registryMirrorPrefix() string {
	if e == nil || e.db == nil {
		return ""
	}
	v, has, err := e.db.GetMeta(RegistryMirrorMetaKey)
	if err != nil || !has {
		return ""
	}
	p, err := NormalizeMirrorPrefix(v)
	if err != nil {
		log.Printf("[deploy] 镜像加速前缀设置不合法，已忽略按官方源拉取: %v", err)
		return ""
	}
	return p
}

// mirrorRepoRef 由官方 image_ref 推导前缀仓库路径：剥掉显式仓库主机段
// （首段含 ./: 或 localhost）与 tag（摘要引用不带 tag），拼到前缀之后。
func mirrorRepoRef(prefix, imageRef string) string {
	ref := stripRefTag(imageRef)
	parts := strings.Split(ref, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		parts = parts[1:]
	}
	return prefix + "/" + strings.Join(parts, "/")
}

// repoDigestsContainDigest RepoDigests（JSON 数组串）任一条目以锁定 digest
// 结尾即算核验通过——内容身份只认 digest，不认仓库名（前缀源与官方源同理）。
func repoDigestsContainDigest(repoDigests, oci string) bool {
	return strings.Contains(repoDigests, "@sha256:"+oci)
}

// pullOutcome 一次按摘要拉取的结局（供各拉取点拼回执）。
type pullOutcome struct {
	EffectiveRef string // 实际生效的完整引用（repo@sha256:digest）——compose 必须用它渲染才解析得到本地镜像
	RepoDigests  string
	ViaMirror    bool
	Pulled       bool
	MirrorPrefix string
	FellBack     bool // 试过前缀但最终走官方（回执留痕）
}

// pullDigestImage 按锁定摘要拉取镜像并核验：本地已有（任一引用形）先行命中；
// 设了前缀先走前缀（拉取＋摘要核验），失败/不符回退官方；官方核验不过判败。
func (e *Engine) pullDigestImage(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	hr *model.HostRun, s *model.OrderStep, imageRef, oci string) (*pullOutcome, error) {
	officialRef := fmt.Sprintf("%s@sha256:%s", stripRefTag(imageRef), oci)
	prefix := e.registryMirrorPrefix()
	out := &pullOutcome{EffectiveRef: officialRef, MirrorPrefix: prefix}

	// 本地已有官方引用且摘要相符：零拉取。
	if rd, has := e.dockerInspectRepoDigests(ctx, ch, officialRef); has && repoDigestsContainDigest(rd, oci) {
		out.RepoDigests = rd
		return out, nil
	}
	if prefix != "" {
		mirrorRef := mirrorRepoRef(prefix, imageRef) + "@sha256:" + oci
		if rd, has := e.dockerInspectRepoDigests(ctx, ch, mirrorRef); has && repoDigestsContainDigest(rd, oci) {
			out.EffectiveRef, out.RepoDigests, out.ViaMirror = mirrorRef, rd, true
			return out, nil
		}
		pulled, perr := e.pullWithBackoff(ctx, ch, o, hr, s, mirrorRef)
		if perr == nil {
			if rd, has := e.dockerInspectRepoDigests(ctx, ch, mirrorRef); has && repoDigestsContainDigest(rd, oci) {
				out.EffectiveRef, out.RepoDigests, out.ViaMirror, out.Pulled = mirrorRef, rd, true, pulled
				return out, nil
			}
			log.Printf("[deploy] 订单 %d 主机 %d 步骤 %d 前缀源 %s 拉取后摘要不符，回退官方源", o.ID, hr.HostID, s.Seq, prefix)
		} else {
			log.Printf("[deploy] 订单 %d 主机 %d 步骤 %d 前缀源 %s 拉取失败（%v），回退官方源", o.ID, hr.HostID, s.Seq, prefix, perr)
		}
		out.FellBack = true
	}
	pulled, err := e.pullWithBackoff(ctx, ch, o, hr, s, officialRef)
	if err != nil {
		return nil, err
	}
	out.Pulled = pulled
	rd, has := e.dockerInspectRepoDigests(ctx, ch, officialRef)
	if !has {
		return nil, fmt.Errorf("镜像核验失败（pull 后 RepoDigests 仍不可读）")
	}
	if !repoDigestsContainDigest(rd, oci) {
		return nil, fmt.Errorf("镜像 RepoDigests 不含锁定摘要（%s…）——禁部署未锁定镜像", shortHash(oci))
	}
	out.RepoDigests = rd
	return out, nil
}

// pullWithBackoff 三档退避拉取单个引用（与原 image_fetch 同口径）。
func (e *Engine) pullWithBackoff(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	hr *model.HostRun, s *model.OrderStep, ref string) (bool, error) {
	var lastErr error
	for attempt, backoff := range append([]time.Duration{0}, retryBackoffs...) {
		if backoff > 0 {
			time.Sleep(backoff)
		}
		if ctx.Err() != nil {
			return false, fmt.Errorf("镜像拉取被取消: %w", ctx.Err())
		}
		if attempt > 0 {
			log.Printf("[deploy] 订单 %d 主机 %d 步骤 %d 镜像拉取第 %d 次重试（退避 %s）", o.ID, hr.HostID, s.Seq, attempt, backoff)
		}
		pr, err := ch.Run(ctx, "/usr/bin/docker pull "+ref, sshx.RunOpts{Timeout: dockerPullTimeout})
		if err == nil && pr.ExitCode == 0 {
			return true, nil
		}
		lastErr = fmt.Errorf("docker pull 非零: %s", errText(err, pr))
	}
	return false, lastErr
}

// effectiveImageRepo 从本台已成功的 image_fetch 步回执取实际生效仓库路径
// （render 渲染 compose 时用；无记录/解析失败回空=官方引用）。
func effectiveImageRepo(hr *model.HostRun, key string) string {
	for _, st := range hr.Steps {
		if st.Stage != model.StageImageFetch || st.ComponentKey != key || st.Status != model.StepSucceeded {
			continue
		}
		var d map[string]any
		if json.Unmarshal(st.Detail, &d) != nil {
			return ""
		}
		if eff, ok := d["effective_image"].(string); ok && eff != "" {
			if i := strings.Index(eff, "@sha256:"); i > 0 {
				return eff[:i]
			}
		}
		return ""
	}
	return ""
}
