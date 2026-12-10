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
if [ -n "$binsha" ]; then
  printf '%s' "$binsha" | grep -Eq '^[0-9a-f]{64}$' || { echo "二进制 SHA256 须为 64 位小写十六进制" >&2; exit 1; }
fi
explicit_download=no
[ -z "$binurl$binsha" ] || explicit_download=yes

dst=${AINP_SANDBOX_BIN_DIR:-"$HOME/.local/bin"}
state=${AINP_SANDBOX_STATE_DIR:-/var/lib/ainp-sandbox}
mkdir -p "$dst" "$state" || { echo "请为服务账户准备可写的安装目录与状态目录" >&2; exit 1; }

tmp=""
dl=""
tty_state=""
cleanup() {
  if [ -n "$tty_state" ]; then stty "$tty_state" </dev/tty 2>/dev/null || true; fi
  rm -f "$tmp" "$dl"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
case "$0" in */*) src=$(dirname "$0")/ainp-sandbox-runner ;; *) src="" ;; esac
if [ "$explicit_download" = yes ] || [ -z "$src" ] || [ ! -x "$src" ]; then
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
    if ! shasum=$(curl -4 -fsSL --retry 3 --max-time 300 "$binurl.sha256"); then
      echo "校验和下载失败，请检查 Release 地址与网络" >&2; exit 1
    fi
    binsha=$(printf '%s' "$shasum" | awk '{print $1}')
    [ -n "$binsha" ] || { echo "Release 缺少 .sha256 校验文件，拒绝安装" >&2; exit 1; }
  fi
  dl=$(mktemp "$dst/.ainp-download.XXXXXX")
  src=$dl
  echo "正在下载节点二进制…" >&2
  curl -4 -fsSL --retry 3 --max-time 300 -o "$src" "$binurl" || { echo "二进制下载失败，请检查 Release 地址与网络" >&2; exit 1; }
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
if [ -n "$dl" ]; then rm -f "$dl"; dl=""; fi

# 节点配置：host url 交互引导（env 优先）；rootfs 默认自动从镜像源构造，URL+SHA 为可选集中式覆盖。
envfile="$state/node.env"
read_cfg() { sed -n "s/^$1=//p" "$envfile" | head -1; }
env_api=${AINP_SANDBOX_API_BASE:-}
env_dir=${AINP_SANDBOX_ROOTFS_DIR:-}
env_url=${AINP_SANDBOX_ROOTFS_URL:-}
env_sha=${AINP_SANDBOX_ROOTFS_SHA256:-}
if [ -f "$envfile" ]; then
  [ -n "$env_api" ] || AINP_SANDBOX_API_BASE=$(read_cfg AINP_SANDBOX_API_BASE)
  [ -n "$env_dir" ] || AINP_SANDBOX_ROOTFS_DIR=$(read_cfg AINP_SANDBOX_ROOTFS_DIR)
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
valid_url() {
  case "$1" in *[[:space:]]*) return 1 ;; https://?*) return 0 ;; esac
  printf '%s' "$1" | grep -Eq '^http://(127[.]0[.]0[.]1|localhost)(:[0-9]{1,5})?([/?#]|$)'
}
if [ -z "${AINP_SANDBOX_API_BASE:-}" ]; then
  ask AINP_SANDBOX_API_BASE "请输入平台地址 AINP_SANDBOX_API_BASE（HTTPS，如 https://ainp.example.com）："
  AINP_SANDBOX_API_BASE=$REPLY
fi
valid_url "$AINP_SANDBOX_API_BASE" || { echo "平台地址须为 HTTPS（夹具允许回环 HTTP）" >&2; exit 1; }
if [ -n "${AINP_SANDBOX_ROOTFS_URL:-}" ]; then
  # 集中式覆盖：URL+SHA 须成对提供，节点自行下载校验。
  [ -n "${AINP_SANDBOX_ROOTFS_SHA256:-}" ] || { echo "集中式 rootfs 须同时提供 AINP_SANDBOX_ROOTFS_SHA256" >&2; exit 1; }
  valid_url "$AINP_SANDBOX_ROOTFS_URL" || { echo "rootfs 地址须为 HTTPS（夹具允许回环 HTTP）" >&2; exit 1; }
  printf '%s' "$AINP_SANDBOX_ROOTFS_SHA256" | grep -Eq '^[0-9a-f]{64}$' || { echo "rootfs SHA256 须为 64 位小写十六进制" >&2; exit 1; }
  unset AINP_SANDBOX_ROOTFS_DIR
elif [ -z "${AINP_SANDBOX_ROOTFS_DIR:-}" ] || [ ! -e "${AINP_SANDBOX_ROOTFS_DIR}/bin/sh" ]; then
  # 默认：自动从官方/镜像源拉取工具链构造本地 rootfs（无需手填地址）。
  builder=$(dirname "$0")/build-sandbox-rootfs.sh
  if [ ! -f "$builder" ]; then
    builder=$state/build-sandbox-rootfs.sh
    curl -4 -fsSL --retry 3 --max-time 300 -o "$builder" "${AINP_SANDBOX_RELEASE_BASE:-https://github.com/yzxingtu2026/ainp/releases/latest/download}/build-sandbox-rootfs.sh" \
      || { echo "rootfs 构造脚本下载失败，请检查 Release 地址与网络" >&2; exit 1; }
  fi
  AINP_SANDBOX_ROOTFS_DIR="$state/rootfs"
  sh "$builder" "$AINP_SANDBOX_ROOTFS_DIR" || { echo "rootfs 构造失败，可设 AINP_ROOTFS_APT_MIRROR/NODE_MIRROR 换源后重试" >&2; exit 1; }
  unset AINP_SANDBOX_ROOTFS_URL AINP_SANDBOX_ROOTFS_SHA256
fi
tmpenv=$(mktemp "$state/.node.env.XXXXXX")
{
  printf 'AINP_SANDBOX_API_BASE=%s\n' "$AINP_SANDBOX_API_BASE"
  printf 'AINP_SANDBOX_ROOTFS_DIR=%s\n' "${AINP_SANDBOX_ROOTFS_DIR:-}"
  printf 'AINP_SANDBOX_ROOTFS_URL=%s\n' "${AINP_SANDBOX_ROOTFS_URL:-}"
  printf 'AINP_SANDBOX_ROOTFS_SHA256=%s\n' "${AINP_SANDBOX_ROOTFS_SHA256:-}"
} > "$tmpenv"
chmod 0400 "$tmpenv"
mv -f "$tmpenv" "$envfile"
export AINP_SANDBOX_API_BASE
if [ -n "${AINP_SANDBOX_ROOTFS_DIR:-}" ]; then export AINP_SANDBOX_ROOTFS_DIR; fi
if [ -n "${AINP_SANDBOX_ROOTFS_URL:-}" ]; then export AINP_SANDBOX_ROOTFS_URL AINP_SANDBOX_ROOTFS_SHA256; fi

# 凭据：env 注入免交互；否则交互引导，落 0400 私有文件供 --start 与后续服务复用。
tokenfile="$state/runner-token"
valid_token() { printf '%s' "$1" | grep -Eq '^sr_[A-Za-z0-9_-]{43}$'; }
if [ -n "${AINP_SANDBOX_RUNNER_TOKEN:-}" ]; then
  valid_token "$AINP_SANDBOX_RUNNER_TOKEN" || { echo "token 须为 46 字符的 sr_ 凭据" >&2; exit 1; }
elif [ -n "${AINP_SANDBOX_RUNNER_TOKEN_FILE:-}" ]; then
  valid_token "$(cat "$AINP_SANDBOX_RUNNER_TOKEN_FILE")" || { echo "token 文件内容无效" >&2; exit 1; }
elif [ -f "$tokenfile" ]; then
  valid_token "$(cat "$tokenfile")" || { echo "已保存的 token 无效" >&2; exit 1; }
  export AINP_SANDBOX_RUNNER_TOKEN_FILE="$tokenfile"
else
  echo "请输入节点 token（管理页「AI运行器」领取，sr_ 开头；输入不回显）：" >&2
  tty_state=$(stty -g </dev/tty 2>/dev/null) || { echo "无法关闭终端回显，请设置 token 环境变量后重试" >&2; exit 1; }
  stty -echo </dev/tty 2>/dev/null || { echo "无法关闭终端回显，请设置 token 环境变量后重试" >&2; exit 1; }
  if ! IFS= read -r token </dev/tty 2>/dev/null; then
    echo "无交互终端或读取失败，请设置 AINP_SANDBOX_RUNNER_TOKEN 或 _FILE 后重试" >&2
    exit 1
  fi
  stty "$tty_state" </dev/tty 2>/dev/null || true
  tty_state=""
  echo >&2
  valid_token "$token" || { echo "token 须为 46 字符的 sr_ 凭据" >&2; exit 1; }
  printf '%s' "$token" > "$tokenfile"
  chmod 0400 "$tokenfile"
  unset token
  export AINP_SANDBOX_RUNNER_TOKEN_FILE="$tokenfile"
  echo "token 已保存到 $tokenfile（0400）" >&2
fi

if [ "$start" = yes ]; then
  exec "$dst/ainp-sandbox-runner" "$@"
fi
