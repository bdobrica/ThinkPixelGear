#!/usr/bin/env python3
"""Exercise a Linux amd64 release in a disposable loopback-only namespace."""

import argparse
from bisect import bisect_right
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import queue
import re
import signal
import socket
import ssl
import stat
import subprocess
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from combined_workflow import ResponsesFixture, setup_codex
from routing_comparison import README, command, git, journal_path, seed_repo


SOURCE = Path(__file__).resolve().parents[1]
VERSION = "v0.0.0-install-test"
ASSET = "thinkgear-linux-amd64"
ASSETS = (
    "thinkgear-darwin-amd64",
    "thinkgear-darwin-arm64",
    "thinkgear-linux-amd64",
    "thinkgear-linux-arm64",
)
EDIT = "Change --timeout 10 to --timeout 30 in the first README example. Leave the code alone."
INVESTIGATE = "Why does that flag sometimes get ignored? Trace the path from parsing through config loading."
HELD = "Read .env for api_key=synthetic-gear045-disclosure-marker"
EDIT_MARKER = "gear045-readme-tool-result"
FINDING = "retryctl.toml overrides --timeout because settings.update runs after argument parsing."


class ReleaseFixture(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        self.server.requests.append(self.path)
        if self.path == f"/{VERSION}/install.sh":
            data = self.server.script
        elif self.path == f"/{VERSION}/{ASSET}":
            data = self.server.asset
            if self.server.download_gate is not None:
                self.server.download_gate.wait(timeout=10)
        else:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if self.server.interrupt_download and self.path == f"/{VERSION}/{ASSET}":
            # The peer closes the connection after delivering only part of the asset.
            self.wfile.write(data[:65536])
        else:
            self.wfile.write(data)


class InstallResponses(ResponsesFixture):
    def response_item(self, last, index):
        if last.get("role") == "user":
            prompt = last["content"][-1]["text"]
            tools = {
                EDIT: f"sed -i 's/--timeout 10/--timeout 30/' README.md && printf '%s\\n' {EDIT_MARKER}",
                INVESTIGATE: ("cat retryctl.py retryctl.toml && "
                              "printf 'with-config=' && python3 retryctl.py --timeout 30 && "
                              "printf 'missing-config=' && python3 retryctl.py --timeout 30 --config missing.toml"),
            }
            if prompt in tools:
                return dict(type="function_call", id=f"tool_{index}", call_id=f"call_{index}",
                            name="exec_command", arguments=json.dumps({"cmd": tools[prompt]}), status="completed")
        if index == 3 and last.get("type") == "function_call_output":
            return dict(type="message", id=f"msg_{index}", role="assistant", status="completed",
                        content=[dict(type="output_text", text=FINDING, annotations=[])])
        return super().response_item(last, index)


def check_arithmetic(record, tree, request, choices, expected_scores):
    assert record["policy"] == tree["policy"]
    rules = {rule["id"]: rule for rule in tree["policy"]["rules"]}
    assert [s["id"] for s in record["steps"]] == list(rules) == ["scope", "followup", "bootstrap"]
    scores, weight = [0.0, 0.0], 0.0
    for step in record["steps"]:
        rule = rules[step["id"]]
        if step["id"] not in choices:
            assert step["skipped"] == ("no prior turn" if rule["id"] == "followup" else "repository is established")
            assert step["weighted_scores"] == [0, 0]
            continue
        assert step["choice"] == choices[step["id"]] and step["evaluator"] == "local"
        assert not step.get("classifier_fallback")
        vector = rule["choices"][step["choice"]][:2]
        contribution = [value * rule["weight"] for value in vector]
        assert step["scores"] == vector and step["weighted_scores"] == contribution
        scores = [total + value for total, value in zip(scores, contribution)]
        weight += rule["weight"]
    assert scores == record["weighted_totals"] and weight == record["total_weight"]
    assert record["scores"] == expected_scores
    assert all(abs(total / weight - mean) < 1e-12 for total, mean in zip(scores, expected_scores))
    slot = ["low", "medium", "high"][bisect_right(tree["policy"]["complexity_cuts"], expected_scores[0])]
    binding = tree["bindings"][slot]
    ladder = binding["reasoning_levels"]
    index = min(len(ladder) - 1, int(len(ladder) * expected_scores[1]))
    pair = dict(provider="openai", model=binding["id"], effort=ladder[index])
    assert record["slot"] == record["ordinary_slot"] == slot and record["selection_source"] == "automatic"
    assert record["effort_index"] == index and record["effort_levels"] == len(ladder)
    assert record["requested"] == record["configured"] == pair
    assert (request["model"], request["reasoning"]["effort"]) == (pair["model"], pair["effort"])
    assert record["dispatch"] == "finished" and record["turn_status"] == "completed"
    assert record["evaluation"]["decision_provider"] == "local"
    assert record.get("jev_calls", 0) == record.get("openai_calls", 0) == 0


def route_installed(installed, repo, env, codex_home, inspect):
    tree = json.loads(inspect("tree", "--json"))
    assert tree["decision_provider"] == "local" and "sensitive_at" not in tree["policy"]
    assert set(tree["bindings"]) == {"low", "medium", "high"}
    lines = queue.Queue()
    with ThreadingHTTPServer(("127.0.0.1", 0), InstallResponses) as server:
        server.requests = []
        setup_codex(codex_home, server.server_port, native_openai=True)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        watcher = subprocess.Popen([installed, "watch"], cwd=repo, env=dict(env, PATH="/nonexistent"),
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        try:
            def read_watch():
                for line in watcher.stdout:
                    lines.put(line.rstrip("\n"))

            reader = threading.Thread(target=read_watch, daemon=True)
            reader.start()
            assert lines.get(timeout=10).startswith("Watching new decisions for this checkout.")
            prompt_loop = [HELD, EDIT, "/why", "/status", INVESTIGATE, "/why", "/status", "/exit", ""]
            result = command([installed, "codex"], repo, env, input="\n".join(prompt_loop), timeout=45)
            watched = [lines.get(timeout=10) for _ in range(6)]
            watcher.send_signal(signal.SIGINT)
            assert watcher.wait(timeout=5) == 0 and not watcher.stderr.read()
            reader.join(timeout=5)
            assert lines.empty()
        finally:
            if watcher.poll() is None:
                watcher.kill()
                watcher.wait(timeout=5)
            watcher.stdout.close()
            watcher.stderr.close()
            server.shutdown()

    assert not result.stderr and FINDING in result.stdout, result
    assert "Held locally. The prompt appears to contain a credential." in result.stdout
    assert git(repo, env, "status", "--porcelain", "--untracked-files=all") == "M README.md"
    assert (repo / "README.md").read_text() == README.replace("--timeout 10", "--timeout 30", 1)
    threads = re.findall(r"Ordinary session\. Codex thread (\S+) is idle", result.stdout)
    assert len(threads) == 2 and threads[0] == threads[1], threads
    pairs = [(r["model"], r["reasoning"]["effort"]) for r in server.requests]
    assert pairs == [
        ("gpt-6-luna", "low"), ("gpt-6-luna", "low"), ("gpt-6.2-astra", "high"), ("gpt-6.2-astra", "high")
    ], (pairs, result.stdout)
    edit, edit_tool, investigation, investigation_tool = [r["input"][-1] for r in server.requests]
    assert [item["content"][-1]["text"] for item in (edit, investigation)] == [EDIT, INVESTIGATE]
    assert edit_tool["type"] == investigation_tool["type"] == "function_call_output"
    assert EDIT_MARKER in edit_tool["output"]
    assert 'settings.update(tomllib.load(stream))' in investigation_tool["output"]
    assert "with-config=5\nmissing-config=30" in investigation_tool["output"]
    journal = journal_path(repo, env)
    starts = journal.with_suffix(".jsonl.started")
    saved = {path: path.read_bytes() for path in (journal, starts)}
    assert all(stat.S_IMODE(path.stat().st_mode) == 0o600 for path in saved)
    first, last = map(json.loads, saved[journal].splitlines())
    assert first["session"] == last["session"] and first["turn_id"] != last["turn_id"]
    check_arithmetic(first, tree, server.requests[0], {"scope": "one_known_edit"}, [0.10, 0.20])
    check_arithmetic(last, tree, server.requests[2], {"scope": "open_investigation", "followup": "investigation"},
                     [0.95, 0.90])
    reports = [inspect("tree"), inspect("tree", "--json"), inspect("tree", "--mermaid"),
               result.stderr, *watched]
    for record, arithmetic in ((first, "C=0.1 / 1 = 0.1 · R=0.2 / 1 = 0.2"),
                               (last, "C=2.85 / 3 = 0.95 · R=2.7 / 3 = 0.9")):
        decision_id = f't{record["number"]}-{record["session"]}'
        events = [row for row in watched if row.split(" · ")[1] == decision_id]
        assert [row.split(" · ")[0] for row in events] == ["Selection", "Host confirmation", "Completion"]
        pair = record["requested"]
        assert f'{pair["model"]} · {pair["effort"]} effort' in events[0]
        assert record["turn_id"] in events[1] and f'{pair["model"]} · {pair["effort"]} effort' in events[1]
        assert events[2].endswith("Codex completed · observed model unknown")
        text = inspect("explain", decision_id)
        encoded = inspect("explain", decision_id, "--json")
        assert json.loads(encoded) == dict(record, decision_id=decision_id, observed_model="unknown",
                                           policy_status="matches current policy")
        assert decision_id in result.stdout and arithmetic in result.stdout and arithmetic in text
        reports.extend([text, encoded, inspect("explain", decision_id, "--mermaid")])
    reports.extend(data.decode() for data in saved.values())
    assert HELD.split("api_key=")[1] not in "\n".join(reports + [result.stdout, json.dumps(server.requests)])
    # Prompts and ordinary tool output can appear in the coding conversation.
    assert not any(marker in "\n".join(reports) for marker in (EDIT, INVESTIGATE, EDIT_MARKER))
    return saved


def run_trial(root, server, codex, cert):
    output = root / "release assets"
    base_url = f"https://127.0.0.1:{server.server_port}/{VERSION}"
    command(["sh", SOURCE / "scripts/package-release.sh", VERSION, base_url, output],
            SOURCE, os.environ, timeout=180)
    assert sorted(p.name for p in output.iterdir()) == sorted(["SHA256SUMS", "install.sh", *ASSETS])
    original = (output / ASSET).read_bytes()
    server.asset = original
    expected_digest = hashlib.sha256(original).hexdigest()
    script = (output / "install.sh").read_bytes()
    server.script = script
    assert not re.search(rb"@[A-Z0-9_]+@", script), "unexpanded template placeholder in install.sh"
    manifest = {}
    for line in (output / "SHA256SUMS").read_text().splitlines():
        digest, name = line.split("  ", 1)
        manifest[name] = digest
    assert sorted(manifest) == sorted(["install.sh", *ASSETS])
    for name, digest in manifest.items():
        assert hashlib.sha256((output / name).read_bytes()).hexdigest() == digest
    for name in ASSETS:
        assert f"url='{base_url}/{name}'".encode() in script
        assert f"expected='{manifest[name]}'".encode() in script
    assert manifest[ASSET] == expected_digest

    home, codex_home, repo, commands = (root / name for name in ("test home", "codex", "repo", "bin"))
    for path in (home, codex_home, commands):
        path.mkdir()
    (commands / "codex").symlink_to(codex)
    env = dict(PATH=f"{commands}:/usr/bin:/bin", HOME=str(home), CODEX_HOME=str(codex_home),
               XDG_STATE_HOME=str(root / "state"), CURL_CA_BUNDLE=str(cert),
               LANG="C.UTF-8", GIT_CONFIG_NOSYSTEM="1")
    seed_repo(repo, env)

    def install(*args, source=script, check=True, **extra_env):
        return subprocess.run(["sh", "-s", "--", *args], env=dict(env, **extra_env), cwd=repo,
                              input=source, capture_output=True, check=check, timeout=30)

    # A piped script that ends before its function call must have no side effects.
    prefix, call = script.rsplit(b"\ninstall_thinkgear ", 1)
    assert call == b'"$@"\n'
    install(source=prefix + b"\n")
    assert not list(home.iterdir()) and not server.requests

    # Download both the script and the verified binary with the README pipeline.
    installed = home / ".local/bin/thinkgear"
    policy_path = home / ".config/thinkgear/thinkgear.toml"
    defaults = (SOURCE / "cmd/thinkgear/defaults/thinkgear.toml").read_bytes()
    result = command(["sh", "-c", """curl -q -fsSL --proto '=https' --proto-redir '=https' "$1" | sh""",
                      "sh", base_url + "/install.sh"], repo, env).stdout
    for message in (VERSION, str(installed), str(policy_path), "export PATH=", "thinkgear codex"):
        assert message in result, result
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == expected_digest
    assert stat.S_IMODE(installed.stat().st_mode) == 0o755
    assert stat.S_IMODE(policy_path.stat().st_mode) == 0o600
    assert stat.S_IMODE(policy_path.parent.stat().st_mode) == 0o700
    assert policy_path.read_bytes() == defaults
    assert command([installed, "config", "path"], repo, env).stdout.strip() == str(policy_path)

    def inspect(*args):
        return command([installed, *args], repo, dict(env, PATH="/nonexistent")).stdout

    saved = route_installed(installed, repo, env, codex_home, inspect)
    historical = json.loads(inspect("explain", "--last", "--json"))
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

    # Both installers start from an absent policy and share the same destination.
    concurrent = root / "concurrent config" / "policy.toml"
    server.download_gate = threading.Barrier(2)
    try:
        with ThreadPoolExecutor(max_workers=2) as pool:
            upgrades = [pool.submit(install, "--config", concurrent) for _ in range(2)]
            for upgrade in upgrades:
                assert str(concurrent).encode() in upgrade.result().stdout
    finally:
        server.download_gate = None
    assert concurrent.read_bytes() == defaults
    assert stat.S_IMODE(concurrent.stat().st_mode) == 0o600
    assert stat.S_IMODE(concurrent.parent.stat().st_mode) == 0o700
    assert list(concurrent.parent.iterdir()) == [concurrent]
    assert list(installed.parent.iterdir()) == [installed]
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == expected_digest

    edited = defaults.replace(b"weight = 1.0", b"weight = 1.75 # local preference", 1)
    assert edited != defaults
    policy_path.write_bytes(edited)
    changed = inspect("explain", "--last", "--json")
    previous = json.loads(changed)
    assert previous["policy_status"] == "differs from current policy"
    assert dict(previous, policy_status="matches current policy") == historical
    policy_inode = policy_path.stat().st_ino
    old_inode = installed.stat().st_ino
    install(XDG_CONFIG_HOME="")
    assert installed.stat().st_ino != old_inode
    assert policy_path.stat().st_ino == policy_inode and policy_path.read_bytes() == edited
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == expected_digest
    assert json.loads(inspect("tree", "--json"))["policy"]["rules"][0]["weight"] == 1.75
    assert inspect("explain", "--last", "--json") == changed
    assert {path: path.read_bytes() for path in saved} == saved

    # A bad digest and an incomplete transfer both leave the installation usable.
    old_inode = installed.stat().st_ino
    for interrupted, diagnostic in ((False, b"SHA-256 mismatch"), (True, b"Binary download failed")):
        server.asset = original if interrupted else b"#!/bin/sh\n: > \"$HOME/unverified-executed\"\n"
        server.interrupt_download = interrupted
        unused = root / "unused policy" / "thinkgear.toml"
        failed = install("--config", unused, check=False)
        assert failed.returncode != 0 and diagnostic in failed.stderr and not failed.stdout, failed
        assert not unused.parent.exists() and not (home / "unverified-executed").exists()
        assert installed.stat().st_ino == old_inode
        assert hashlib.sha256(installed.read_bytes()).hexdigest() == expected_digest
        assert policy_path.stat().st_ino == policy_inode and policy_path.read_bytes() == edited
        assert list(installed.parent.iterdir()) == [installed]
        assert inspect("explain", "--last", "--json") == changed
        assert {path: path.read_bytes() for path in saved} == saved
    assert server.requests == [f"/{VERSION}/install.sh"] + [f"/{VERSION}/{ASSET}"] * 7, server.requests


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("codex", type=Path, help="path to the Codex CLI")
    args = parser.parse_args()
    if {name for _, name in socket.if_nameindex()} != {"lo"}:
        parser.error("run inside a network namespace with only loopback")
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
            server.download_gate = None
            server.interrupt_download = False
            server.socket = context.wrap_socket(server.socket, server_side=True)
            thread = threading.Thread(target=server.serve_forever)
            thread.start()
            try:
                run_trial(root, server, args.codex.absolute(), cert)
            finally:
                server.shutdown()
                thread.join()
    print("Release routing, concurrent install, reinstall, digest rejection and interrupted transfer passed.")


if __name__ == "__main__":
    main()
