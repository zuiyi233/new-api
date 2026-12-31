#!/usr/bin/env python3
"""Controlled cutover image build and staging helper.

Commands:
  build             Export a clean git tree, inject VERSION, build the fixed tag.
  save-tar          Save a local Docker image as gzip tar and print its sha256.
  check-nodes       Read-only inspection of the five production nodes.
  distribute-only   Upload a tar, docker load it, and verify sha256/image ID.

This script never recreates, stops, or restarts containers.
"""
from __future__ import annotations

import argparse
import gzip
import hashlib
import io
import json
import os
import shlex
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
# Never default to a historical release tag: overwrite of :ext-rc53-06d1b71de.2 or :deploy
# would make rollback tags unreliable. Default is computed from short git sha in build/distribute.
DEFAULT_TAG = ""
DEFAULT_BUN_REGISTRY = "https://registry.npmmirror.com"
DEFAULT_VERSION_PREFIX = "rc53-local"

NODES = {
    "161": {
        "ssh": "zuiyi-server",
        "container": "new-api-master",
        "workdir": "/opt/stacks/new-api-custom",
        "compose": "docker-compose.runtime.yml",
        "service": "new-api",
    },
    "162": {
        "ssh": "zuiyi-server-2",
        "container": "new-api-slave",
        "workdir": "/opt/stacks/newapi-deps-162",
        "compose": "docker-compose.newapi-slave.yml",
        "service": "new-api-slave",
        "needs_sudo": True,
    },
    "31": {
        "ssh": "zuiyi-server-3",
        "container": "new-api-31",
        "workdir": "/opt/stacks/newapi-31",
        "compose": "docker-compose.yml",
        "service": "new-api-31",
    },
    "25g": {
        "ssh": "zuiyi-server-7",
        "container": "new-api-25g-slave",
        "workdir": "/opt/stacks/new-api-25g-slave",
        "compose": "docker-compose.25g-slave.yml",
        "service": "new-api-25g-slave",
    },
    "tokyo": {
        "ssh": "zuiyi-tokyo",
        "container": "new-api-tokyo-slave",
        "workdir": "/opt/stacks/new-api-tokyo-slave",
        "compose": "docker-compose.tokyo-slave.yml",
        "service": "new-api-tokyo-slave",
    },
}

PROD_NODES = ("161", "162", "31", "25g", "tokyo")

VERIFY_NODE = {
    "ssh": "zuiyi-server",
    "container": "newapi-verify-app-20260518-224155",
    "workdir": "/opt/stacks/newapi-verify-31-20260518-224155",
    "compose": "docker-compose.yml",
    "service": "verify-app",
}

ALL_NODES = {**NODES, "161-verify": VERIFY_NODE}


def run(
    cmd: list[str],
    cwd: Path | None = None,
    input_bytes: bytes | None = None,
    timeout: int | None = 300,
) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        cmd,
        cwd=str(cwd) if cwd else None,
        input=input_bytes,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=timeout,
    )


def require_ok(proc: subprocess.CompletedProcess[str], label: str) -> str:
    if proc.returncode != 0:
        raise RuntimeError(
            f"{label} failed (exit {proc.returncode})\nstdout:\n{proc.stdout}\nstderr:\n{proc.stderr}"
        )
    return proc.stdout.strip()


def node_password(node: str) -> str:
    if not ALL_NODES[node].get("needs_sudo"):
        return ""
    password = os.environ.get("NODE_162_SUDO_PASSWORD", "")
    if not password:
        raise RuntimeError(f"NODE_162_SUDO_PASSWORD is required for node {node} sudo commands")
    return password


