#!/bin/sh
# 从官方/镜像源拉取工具链并解包构造 jail rootfs（无需宿主已装工具、无需 root）。
# 用法: sh build-sandbox-rootfs.sh <target-dir>
# 镜像源可用环境变量覆盖：AINP_ROOTFS_APT_MIRROR / AINP_ROOTFS_NODE_MIRROR / AINP_ROOTFS_NPM_REGISTRY。
set -eu
umask 022
target=${1:?用法: build-sandbox-rootfs.sh <target-dir>}
case "$(uname -m)" in
  x86_64) arch=amd64; nodearch=x64 ;;
  aarch64|arm64) arch=arm64; nodearch=arm64 ;;
  *) echo "不支持的架构 $(uname -m)" >&2; exit 1 ;;
esac
command -v apt-get >/dev/null && command -v dpkg-deb >/dev/null || { echo "构造 rootfs 需要 apt/dpkg（Debian/Ubuntu 节点）" >&2; exit 1; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/lists/partial" "$tmp/debs/partial" "$tmp/cache" "$target"

# apt 源：优先宿主已有 sources，否则按发行版选镜像（默认国内镜像，可覆盖为官方）。
. /etc/os-release
codename=${VERSION_CODENAME:-stable}
if [ -n "${AINP_ROOTFS_APT_MIRROR:-}" ]; then
  mirror=$AINP_ROOTFS_APT_MIRROR
elif [ "$ID" = ubuntu ]; then
  mirror=https://mirrors.aliyun.com/ubuntu
else
  mirror=https://mirrors.aliyun.com/debian
fi
case "$ID" in
  ubuntu) suites="$codename main restricted universe multiverse" ;;
  *) suites="$codename main" ;;
esac
printf 'deb %s %s\n' "$mirror" "$suites" > "$tmp/sources.list"
apt_opts="-o Dir::Etc::sourcelist=$tmp/sources.list -o Dir::Etc::sourceparts=- -o Dir::State::lists=$tmp/lists -o Dir::State::extended_states=$tmp/extended_states -o Dir::Cache::archives=$tmp/debs -o Dir::Cache=$tmp/cache -o Acquire::ForceIPv4=true -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30 -o Acquire::Retries=2"
echo "正在从 apt 镜像拉取工具链（$mirror $codename $arch）…" >&2
# shellcheck disable=SC2086
apt-get $apt_opts update >&2
# --print-uris 走模拟解析依赖，不取 dpkg 锁（免 root）；再自行下载 deb。
# shellcheck disable=SC2086
apt-get $apt_opts install --print-uris -y dash coreutils python3 python3-pip git curl ca-certificates > "$tmp/uris" 2>"$tmp/uris.err" \
  || { cat "$tmp/uris.err" >&2; echo "apt 依赖解析失败" >&2; exit 1; }
grep -E "^'(http|https)://" "$tmp/uris" | cut -d"'" -f2 > "$tmp/urls"
[ -s "$tmp/urls" ] || { echo "apt 未解析出任何 deb 地址" >&2; exit 1; }
while IFS= read -r url; do
  curl -4 -fsSL --retry 3 --max-time 300 -o "$tmp/debs/$(basename "$url")" "$url" \
    || { echo "deb 下载失败：$url" >&2; exit 1; }
done < "$tmp/urls"
for deb in "$tmp/debs"/*.deb; do
  dpkg-deb -x "$deb" "$tmp/root"
done
# deb 为 merged-usr 布局；rootfs 采用 bin/lib/lib64 顶层布局（与 jail 绑定契约一致）。
cp -a "$tmp/root/usr/." "$target/" 2>/dev/null || { echo "apt 解包失败" >&2; exit 1; }
rm -rf "$target/usr"
# TLS 信任锚：复用宿主已生成的 CA bundle（解引用为真实文件），供 jail 内 https 使用。
if [ -d /etc/ssl/certs ]; then
  mkdir -p "$target/etc/ssl"
  cp -aL /etc/ssl/certs "$target/etc/ssl/certs"
fi

# deb 解包不跑 postinst：补齐 sh / python3 入口符号链接。
if [ ! -e "$target/bin/sh" ] && [ -e "$target/bin/dash" ]; then ln -s dash "$target/bin/sh"; fi
if [ ! -e "$target/bin/python3" ]; then
  for py in "$target/bin"/python3.*; do
    [ -e "$py" ] && ln -s "$(basename "$py")" "$target/bin/python3" && break
  done
fi
# node + npm：官方/镜像 tarball。
nodemirror=${AINP_ROOTFS_NODE_MIRROR:-https://npmmirror.com/mirrors/node}
nodever=${AINP_ROOTFS_NODE_VERSION:-v22.14.0}
echo "正在拉取 node $nodever（$nodemirror）…" >&2
curl -4 -fsSL --retry 3 --max-time 300 -o "$tmp/node.tar.xz" "$nodemirror/$nodever/node-$nodever-linux-$nodearch.tar.xz" \
  || { echo "node 下载失败，可设 AINP_ROOTFS_NODE_MIRROR 换源" >&2; exit 1; }
tar -xJf "$tmp/node.tar.xz" -C "$tmp"
cp -a "$tmp/node-$nodever-linux-$nodearch/bin/." "$target/bin/"
cp -a "$tmp/node-$nodever-linux-$nodearch/lib/." "$target/lib/"

# pnpm：经 npm 镜像安装到 rootfs 前缀。
registry=${AINP_ROOTFS_NPM_REGISTRY:-https://registry.npmmirror.com}
echo "正在安装 pnpm（$registry）…" >&2
npm_config_registry="$registry" "$target/bin/node" "$target/lib/node_modules/npm/bin/npm-cli.js" \
  install -g pnpm --prefix "$target" >&2 || { echo "pnpm 安装失败，可设 AINP_ROOTFS_NPM_REGISTRY 换源" >&2; exit 1; }

# pip 入口（deb 提供 pip3）。
if [ -f "$target/bin/pip3" ] && [ ! -e "$target/bin/pip" ]; then
  printf '#!/bin/sh\nexec /bin/python3 -m pip "$@"\n' > "$target/bin/pip"
  chmod 0755 "$target/bin/pip"
fi
for t in sh python3 pip node npm pnpm git curl; do
  [ -e "$target/bin/$t" ] || { echo "rootfs 缺少入口 $t" >&2; exit 1; }
done
echo "rootfs 构造完成：$target" >&2