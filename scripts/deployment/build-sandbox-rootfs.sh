#!/bin/sh
# 从官方/镜像源拉取工具链并解包构造 jail rootfs（无需宿主已装工具、无需 root）。
# 用法: sh build-sandbox-rootfs.sh <target-dir>
# 镜像源可用环境变量覆盖：AINP_ROOTFS_APT_MIRROR / AINP_ROOTFS_NODE_MIRROR / AINP_ROOTFS_NPM_REGISTRY。
set -eu
umask 022
target=${1:?用法: build-sandbox-rootfs.sh <target-dir>}
case "$target" in /*) ;; *) echo "target 须为绝对路径" >&2; exit 1 ;; esac
if [ -L "$target" ]; then echo "target 不能是符号链接" >&2; exit 1; fi
target=$(realpath -m -- "$target")
final=$target
case "$target" in
  /|/bin|/sbin|/lib|/lib64|/usr|/etc|/var|/boot|/dev|/proc|/sys|/tmp|/root|/home|/opt|/run|/media|/mnt|/srv|/usr/*|/etc/*|/bin/*|/sbin/*|/lib/*|/lib64/*|/boot/*|/dev/*|/proc/*|/sys/*)
    echo "拒绝覆盖系统目录" >&2; exit 1 ;;
esac
case "$target" in *'/../'*|*'/./'*|*'/..'|*'/.'|*'//'*) echo "target 路径不能包含跳转" >&2; exit 1 ;; esac
if [ -e "$target" ] || [ -L "$target" ]; then
  [ -d "$target" ] && [ ! -L "$target" ] && [ -z "$(ls -A "$target")" ] || { echo "target 必须不存在或为空目录" >&2; exit 1; }
fi
case "$(uname -m)" in
  x86_64) arch=amd64; nodearch=x64 ;;
  aarch64|arm64) arch=arm64; nodearch=arm64 ;;
  *) echo "不支持的架构 $(uname -m)" >&2; exit 1 ;;
esac
command -v apt-get >/dev/null && command -v dpkg-deb >/dev/null || { echo "构造 rootfs 需要 apt/dpkg（Debian/Ubuntu 节点）" >&2; exit 1; }

tmp=$(mktemp -d)
stage=""
cleanup() {
  rm -rf "$tmp"
  [ -z "$stage" ] || rm -rf "$stage"
}
trap cleanup EXIT
mkdir -p "$tmp/lists/partial" "$tmp/debs/partial" "$tmp/cache" "$tmp/root" "$tmp/target"
: > "$tmp/status"

# apt 源：优先宿主已有 sources，否则按发行版选镜像（默认国内镜像，可覆盖为官方）。
. /etc/os-release
codename=${UBUNTU_CODENAME:-${VERSION_CODENAME:-stable}}
case " $ID ${ID_LIKE:-} " in
  *' ubuntu '*) ubuntu_like=yes ;;
  *) ubuntu_like=no ;;
esac
if [ -n "${AINP_ROOTFS_APT_MIRROR:-}" ]; then
  mirror=$AINP_ROOTFS_APT_MIRROR
elif [ "$ubuntu_like" = yes ]; then
  mirror=https://mirrors.aliyun.com/ubuntu
else
  mirror=https://mirrors.aliyun.com/debian
fi
case "$mirror" in https://*) ;; *) echo "apt 镜像地址须为 HTTPS" >&2; exit 1 ;; esac
if [ "$ubuntu_like" = yes ]; then
  suites="$codename main restricted universe multiverse"
else
  suites="$codename main"
fi
printf 'deb %s %s\n' "$mirror" "$suites" > "$tmp/sources.list"
apt_opts="-o Dir::Etc::sourcelist=$tmp/sources.list -o Dir::Etc::sourceparts=- -o Dir::State::lists=$tmp/lists -o Dir::State::status=$tmp/status -o Dir::State::extended_states=$tmp/extended_states -o Dir::Cache::archives=$tmp/debs -o Dir::Cache=$tmp/cache -o Acquire::ForceIPv4=true -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30 -o Acquire::Retries=2"
echo "正在从 apt 镜像拉取工具链（$mirror $codename $arch）…" >&2
# shellcheck disable=SC2086
apt-get $apt_opts update >&2
# --print-uris 走模拟解析依赖，不取 dpkg 锁（免 root）；再自行下载 deb。
# shellcheck disable=SC2086
apt-get $apt_opts install --print-uris --no-install-recommends -y dash coreutils python3 python3-pip git curl ca-certificates libstdc++6 libgcc-s1 > "$tmp/uris" 2>"$tmp/uris.err" \
  || { cat "$tmp/uris.err" >&2; echo "apt 依赖解析失败" >&2; exit 1; }
# apt --print-uris 在部分版本只输出 MD5Sum；SHA256 必须从已验签的 apt 索引按 Filename 精确匹配。
awk '/^\047https:\/\// {gsub(/^\047|\047$/, "", $1); print $1, $2}' "$tmp/uris" > "$tmp/urls"
expected=$(grep -Ec "^'(http|https)://" "$tmp/uris" || true)
actual=$(wc -l < "$tmp/urls")
[ "$actual" -gt 0 ] && [ "$actual" -eq "$expected" ] || { echo "apt 地址须为 HTTPS" >&2; exit 1; }
while read -r url filename; do
  pkg=${filename%%_*}
  indexed_filename=$(basename "${url%%\?*}")
  # shellcheck disable=SC2086
  digest=$(apt-cache $apt_opts show "$pkg" | awk -v encoded="$indexed_filename" '
    function hex(c) {return index("0123456789abcdef", tolower(c))-1}
    function decode(s, out,i,a,b) {
      for (i=1; i<=length(s); i++) {
        if (substr(s,i,1)=="%" && i+2<=length(s)) {
          a=hex(substr(s,i+1,1)); b=hex(substr(s,i+2,1))
          if (a>=0 && b>=0) {out=out sprintf("%c",a*16+b); i+=2; continue}
        }
        out=out substr(s,i,1)
      }
      return out
    }
    BEGIN {file=decode(encoded)}
    NF == 0 {matched=0}
    $1 == "Filename:" && substr($2, length($2)-length(file)) == "/" file {matched=1}
    matched && $1 == "SHA256:" {print $2; exit}
  ')
  [ ${#digest} -eq 64 ] || { echo "apt 索引缺少 $filename 的 SHA256" >&2; exit 1; }
  deb="$tmp/debs/$filename"
  curl -4 -fsSL --retry 3 --max-time 300 -o "$deb" "$url" \
    || { echo "deb 下载失败：$url" >&2; exit 1; }
  got=$(sha256sum "$deb" | cut -d' ' -f1)
  [ "$got" = "$digest" ] || { echo "deb SHA256 校验失败：$url" >&2; exit 1; }
done < "$tmp/urls"
set -- "$tmp/debs"/*.deb
[ -f "$1" ] || { echo "apt 未下载任何 deb" >&2; exit 1; }
for deb do
  dpkg-deb -x "$deb" "$tmp/root"
done
# jail 把本目录挂到 /usr，并将 /bin、/lib 等链接到 /usr 下。
# 同时接纳旧 Debian/Ubuntu 的顶层布局和 merged-usr 布局。
target=$tmp/target
[ -d "$tmp/root/usr" ] || { echo "apt 解包缺少 usr 目录" >&2; exit 1; }
cp -a "$tmp/root/usr/." "$target/"
for dir in bin sbin lib lib64; do
  if [ -d "$tmp/root/$dir" ]; then
    mkdir -p "$target/$dir"
    cp -a "$tmp/root/$dir/." "$target/$dir/"
  fi
done
# TLS 信任锚：复用宿主已生成的 CA bundle（解引用为真实文件），供 jail 内 https 使用。
if [ -d /etc/ssl/certs ]; then
  mkdir -p "$target/etc/ssl"
  cp -aL /etc/ssl/certs "$target/etc/ssl/certs"
fi
mkdir -p "$target/etc"
for cfg in resolv.conf hosts nsswitch.conf; do
  if [ -f "/etc/$cfg" ]; then
    cp -L "/etc/$cfg" "$target/etc/$cfg"
  fi
done

# deb 解包不跑 postinst：补齐 sh / python3 入口符号链接。
if [ ! -e "$target/bin/sh" ] && [ -e "$target/bin/dash" ]; then ln -s dash "$target/bin/sh"; fi
if [ ! -e "$target/bin/python3" ]; then
  for py in "$target/bin"/python3.*; do
    [ -e "$py" ] && ln -s "$(basename "$py")" "$target/bin/python3" && break
  done
fi
# node + npm：官方/镜像 tarball。
nodemirror=${AINP_ROOTFS_NODE_MIRROR:-https://npmmirror.com/mirrors/node}
case "$nodemirror" in https://*) ;; *) echo "node 镜像地址须为 HTTPS" >&2; exit 1 ;; esac
nodever=${AINP_ROOTFS_NODE_VERSION:-v22.14.0}
echo "正在拉取 node $nodever（$nodemirror）…" >&2
curl -4 -fsSL --retry 3 --max-time 300 -o "$tmp/node.tar.xz" "$nodemirror/$nodever/node-$nodever-linux-$nodearch.tar.xz" \
  || { echo "node 下载失败，可设 AINP_ROOTFS_NODE_MIRROR 换源" >&2; exit 1; }
curl -4 -fsSL --retry 3 --max-time 300 -o "$tmp/SHASUMS256.txt" "$nodemirror/$nodever/SHASUMS256.txt" \
  || { echo "node 校验清单下载失败" >&2; exit 1; }
nodefile="node-$nodever-linux-$nodearch.tar.xz"
expected=$(awk -v file="$nodefile" '$2 == file && $1 ~ /^[0-9a-fA-F]+$/ && length($1) == 64 {print $1}' "$tmp/SHASUMS256.txt")
[ -n "$expected" ] && [ "$(sha256sum "$tmp/node.tar.xz" | cut -d' ' -f1)" = "$expected" ] \
  || { echo "node SHA256 校验失败" >&2; exit 1; }
tar -xJf "$tmp/node.tar.xz" -C "$tmp"
cp -a "$tmp/node-$nodever-linux-$nodearch/bin/." "$target/bin/"
cp -a "$tmp/node-$nodever-linux-$nodearch/lib/." "$target/lib/"

# pnpm：经 npm 镜像安装到 rootfs 前缀。
registry=${AINP_ROOTFS_NPM_REGISTRY:-https://registry.npmmirror.com}
echo "正在安装 pnpm（$registry）…" >&2
# npm 生命周期脚本（含 pnpm postinstall）通过 PATH 查找 node；限本次调用可见，不污染其余步骤。
(
  PATH="$target/bin:$PATH" \
  npm_config_registry="$registry" \
  "$target/bin/node" "$target/lib/node_modules/npm/bin/npm-cli.js" \
    install -g pnpm --prefix "$target"
) >&2 || { echo "pnpm 安装失败，可设 AINP_ROOTFS_NPM_REGISTRY 换源" >&2; exit 1; }

# The builder is also distributed as a standalone release asset. Keep the
# dependency-free modules here so the pinned builder always installs both.
install_ainp_io() {
  mkdir -p "$target/lib/ainp"
  cat > "$target/lib/ainp/ainp_io.py" <<'PYTHON'
"""Workflow script input and JSON stdout."""
import json
import os
import sys

try:
    arguments = json.loads(os.environ["AINP_INPUT_JSON"])
    if not isinstance(arguments, dict):
        raise ValueError
except (KeyError, ValueError, RecursionError):
    raise ValueError("ainp_io: AINP_INPUT_JSON must contain a JSON object / 脚本入参必须是 JSON 对象") from None

input = arguments


def emit(obj):
    sys.stdout.write(json.dumps(obj, ensure_ascii=False, allow_nan=False, separators=(",", ":")) + "\n")
PYTHON
  cat > "$target/lib/ainp/ainp_io.js" <<'NODE'
'use strict';
let args;
try {
  args = JSON.parse(process.env.AINP_INPUT_JSON);
  if (!args || typeof args !== 'object' || Array.isArray(args)) throw new TypeError();
} catch {
  throw new TypeError('ainp_io: AINP_INPUT_JSON must contain a JSON object / 脚本入参必须是 JSON 对象');
}

function emit(obj) {
  const json = JSON.stringify(obj);
  if (json === undefined) throw new TypeError('ainp_io: emit requires a JSON value / 请输出 JSON 值');
  process.stdout.write(json + '\n');
}

module.exports = { arguments: args, input: args, emit };
NODE
}
install_ainp_io

# pip 入口（deb 提供 pip3）。
if [ -f "$target/bin/pip3" ] && [ ! -e "$target/bin/pip" ]; then
  printf '#!/bin/sh\nexec /bin/python3 -m pip "$@"\n' > "$target/bin/pip"
  chmod 0755 "$target/bin/pip"
fi
for t in sh python3 pip node npm pnpm git curl; do
  [ -e "$target/bin/$t" ] || { echo "rootfs 缺少入口 $t" >&2; exit 1; }
  if [ -L "$target/bin/$t" ]; then
    if [ "$t" = npm ]; then
      rm "$target/bin/npm"
      printf '#!/bin/sh\nexec /bin/node /usr/lib/node_modules/npm/bin/npm-cli.js "$@"\n' > "$target/bin/npm"
      chmod 0755 "$target/bin/npm"
    else
      cp -L "$target/bin/$t" "$tmp/$t.entry"
      chmod 0755 "$tmp/$t.entry"
      mv "$tmp/$t.entry" "$target/bin/$t"
    fi
  fi
done
mkdir -p "$(dirname "$final")"
if [ -e "$final" ]; then
  [ -d "$final" ] && [ ! -L "$final" ] && [ -z "$(ls -A "$final")" ] || { echo "target 在构造期间变为非空" >&2; exit 1; }
  rmdir "$final"
fi
# 先在同一文件系统落盘再原子改名，避免跨盘 mv 中断留下非空半成品 target。
stage=$(mktemp -d "$(dirname "$final")/.ainp-rootfs.XXXXXX") || { echo "无法创建 rootfs 暂存目录" >&2; exit 1; }
chmod 0755 "$stage"
cp -a "$target/." "$stage/" || { echo "rootfs 落盘失败" >&2; exit 1; }
mv "$stage" "$final" || { echo "rootfs 落盘失败" >&2; exit 1; }
stage=""
echo "rootfs 构造完成：$final" >&2
