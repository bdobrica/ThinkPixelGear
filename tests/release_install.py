#!/usr/bin/env python3
"""Package and install a Linux amd64 release from disposable HTTPS staging."""

import argparse
import hashlib
import os
from pathlib import Path
import ssl
import stat
import subprocess
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from combined_workflow import setup_codex
from routing_comparison import command, git


SOURCE = Path(__file__).resolve().parents[1]
VERSION = "v0.0.0-install-test"
ASSET = "thinkgear-linux-amd64"


class ReleaseFixture(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        self.server.requests.append(self.path)
        if self.path != f"/{VERSION}/{ASSET}":
            self.send_error(404)
            return
        data = self.server.asset
        self.send_response(200)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def run_trial(root, server, codex, cert):
    output = root / "release assets"
    base_url = f"https://127.0.0.1:{server.server_port}/{VERSION}"
    command(["sh", SOURCE / "scripts/package-release.sh", VERSION, base_url, output],
            SOURCE, os.environ, timeout=180)
    assert sorted(p.name for p in output.iterdir()) == ["install.sh", ASSET]
    original = (output / ASSET).read_bytes()
    server.asset = original
    expected_digest = hashlib.sha256(original).hexdigest()
    script = (output / "install.sh").read_bytes()
    assert f"expected='{expected_digest}'".encode() in script

    home, codex_home, repo, commands = (root / name for name in ("test home", "codex", "repo", "bin"))
    for path in (home, codex_home, repo, commands):
        path.mkdir()
    (commands / "codex").symlink_to(codex)
    env = dict(PATH=f"{commands}:/usr/bin:/bin", HOME=str(home), CODEX_HOME=str(codex_home),
               CURL_CA_BUNDLE=str(cert), LANG="C.UTF-8", GIT_CONFIG_NOSYSTEM="1")
    git(repo, env, "init", "-q", "--template=")
    (repo / "README.md").write_text("Synthetic release fixture.\n")

    def install(*args, source=script, check=True, **extra_env):
        return subprocess.run(["sh", "-s", "--", *args], env=dict(env, **extra_env), cwd=repo,
                              input=source, capture_output=True, check=check, timeout=30)

    # A piped script that ends before its function call must have no side effects.
    prefix, call = script.rsplit(b"\ninstall_thinkgear ", 1)
    assert call == b'"$@"\n'
    install(source=prefix + b"\n")
    assert not list(home.iterdir()) and not server.requests

    # The binary is fetched using real TLS with a disposable trust anchor.
    installed = home / ".local/bin/thinkgear"
    policy_path = home / ".config/thinkgear/thinkgear.toml"
    defaults = (SOURCE / "cmd/thinkgear/defaults/thinkgear.toml").read_bytes()
    result = install().stdout.decode()
    for message in (VERSION, str(installed), str(policy_path), "export PATH=", "thinkgear codex"):
        assert message in result, result
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == expected_digest
    assert stat.S_IMODE(installed.stat().st_mode) == 0o755
    assert stat.S_IMODE(policy_path.stat().st_mode) == 0o600
    assert stat.S_IMODE(policy_path.parent.stat().st_mode) == 0o700
    assert policy_path.read_bytes() == defaults
    assert command([installed, "config", "path"], repo, env).stdout.strip() == str(policy_path)

    # Launch the installed binary with the real Codex catalog in a disposable profile.
    setup_codex(codex_home, server.server_port)
    result = command([installed, "codex"], repo, env, input="/exit\n")
    for model in ("gpt-6-luna", "gpt-6.2-sol", "gpt-6.2-astra"):
        assert model in result.stdout, result.stdout
    assert "thinkgear> " in result.stdout and not result.stderr, result
    assert policy_path.read_bytes() == defaults
    assert not (codex_home / "auth.json").exists()

    # Same defaults on direct launch and when the installer takes an explicit path.
    xdg = root / "xdg config"
    direct_env = dict(env, XDG_CONFIG_HOME=str(xdg))
    command([output / ASSET, "codex"], repo, direct_env, input="/exit\n")
    assert (xdg / "thinkgear/thinkgear.toml").read_bytes() == defaults
    explicit = root / "explicit config" / "policy.toml"
    result = install("--config", explicit, XDG_CONFIG_HOME=str(root / "unused"))
    assert str(explicit).encode() in result.stdout and explicit.read_bytes() == defaults
    assert not (root / "unused").exists()

    edited = defaults.replace(b"weight = 1.0", b"weight = 1.75 # local preference", 1)
    assert edited != defaults
    policy_path.write_bytes(edited)
    policy_inode = policy_path.stat().st_ino
    old_inode = installed.stat().st_ino
    install(XDG_CONFIG_HOME="")
    assert installed.stat().st_ino != old_inode
    assert policy_path.stat().st_ino == policy_inode and policy_path.read_bytes() == edited
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == expected_digest

    # A bad download fails before config is read or the old executable is replaced.
    old_inode = installed.stat().st_ino
    server.asset = b"#!/bin/sh\n: > \"$HOME/unverified-executed\"\n"
    failed = install(check=False)
    assert failed.returncode != 0 and b"SHA-256 mismatch" in failed.stderr, failed
    assert not (home / "unverified-executed").exists()
    assert installed.stat().st_ino == old_inode
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == expected_digest
    assert policy_path.stat().st_ino == policy_inode and policy_path.read_bytes() == edited
    assert list(installed.parent.iterdir()) == [installed]
    assert server.requests == [f"/{VERSION}/{ASSET}"] * 4, server.requests


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("codex", type=Path, help="path to the Codex CLI")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="thinkgear-install-") as directory:
        root = Path(directory)
        cert, key = root / "cert.pem", root / "key.pem"
        command(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                 "-subj", "/CN=ThinkPixelGear disposable release",
                 "-addext", "subjectAltName=IP:127.0.0.1", "-keyout", key, "-out", cert],
                root, dict(PATH="/usr/bin:/bin", HOME=str(root)))
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(cert, key)
        with ThreadingHTTPServer(("127.0.0.1", 0), ReleaseFixture) as server:
            server.requests = []
            server.socket = context.wrap_socket(server.socket, server_side=True)
            thread = threading.Thread(target=server.serve_forever)
            thread.start()
            try:
                run_trial(root, server, args.codex.absolute(), cert)
            finally:
                server.shutdown()
                thread.join()
    print("Release install, first launch, reinstall and digest rejection passed.")


if __name__ == "__main__":
    main()
