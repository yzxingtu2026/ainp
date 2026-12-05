"""Test-only Docker fixture networking, portable across host runners and containerized CI jobs.

容器化 job 里宿主 Docker daemon 看不到 job 的 /tmp 与 loopback 端口：临时目录须落在
与宿主同路径共享的工作区，nginx 夹具加入 job 网络并按容器名访问，回指测试进程用 job 容器 IP。
"""
import os
import socket
import subprocess
import tempfile
from pathlib import Path


def job_endpoint():
    if not (os.path.exists("/.dockerenv") or os.path.exists("/run/.containerenv")):
        return None
    output = subprocess.check_output(
        ["docker", "inspect", socket.gethostname(), "-f",
         "{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{$v.IPAddress}}{{end}}"],
        text=True).strip()
    network, _, address = output.partition(" ")
    return (network, address) if network and address else None


def fixture_dir(root):
    job = job_endpoint()
    if job:
        base = Path(root) / ".docker-fixture-tmp"
        base.mkdir(exist_ok=True)
        return tempfile.TemporaryDirectory(dir=base)
    return tempfile.TemporaryDirectory()


def run_network(container, port):
    """Return (docker run args, client host, client port); no host port publishing in jobs."""
    job = job_endpoint()
    if job:
        return ["--network", job[0]], container, port
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        published = probe.getsockname()[1]
    return ["-p", f"127.0.0.1:{published}:{port}"], "127.0.0.1", published


def host_alias(alias):
    job = job_endpoint()
    return ["--add-host", f"{alias}:{job[1] if job else 'host-gateway'}"]