def run_remote(node: str, cmd: str, use_sudo: bool = False, timeout: int = 300) -> str:
    info = ALL_NODES[node]
    ssh_cmd = [
        "ssh",
        "-o",
        "BatchMode=yes",
        "-o",
        "ConnectTimeout=20",
        "-o",
        "StrictHostKeyChecking=accept-new",
        info["ssh"],
    ]
    input_bytes = None
    if use_sudo and info.get("needs_sudo"):
        # Feed sudo password via stdin; never place it in argv.
        remote_cmd = f"sudo -S -p '' sh -c {shlex.quote(cmd)}"
        input_bytes = (node_password(node) + "\n").encode("utf-8")
    else:
        remote_cmd = cmd
    proc = subprocess.run(
        ssh_cmd + [remote_cmd],
        input=input_bytes,
        capture_output=True,
        timeout=timeout,
    )
    stdout = proc.stdout.decode("utf-8", "replace")
    stderr = proc.stderr.decode("utf-8", "replace")
    if proc.returncode != 0:
        raise RuntimeError(f"remote command failed on {node} (exit {proc.returncode}): {cmd}\n{stdout}\n{stderr}")
    return stdout


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def default_tag_for_short(short: str) -> str:
    return f"new-api-local:{DEFAULT_VERSION_PREFIX}.{short}"


def export_clean_tree(commit: str, export_dir: Path) -> tuple[str, str]:
    sha = require_ok(run(["git", "rev-parse", "--verify", f"{commit}^{{commit}}"], cwd=ROOT, timeout=30), f"resolve {commit}")
    short = require_ok(run(["git", "rev-parse", "--short=7", sha], cwd=ROOT, timeout=30), "short sha")
    export_dir = Path(os.path.abspath(str(export_dir)))
    root_resolved = ROOT.resolve()
    if export_dir == root_resolved or root_resolved in export_dir.parents:
        raise RuntimeError(f"refusing export_dir inside repository ({export_dir}); choose a temp directory outside repo")
    proc = subprocess.run(["git", "archive", "--format=tar", sha], cwd=str(ROOT), capture_output=True, timeout=120)
    if proc.returncode != 0:
        raise RuntimeError(f"git archive failed: {proc.stderr.decode('utf-8', 'replace')}")
    if export_dir.exists():
        shutil.rmtree(export_dir)
    export_dir.mkdir(parents=True)
    with tarfile.open(fileobj=io.BytesIO(proc.stdout)) as tf:
        try:
            tf.extractall(export_dir, filter="data")
        except TypeError:
            tf.extractall(export_dir)
    return sha, short


