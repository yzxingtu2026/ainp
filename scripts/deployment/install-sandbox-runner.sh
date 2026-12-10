#!/bin/sh
# 在节点服务账户下，从已校验的发布目录安装。可用 --start 前台启动，其后的参数原样传给节点。
set -eu
umask 077
case "$#" in
  0) start=no ;;
  *) [ "$1" = --start ] || { echo "用法：install-sandbox-runner.sh [--start] [节点参数]" >&2; exit 2; }; start=yes; shift ;;
esac
src=$(dirname "$0")/ainp-sandbox-runner
dst=${AINP_SANDBOX_BIN_DIR:-"$HOME/.local/bin"}
state=${AINP_SANDBOX_STATE_DIR:-/var/lib/ainp-sandbox}
[ -x "$src" ] || { echo "请从已校验发布包的 bin 目录运行安装脚本" >&2; exit 1; }
mkdir -p "$dst" "$state" || { echo "请为服务账户准备可写的安装目录与状态目录" >&2; exit 1; }
if ! cmp -s "$src" "$dst/ainp-sandbox-runner"; then
  tmp=$(mktemp "$dst/.ainp-runner.XXXXXX")
  trap 'rm -f "$tmp"' EXIT
  install -m 0755 "$src" "$tmp"
  mv -f "$tmp" "$dst/ainp-sandbox-runner"
fi
echo "节点已安装到 $dst/ainp-sandbox-runner"
if [ "$start" = yes ]; then
  exec "$dst/ainp-sandbox-runner" "$@"
fi
