#!/usr/bin/env bash
# docker-mirror-setup.sh —— 存量机 Docker 一键换源（平台自研，替代第三方换源工具）。
#
# 做什么：把国内双源（与平台装 Docker 时下发的 daemon.json 同款、试验台
# 实测在用）合并进 /etc/docker/daemon.json 的 registry-mirrors，保留其余既有
# 配置键；改前自动备份；重启 docker 生效；最后用 docker info 回读验证。
#
# 用法（root）：bash docker-mirror-setup.sh [--no-restart]
#   --no-restart  只写配置不重启（重启会短暂中断该机全部容器，自行择时重启）
#
# 幂等：已含双源时不重复写、不重启，直接报已就绪。
set -euo pipefail

MIRRORS=("https://docker.m.daocloud.io" "https://docker.1ms.run")
DAEMON_JSON="/etc/docker/daemon.json"
RESTART=1
[ "${1:-}" = "--no-restart" ] && RESTART=0

[ "$(id -u)" = "0" ] || { echo "需 root 运行" >&2; exit 1; }
command -v docker >/dev/null || { echo "本机未装 Docker，先经平台安装" >&2; exit 1; }
command -v python3 >/dev/null || { echo "需 python3 做 JSON 合并" >&2; exit 1; }

mkdir -p /etc/docker
[ -f "$DAEMON_JSON" ] || echo '{}' > "$DAEMON_JSON"
cp -a "$DAEMON_JSON" "${DAEMON_JSON}.bak-$(date +%Y%m%d%H%M%S)"

CHANGED=$(python3 - "$DAEMON_JSON" "${MIRRORS[@]}" <<'PYEOF'
import json, sys
path, mirrors = sys.argv[1], sys.argv[2:]
with open(path) as f:
    cfg = json.load(f)
cur = cfg.get("registry-mirrors") or []
merged = list(dict.fromkeys(mirrors + [m for m in cur if m not in mirrors]))
if merged == cur:
    print("0")
else:
    cfg["registry-mirrors"] = merged
    with open(path, "w") as f:
        json.dump(cfg, f, indent=2)
        f.write("\n")
    print("1")
PYEOF
)

if [ "$CHANGED" = "0" ]; then
  echo "registry-mirrors 已含平台双源，无需变更：$(tr -d '\n ' < "$DAEMON_JSON")"
else
  echo "已写入双源（改前原件已备份为 daemon.json.bak-*）：${MIRRORS[*]}"
fi

if [ "$RESTART" = "1" ] && [ "$CHANGED" = "1" ]; then
  systemctl restart docker
  echo "docker 已重启"
fi

if docker info 2>/dev/null | grep -q "docker.m.daocloud.io"; then
  echo "验证通过：docker info 已载入镜像加速源"
else
  if [ "$RESTART" = "0" ]; then
    echo "配置已写，待重启 docker 后生效（本次按 --no-restart 未重启）"
  else
    echo "验证失败：docker info 未见加速源，请检查 daemon.json 与 docker 服务日志" >&2
    exit 1
  fi
fi