def cmd_build(args: argparse.Namespace) -> int:
    export_dir = Path(args.export_dir) if args.export_dir else Path(tempfile.mkdtemp(prefix="newapi-build-"))
    sha, short = export_clean_tree(args.commit, export_dir)
    version = args.version or f"{DEFAULT_VERSION_PREFIX}.{short}"
    (export_dir / "VERSION").write_text(version, encoding="utf-8")
    if (export_dir / "build-artifacts").exists() or (export_dir / "tmp").exists():
        raise RuntimeError("clean export unexpectedly contains build-artifacts or tmp")
    tag = args.tag or default_tag_for_short(short)
    build_cmd = [
        "docker",
        "build",
        "--platform",
        "linux/amd64",
        "-t",
        tag,
        "--build-arg",
        f"BUN_REGISTRY={args.bun_registry}",
        ".",
    ]
    started = time.time()
    print(f"building {tag} from {sha} (version={version}) in {export_dir}", flush=True)
    proc = subprocess.run(build_cmd, cwd=str(export_dir))
    if proc.returncode != 0:
        raise RuntimeError(f"docker build failed (exit {proc.returncode})")
    duration = round(time.time() - started, 2)
    inspect = require_ok(
        run(["docker", "image", "inspect", "--format", "{{.Id}}|{{.Size}}", tag]),
        "docker image inspect",
    )
    image_id, size_text = inspect.split("|", 1)
    version_proc = run(["docker", "run", "--rm", tag, "--version"])
    version_output = (version_proc.stdout + version_proc.stderr).strip()
    if version_proc.returncode != 0 or version not in version_output:
        raise RuntimeError(
            f"image --version check failed: rc={version_proc.returncode} output={version_output!r} expected={version!r}"
        )
    record = {
        "tag": tag,
        "version": version,
        "commit": sha,
        "short_commit": short,
        "image_id": image_id,
        "size_bytes": int(size_text),
        "build_seconds": duration,
        "export_dir": str(export_dir),
        "version_output": version_output,
        "built_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
    }
    record_path = Path(args.record) if args.record else ROOT / "build-artifacts" / f"cutover-build-{tag.replace(':', '_').replace('/', '_')}.json"
    if not record_path.is_absolute():
        record_path = ROOT / record_path
    record_path.parent.mkdir(parents=True, exist_ok=True)
    record_path.write_text(json.dumps(record, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(record, ensure_ascii=False, indent=2))
    return 0


def cmd_save_tar(args: argparse.Namespace) -> int:
    tag = args.tag
    if not tag:
        raise RuntimeError("save-tar requires explicit --tag (no implicit historical default)")
    out = Path(args.output)
    out.parent.mkdir(parents=True, exist_ok=True)
    image_id = require_ok(run(["docker", "image", "inspect", "--format", "{{.Id}}", tag]), "docker image inspect")
    proc = subprocess.Popen(["docker", "save", tag], stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    assert proc.stdout is not None
    with gzip.open(out, "wb", compresslevel=6) as gz:
        shutil.copyfileobj(proc.stdout, gz)
    stderr = proc.stderr.read().decode("utf-8", "replace") if proc.stderr else ""
    rc = proc.wait()
    if rc != 0:
        raise RuntimeError(f"docker save failed (exit {rc}): {stderr}")
    digest = sha256_file(out)
    sha_path = Path(str(out) + ".sha256")
    sha_path.write_text(f"{digest}  {out.name}\n", encoding="utf-8")
    record = {
        "tag": tag,
        "image_id": image_id,
        "tar": str(out),
        "size_bytes": out.stat().st_size,
        "sha256": digest,
    }
    print(json.dumps(record, ensure_ascii=False, indent=2))
    return 0


def cmd_check_nodes(args: argparse.Namespace) -> int:
    nodes = [n.strip() for n in args.nodes.split(",") if n.strip()]
    result: dict[str, object] = {}
    for node in nodes:
        if node not in ALL_NODES:
            raise RuntimeError(f"unknown node: {node}")
        info = ALL_NODES[node]
        container = info["container"]
        script = f"""
set +e
echo "==IMAGE=="
docker inspect --format '{{{{.Image}}}}' {shlex.quote(container)}
echo "==ENV=="
docker inspect --format '{{{{range .Config.Env}}}}{{{{println .}}}}{{{{end}}}}' {shlex.quote(container)} | grep -E '^(NODE_TYPE|NODE_NAME|BATCH_UPDATE_ENABLED|BATCH_UPDATE_INTERVAL|SHUTDOWN_TIMEOUT_SECONDS)=' || true
echo "==LABELS=="
docker inspect --format '{{{{index .Config.Labels "com.docker.compose.project.working_dir"}}}}|{{{{index .Config.Labels "com.docker.compose.project.config_files"}}}}|{{{{index .Config.Labels "com.docker.compose.service"}}}}' {shlex.quote(container)}
echo "==STATE=="
docker inspect --format '{{{{.State.Status}}}}|{{{{.State.Health.Status}}}}|{{{{.Config.Image}}}}' {shlex.quote(container)}
echo "==DISK=="
df -h / /var/lib/docker 2>/dev/null | tail -n +1
"""
        if node == "tokyo":
            script += """
echo "==NGINX=="
sha256sum /etc/nginx/conf.d/miaowu_tokyo_main.conf
nginx -t 2>&1
"""
        output = run_remote(node, script, use_sudo=bool(info.get("needs_sudo")))
        result[node] = {"ssh": info["ssh"], "container": container, "raw": output}
    text = json.dumps(result, ensure_ascii=False, indent=2)
    if args.output:
        out = Path(args.output)
        out.parent.mkdir(parents=True, exist_ok=True)
        out.write_text(text + "\n", encoding="utf-8")
    print(text)
    return 0


def cmd_distribute_only(args: argparse.Namespace) -> int:
    tar = Path(args.tar)
    if not tar.exists():
        raise RuntimeError(f"tar not found: {tar}")
    local_sha = sha256_file(tar)
    tag = args.tag
    if not tag:
        raise RuntimeError("distribute-only requires explicit --tag matching the image inside the tar")
    expected_image_id = args.expected_image_id
    if not expected_image_id:
        local_image_id = run(["docker", "image", "inspect", "--format", "{{.Id}}", tag], timeout=30)
        expected_image_id = local_image_id.stdout.strip() if local_image_id.returncode == 0 else ""
    nodes = [n.strip() for n in args.nodes.split(",") if n.strip()]
    remote_dir = args.remote_dir.rstrip("/")
    remote_path = f"{remote_dir}/{tar.name}"
    results: dict[str, object] = {}
    for node in nodes:
        if node not in ALL_NODES:
            raise RuntimeError(f"unknown node: {node}")
        info = ALL_NODES[node]
        ssh_alias = info["ssh"]
        upload = run(["scp", "-o", "BatchMode=yes", "-o", "ConnectTimeout=20", str(tar), f"{ssh_alias}:{remote_path}"], timeout=1800)
        if upload.returncode != 0:
            raise RuntimeError(f"scp failed on {node}: {upload.stderr}")
        remote_sha = run_remote(node, f"sha256sum {shlex.quote(remote_path)}", timeout=300).split()[0]
        if remote_sha != local_sha:
            raise RuntimeError(f"sha256 mismatch on {node}: local={local_sha} remote={remote_sha}")
        load_output = run_remote(
            node,
            f"docker load -i {shlex.quote(remote_path)}",
            use_sudo=bool(info.get("needs_sudo")),
            timeout=1800,
        )
        loaded_id = run_remote(
            node,
            f"docker image inspect --format '{{{{.Id}}}}' {shlex.quote(tag)}",
            use_sudo=bool(info.get("needs_sudo")),
            timeout=60,
        ).strip()
        if not loaded_id.startswith("sha256:"):
            raise RuntimeError(f"unexpected loaded image id on {node}: {loaded_id!r}")
        if expected_image_id and loaded_id != expected_image_id:
            raise RuntimeError(
                f"image id mismatch on {node}: expected={expected_image_id} actual={loaded_id}"
            )
        if not expected_image_id:
            print(f"WARN: {node} loaded_id={loaded_id} (no expected_image_id supplied; verify against local build)", flush=True)
        if args.cleanup_remote_tar:
            run_remote(
                node,
                f"rm -f {shlex.quote(remote_path)}",
                use_sudo=bool(info.get("needs_sudo")),
                timeout=60,
            )
        results[node] = {
            "tar": remote_path,
            "remote_tar_removed": bool(args.cleanup_remote_tar),
            "sha256": remote_sha,
            "image_id": loaded_id,
            "load_output": load_output.strip(),
        }
        print(f"staged {node}: {remote_path} image={loaded_id}", flush=True)
    print(json.dumps(results, ensure_ascii=False, indent=2))
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command")

    p_build = sub.add_parser("build")
    p_build.add_argument("--commit", default="main")
    p_build.add_argument("--tag", default="", help="Image tag (default: new-api-local:rc53-local.<short-sha>)")
    p_build.add_argument("--version", default="")
    p_build.add_argument("--export-dir", default="")
    p_build.add_argument("--bun-registry", default=DEFAULT_BUN_REGISTRY)
    p_build.add_argument("--record", default="")
    p_build.set_defaults(func=cmd_build)

    p_save = sub.add_parser("save-tar")
    p_save.add_argument("--tag", required=True)
    p_save.add_argument("--output", required=True)
    p_save.set_defaults(func=cmd_save_tar)

    p_check = sub.add_parser("check-nodes")
    p_check.add_argument("--nodes", default=",".join(PROD_NODES))
    p_check.add_argument("--output", default="")
    p_check.set_defaults(func=cmd_check_nodes)

    p_dist = sub.add_parser("distribute-only")
    p_dist.add_argument("--tar", required=True)
    p_dist.add_argument("--tag", required=True)
    p_dist.add_argument("--nodes", default=",".join(PROD_NODES))
    p_dist.add_argument("--remote-dir", default="/tmp")
    p_dist.add_argument("--expected-image-id", default="")
    p_dist.add_argument("--cleanup-remote-tar", action="store_true", help="Delete remote tar after verified docker load")
    p_dist.set_defaults(func=cmd_distribute_only)

    return parser


def self_test() -> int:
    import contextlib
    import tempfile as _tempfile
    from unittest import mock

    # 1) run() must accept timeout without raising TypeError.
    with mock.patch.object(subprocess, "run") as m_run:
        m_run.return_value = subprocess.CompletedProcess(["true"], 0, stdout="ok\n", stderr="")
        out = run(["true"], timeout=1800)
        assert out.stdout == "ok\n"
        assert m_run.call_args.kwargs["timeout"] == 1800

    # 2) distribute-only must run scp -> sha256 -> load -> image inspect -> rm with no subprocess kwargs mismatch.
    with _tempfile.TemporaryDirectory() as tmp:
        tar = Path(tmp) / "sample.tar"
        tar.write_bytes(b"fake-tar-bytes")
        real_sha = hashlib.sha256(b"fake-tar-bytes").hexdigest()
        env = {"PATH": os.environ.get("PATH", "")}
        with (
            mock.patch.dict(os.environ, env, clear=True),
            mock.patch.object(sys.modules[__name__], "run") as m_local,
            mock.patch.object(sys.modules[__name__], "run_remote") as m_remote,
        ):
            m_local.side_effect = [
                subprocess.CompletedProcess(["docker"], 0, stdout="sha256:deadbeef\n", stderr=""),
                subprocess.CompletedProcess(["scp"], 0, stdout="", stderr=""),
            ]
            m_remote.side_effect = [
                f"{real_sha}  /tmp/sample.tar\n",
                "Loaded image\n",
                "sha256:deadbeef\n",
                "",
            ]
            with contextlib.redirect_stdout(io.StringIO()):
                rc = cmd_distribute_only(argparse.Namespace(
                    tar=str(tar), tag="new-api-local:rc53-local.abcdef0", nodes="162", remote_dir="/tmp",
                    expected_image_id="", cleanup_remote_tar=True,
                ))
            assert rc == 0
            assert m_local.call_count == 2, m_local.call_args_list
            assert m_local.call_args_list[1].args[0][0] == "scp"
            assert m_local.call_args_list[1].kwargs["timeout"] == 1800
            # 162 must use sudo for docker load / inspect / rm cleanup (plain sha256sum on /tmp needs no sudo)
            for c in m_remote.call_args_list:
                remote_cmd = c.args[1]
                is_docker_or_rm = remote_cmd.startswith(("docker ", "rm "))
                if is_docker_or_rm:
                    assert c.kwargs.get("use_sudo") is True, f"162 call missing sudo: {remote_cmd}"

    # 3) export_clean_tree rejects a target inside the repo and default tag is sha-scoped, never historical.
    assert default_tag_for_short("abc1234") == "new-api-local:rc53-local.abc1234"
    assert "06d1b71de.1" not in default_tag_for_short("abc1234") and ":deploy" != default_tag_for_short("abc1234")
    try:
        export_clean_tree("HEAD", ROOT / "forbidden-export-dir")
    except RuntimeError as exc:
        assert "inside repository" in str(exc)
    else:
        raise AssertionError("export_clean_tree should refuse repo-internal export_dir")

    # 4) node_password only requires password for nodes flagged needs_sudo.
    assert node_password("161") == ""
    print("SELF_TEST PASS: run(timeout), distribute-only(162 sudo + cleanup), export guard, node_password")
    return 0


def main() -> int:
    parser = build_parser()
    parser.add_argument("--self-test", action="store_true", help="Run offline self-test and exit")
    raw_args = sys.argv[1:]
    if raw_args == ["--self-test"]:
        try:
            return self_test()
        except Exception:
            import traceback
            traceback.print_exc()
            return 1
    args = parser.parse_args()
    if not getattr(args, "func", None):
        parser.print_help()
        return 2
    try:
        return args.func(args)
    except Exception as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
