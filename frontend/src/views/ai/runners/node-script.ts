// The binary and node-local provisioning are delivered by the runner package.
export function nodeScript(apiBase: string, token = '') {
  const url = new URL(apiBase);
  if (!['https:', 'http:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) {
    throw new Error('Invalid API base URL');
  }
  if (token && !/^sr_[A-Za-z0-9_-]{43}$/.test(token)) throw new Error('Invalid runner credential');
  const quotedBase = url.href.replace(/\/$/, '').replaceAll("'", "'\\''");
  return [
    "bash <<'AINP_RUNNER'",
    'set +x',
    'set -eu',
    "command -v ainp-sandbox-runner >/dev/null || { echo '请先安装 ainp-sandbox-runner 发布包' >&2; exit 1; }",
    'umask 077',
    'lockdir="${XDG_RUNTIME_DIR:-$HOME/.local/state}/ainp-runner"',
    'mkdir -p "$lockdir"',
    'exec 9>"$lockdir/node.lock"',
    "flock -n 9 || { echo '此账号的节点已启动'; exit 0; }",
    // 复用安装器落盘的 rootfs 配置（env 注入优先），管理页只负责地址与凭据。
    'state="${AINP_SANDBOX_STATE_DIR:-/var/lib/ainp-sandbox}"',
    'if [ -f "$state/node.env" ]; then',
    '  [ -n "${AINP_SANDBOX_ROOTFS_DIR:-}" ] || export AINP_SANDBOX_ROOTFS_DIR="$(grep ^AINP_SANDBOX_ROOTFS_DIR= "$state/node.env" | head -1 | cut -d= -f2-)"',
    '  [ -n "${AINP_SANDBOX_ROOTFS_URL:-}" ] || export AINP_SANDBOX_ROOTFS_URL="$(grep ^AINP_SANDBOX_ROOTFS_URL= "$state/node.env" | head -1 | cut -d= -f2-)"',
    '  [ -n "${AINP_SANDBOX_ROOTFS_SHA256:-}" ] || export AINP_SANDBOX_ROOTFS_SHA256="$(grep ^AINP_SANDBOX_ROOTFS_SHA256= "$state/node.env" | head -1 | cut -d= -f2-)"',
    'fi',
    "export AINP_SANDBOX_API_BASE='" + quotedBase + "'",
    // 环境变量注入优先（免交互）；否则用页面领取的明文或交互引导输入。
    'if [ -n "${AINP_SANDBOX_RUNNER_TOKEN:-}" ]; then',
    'export AINP_SANDBOX_RUNNER_TOKEN',
    'elif [ -n "${AINP_SANDBOX_RUNNER_TOKEN_FILE:-}" ]; then',
    'export AINP_SANDBOX_RUNNER_TOKEN_FILE',
    'else',
    token
      ? "AINP_SANDBOX_RUNNER_TOKEN='" + token + "'"
      : "read -rsp '请输入节点密钥：' AINP_SANDBOX_RUNNER_TOKEN </dev/tty",
    'export AINP_SANDBOX_RUNNER_TOKEN',
    'fi',
    '# 可选环境标签：按节点实际环境在下一行末尾追加 --labels "cuda12.4.1,playwright"；不填则不声明标签。',
    'exec ainp-sandbox-runner',
    'AINP_RUNNER'
  ].join('\n');
}
