#!/bin/sh
# 一键安装 ainp-sandbox-runner（节点服务账户下运行）。
# 二进制来源：默认同目录发布包 bin/；否则从 HTTPS Release 下载（默认 latest 固定地址+自动架构），
#   校验和自动拉同址 .sha256（无需手填），--bin-url/--bin-sha256 可覆盖/钉死。
# 凭据：优先环境变量 AINP_SANDBOX_RUNNER_TOKEN / _FILE（免交互）；否则交互引导输入并落私有 token 文件。
# --start 前台启动，其后未识别参数原样传给节点。
set -eu
umask 077

start=no
binurl=""
binsha=""
while [ $# -gt 0 ]; do
  case "$1" in
    --start) start=yes; shift ;;
    --bin-url) binurl=${2:-}; shift 2 ;;
    --bin-sha256) binsha=${2:-}; shift 2 ;;
    *) break ;;
  esac
done

dst=${AINP_SANDBOX_BIN_DIR:-"$HOME/.local/bin"}
state=${AINP_SANDBOX_STATE_DIR:-/var/lib/ainp-sandbox}
mkdir -p "$dst" "$state" || { echo "请为服务账户准备可写的安装目录与状态目录" >&2; exit 1; }

tmp=""
dl=""
trap 'rm -f "$tmp" "$dl"' EXIT
src=$(dirname "$0")/ainp-sandbox-runner
if [ ! -x "$src" ]; then
  # 无本地发布包：从 Release 下载。默认 latest 固定地址+自动架构；校验和自动拉同址 .sha256，无需手填。
  if [ -z "$binurl" ]; then
    case "$(uname -m)" in
      x86_64) arch=amd64 ;;
      aarch64|arm64) arch=arm64 ;;
      *) echo "不支持的架构 $(uname -m)，仅 linux amd64/arm64" >&2; exit 1 ;;
    esac
    binurl="${AINP_SANDBOX_RELEASE_BASE:-https://github.com/yzxingtu2026/ainp/releases/latest/download}/ainp-sandbox-runner-linux-$arch"
  fi
  case "$binurl" in https://*) ;; *) echo "二进制下载地址须为 HTTPS" >&2; exit 1 ;; esac
  if [ -z "$binsha" ]; then
    if ! shasum=$(curl -fsSL --retry 3 "$binurl.sha256"); then
      echo "校验和下载失败，请检查 Release 地址与网络" >&2; exit 1
    fi
    binsha=$(printf '%s' "$shasum" | awk '{print $1}')
    [ -n "$binsha" ] || { echo "Release 缺少 .sha256 校验文件，拒绝安装" >&2; exit 1; }
  fi
  dl=$(mktemp "$dst/.ainp-download.XXXXXX")
  src=$dl
  echo "正在下载节点二进制…" >&2
  curl -fsSL --retry 3 -o "$src" "$binurl" || { echo "二进制下载失败，请检查 Release 地址与网络" >&2; exit 1; }
  got=$(sha256sum "$src" | awk '{print $1}')
  [ "$got" = "$binsha" ] || { echo "二进制 SHA256 校验失败，拒绝安装" >&2; exit 1; }
fi

if ! cmp -s "$src" "$dst/ainp-sandbox-runner"; then
  tmp=$(mktemp "$dst/.ainp-runner.XXXXXX")
  install -m 0755 "$src" "$tmp"
  mv -f "$tmp" "$dst/ainp-sandbox-runner"
  tmp=""
fi
echo "节点已安装到 $dst/ainp-sandbox-runner"

# 节点配置（host url / rootfs 地址 / rootfs 校验和）：env 注入优先，其次复用私有配置，否则交互引导并落盘。
envfile="$state/node.env"
read_cfg() { sed -n "s/^$1=//p" "$envfile" | head -1; }
env_api=${AINP_SANDBOX_API_BASE:-}
env_url=${AINP_SANDBOX_ROOTFS_URL:-}
env_sha=${AINP_SANDBOX_ROOTFS_SHA256:-}
if [ -f "$envfile" ]; then
  [ -n "$env_api" ] || AINP_SANDBOX_API_BASE=$(read_cfg AINP_SANDBOX_API_BASE)
  [ -n "$env_url" ] || AINP_SANDBOX_ROOTFS_URL=$(read_cfg AINP_SANDBOX_ROOTFS_URL)
  [ -n "$env_sha" ] || AINP_SANDBOX_ROOTFS_SHA256=$(read_cfg AINP_SANDBOX_ROOTFS_SHA256)
