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
    "export AINP_SANDBOX_API_BASE='" + quotedBase + "'",
    token
      ? "AINP_SANDBOX_RUNNER_TOKEN='" + token + "'"
      : "read -rsp '请输入节点密钥：' AINP_SANDBOX_RUNNER_TOKEN </dev/tty",
    'export AINP_SANDBOX_RUNNER_TOKEN',
    'exec ainp-sandbox-runner',
    'AINP_RUNNER'
  ].join('\n');
}
