#!/bin/sh
# 一键安装 ainp-sandbox-runner（节点服务账户下运行）。
# 二进制来源：默认同目录发布包 bin/；或 --bin-url + --bin-sha256 从 HTTPS Release 下载并校验。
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
if [ -n "$binurl" ]; then
  case "$binurl" in https://*) ;; *) echo "二进制下载地址须为 HTTPS" >&2; exit 1 ;; esac
  [ -n "$binsha" ] || { echo "下载二进制须同时提供 --bin-sha256 校验和" >&2; exit 1; }
  dl=$(mktemp "$dst/.ainp-download.XXXXXX")
  src=$dl
  echo "正在下载节点二进制…" >&2
  curl -fsSL --retry 3 -o "$src" "$binurl" || { echo "二进制下载失败，请检查 Release 地址与网络" >&2; exit 1; }
  got=$(sha256sum "$src" | awk '{print $1}')
  [ "$got" = "$binsha" ] || { echo "二进制 SHA256 校验失败，拒绝安装" >&2; exit 1; }
elif [ ! -x "$src" ]; then
  echo "请从已校验发布包的 bin 目录运行，或用 --bin-url/--bin-sha256 指定 Release 下载" >&2
  exit 1
fi

if ! cmp -s "$src" "$dst/ainp-sandbox-runner"; then
  tmp=$(mktemp "$dst/.ainp-runner.XXXXXX")
  install -m 0755 "$src" "$tmp"
  mv -f "$tmp" "$dst/ainp-sandbox-runner"
  tmp=""
fi
echo "节点已安装到 $dst/ainp-sandbox-runner"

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