fi
ask() { # $1=变量名 $2=提示语；读入全局 REPLY
  printf '%s' "$2" >&2
  if ! IFS= read -r REPLY </dev/tty 2>/dev/null; then
    echo "无交互终端或读取失败，请设置 $1 后重试" >&2
    exit 1
  fi
}
if [ -z "${AINP_SANDBOX_API_BASE:-}" ]; then
  ask AINP_SANDBOX_API_BASE "请输入平台地址 AINP_SANDBOX_API_BASE（HTTPS，如 https://ainp.example.com）："
  AINP_SANDBOX_API_BASE=$REPLY
fi
case "$AINP_SANDBOX_API_BASE" in
  https://*|http://127.0.0.1*|http://localhost*) ;;
  *) echo "平台地址须为 HTTPS（夹具允许回环 HTTP）" >&2; exit 1 ;;
esac
if [ -z "${AINP_SANDBOX_ROOTFS_URL:-}" ]; then
  ask AINP_SANDBOX_ROOTFS_URL "请输入 rootfs 压缩包地址 AINP_SANDBOX_ROOTFS_URL（HTTPS）："
  AINP_SANDBOX_ROOTFS_URL=$REPLY
fi
case "$AINP_SANDBOX_ROOTFS_URL" in
  https://*|http://127.0.0.1*|http://localhost*) ;;
  *) echo "rootfs 地址须为 HTTPS（夹具允许回环 HTTP）" >&2; exit 1 ;;
esac
if [ -z "${AINP_SANDBOX_ROOTFS_SHA256:-}" ]; then
  ask AINP_SANDBOX_ROOTFS_SHA256 "请输入 rootfs 的 64 位小写 SHA256："
  AINP_SANDBOX_ROOTFS_SHA256=$REPLY
fi
printf '%s' "$AINP_SANDBOX_ROOTFS_SHA256" | grep -Eq '^[0-9a-f]{64}$' || { echo "rootfs SHA256 须为 64 位小写十六进制" >&2; exit 1; }
tmpenv=$(mktemp "$state/.node.env.XXXXXX")
{
  printf 'AINP_SANDBOX_API_BASE=%s\n' "$AINP_SANDBOX_API_BASE"
  printf 'AINP_SANDBOX_ROOTFS_URL=%s\n' "$AINP_SANDBOX_ROOTFS_URL"
  printf 'AINP_SANDBOX_ROOTFS_SHA256=%s\n' "$AINP_SANDBOX_ROOTFS_SHA256"
} > "$tmpenv"
chmod 0400 "$tmpenv"
mv -f "$tmpenv" "$envfile"
export AINP_SANDBOX_API_BASE AINP_SANDBOX_ROOTFS_URL AINP_SANDBOX_ROOTFS_SHA256

# 凭据：env 注入免交互；否则交互引导，落 0400 私有文件供 --start 与后续服务复用。
tokenfile="$state/runner-token"
if [ -n "${AINP_SANDBOX_RUNNER_TOKEN:-}" ]; then
  :
elif [ -n "${AINP_SANDBOX_RUNNER_TOKEN_FILE:-}" ]; then
  :
elif [ -f "$tokenfile" ]; then
  export AINP_SANDBOX_RUNNER_TOKEN_FILE="$tokenfile"
else
  echo "请输入节点 token（管理页「AI运行器」领取，sr_ 开头；输入不回显）：" >&2
  stty -echo 2>/dev/null || true
  if ! IFS= read -r token </dev/tty 2>/dev/null; then
    stty echo 2>/dev/null || true
    echo "无交互终端或读取失败，请设置 AINP_SANDBOX_RUNNER_TOKEN 或 _FILE 后重试" >&2
    exit 1
  fi
  stty echo 2>/dev/null || true
  echo >&2
  case "$token" in
    sr_*) ;;
    *) echo "token 须以 sr_ 开头，请重新运行安装" >&2; exit 1 ;;
  esac
  printf '%s' "$token" > "$tokenfile"
  chmod 0400 "$tokenfile"
  unset token
  export AINP_SANDBOX_RUNNER_TOKEN_FILE="$tokenfile"
  echo "token 已保存到 $tokenfile（0400）" >&2
fi

if [ "$start" = yes ]; then
  exec "$dst/ainp-sandbox-runner" "$@"
fi