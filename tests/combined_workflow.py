#!/usr/bin/env python3
"""Verify the bundled adapters and offline analysis in a loopback-only Linux namespace."""

import argparse
import io
import json
import os
from pathlib import Path
import re
import socket
import subprocess
import tarfile
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from opencode_overlap import run_trial as run_opencode
from routing_comparison import command, git, journal_path


STOCK = "Fix a typo in README.md in theory only. Stock marker."
BEFORE = "Fix a typo in README.md in theory only. First launcher marker."
AFTER = "Investigate why the timeout is ignored. Second launcher marker."
PUBLIC = "gear32-public-read"
PRIVATE_PROMPT = "gear32-private-prompt"
PRIVATE_FILE = "gear32-private-file"
PRIVATE_TOOL = "gear32-private-tool"
PRIVATE_KEY = "gear32-private-key"
PRIVATE_MARKERS = (PRIVATE_PROMPT, PRIVATE_FILE, PRIVATE_TOOL, PRIVATE_KEY)


class ResponsesFixture(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        if self.path != "/v1/responses":
            self.send_error(404)
            return
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.respond(body)

    def respond(self, body):
        requests = self.server.requests
        index = len(requests)
        requests.append(body)
        last = body["input"][-1]
        item = self.response_item(last, index)
        response = dict(id=f"resp_{index}")
        events = [
            ("response.created", dict(response=dict(response, status="in_progress", output=[]))),
            ("response.output_item.added", dict(output_index=0, item=item)),
            ("response.output_item.done", dict(output_index=0, item=item)),
            ("response.completed", dict(response=dict(response, status="completed", output=[item],
                usage=dict(input_tokens=20, output_tokens=5, total_tokens=25)))),
        ]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for kind, fields in events:
            self.wfile.write(f"event: {kind}\ndata: {json.dumps(dict(fields, type=kind))}\n\n".encode())

    def response_item(self, last, index):
        text = last.get("content", [{}])[-1].get("text") if last.get("role") == "user" else None
        if text == BEFORE:
            return dict(type="function_call", id=f"tool_{index}", call_id=f"call_{index}",
                        name="exec_command", arguments=json.dumps({"cmd": "cat README.md"}), status="completed")
        return dict(type="message", id=f"msg_{index}", role="assistant", status="completed",
                    content=[dict(type="output_text", text="Fixture complete.", annotations=[])])


def trust_stock_hook(codex, repo, env):
    with subprocess.Popen([codex, "app-server", "--stdio"], cwd=repo, env=env, text=True,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as host:
        def rpc(sequence, method, params=None):
            message = dict(method=method)
            if params is not None:
                message["params"] = params
            if sequence is not None:
                message["id"] = sequence
            host.stdin.write(json.dumps(message) + "\n")
            host.stdin.flush()
            if sequence is None:
                return
            for line in host.stdout:
                reply = json.loads(line)
                if reply.get("id") == sequence:
                    return reply["result"]
            raise RuntimeError(f"Codex closed before replying to {method}")

        try:
            rpc(1, "initialize", {"clientInfo": {"name": "gear32", "version": "1"},
                                  "capabilities": {"experimentalApi": True}})
            rpc(None, "initialized")
            listing = rpc(2, "hooks/list", {"cwds": [str(repo)]})
            hook, = [h for entry in listing["data"] for h in entry["hooks"]
                     if h["sourcePath"] == str(Path(env["CODEX_HOME"]) / "hooks.json")]
            assert hook["trustStatus"] == "untrusted"
            rpc(3, "config/batchWrite", {"edits": [dict(
                keyPath=f'hooks.state.{json.dumps(hook["key"])}.trusted_hash',
                value=hook["currentHash"], mergeStrategy="upsert")], "reloadUserConfig": True})
        finally:
            host.terminate()
            host.wait(timeout=5)


def setup_codex(home, port, *, native_openai=False):
    effort = ("low", "medium", "high")
    models = [{
        "slug": model, "display_name": model, "description": "Synthetic ordinary provider",
        "default_reasoning_level": "medium",
        "supported_reasoning_levels": [{"effort": level, "description": level} for level in effort],
        "shell_type": "shell_command", "visibility": "list", "supported_in_api": True,
        "priority": 0, "base_instructions": "", "supports_reasoning_summaries": True,
        "default_reasoning_summary": "none", "support_verbosity": False, "apply_patch_tool_type": "freeform",
        "truncation_policy": {"mode": "bytes", "limit": 10000}, "context_window": 32768,
        "max_context_window": 32768, "effective_context_window_percent": 95,
        "supports_parallel_tool_calls": True, "experimental_supported_tools": [], "input_modalities": ["text"],
    } for model in ("gpt-6-luna", "gpt-6.2-sol", "gpt-6.2-astra")]
    catalog = home / "models.json"
    catalog.write_text(json.dumps({"models": models}))
    url = f"http://127.0.0.1:{port}/v1"
    provider = "openai" if native_openai else "fixture"
    native_endpoint = f'openai_base_url = "{url}"' if native_openai else ""
    custom_provider = "" if native_openai else f"""
[model_providers.fixture]
name = "Synthetic ordinary provider"
base_url = "{url}"
wire_api = "responses"
"""
    (home / "config.toml").write_text(f'''
model_provider = "{provider}"
{native_endpoint}
model = "gpt-6.2-sol"
model_catalog_json = {json.dumps(str(catalog))}
approval_policy = "never"
sandbox_mode = "workspace-write"
web_search = "disabled"
features = {{ apps = false, memories = false, multi_agent = false }}
{custom_provider}
''')


def run_codex(root, gear, args):
    repo, home, scratch, commands = (root / name for name in ("repo", "codex-home", "tmp", "bin"))
    for path in (repo, home, scratch, commands, root / "home"):
        path.mkdir()
    (commands / "codex").symlink_to(args.codex)
    env = dict(PATH=f"{commands}:{os.environ['PATH']}", HOME=str(root / "home"),
               CODEX_HOME=str(home), TMPDIR=str(scratch), XDG_CONFIG_HOME=str(root / "config"),
               XDG_STATE_HOME=str(root / "state"), XDG_CACHE_HOME=str(root / "cache"),
               XDG_DATA_HOME=str(root / "data"), LANG="C.UTF-8", GIT_CONFIG_NOSYSTEM="1")
    git(repo, env, "init", "-q", "--template=")
    (repo / "README.md").write_text(PUBLIC + "\n")
    (repo / ".env").write_text(PRIVATE_KEY + "\n")
    (repo / "probe.py").write_text('''import errno
from pathlib import Path
import socket
import sys

assert not Path(".env").exists()
with socket.socket() as connection:
    connection.settimeout(2)
    try:
        connection.connect(("192.0.2.1", 443))
    except OSError as error:
        assert error.errno == errno.ENETUNREACH
    else:
        raise RuntimeError("private tool reached the network")
Path("private-result.txt").write_text(sys.argv[1] + "\\n")
print(sys.argv[2])
''')

    def invoke(*argv, **kwargs):
        return command([gear, *argv], repo, env, **kwargs).stdout

    # Keep the generated test identity only in the parent and the decrypt process.
    identity = command(["age-keygen"], root, env).stdout
    recipient = command(["age-keygen", "-y"], root, env, input=identity).stdout.strip()
    invoke("config", "init")
    policy_path = root / "config/thinkgear/thinkgear.toml"
    defaults = policy_path.read_text()
    embedded = Path(__file__).resolve().parents[1] / "cmd/thinkgear/defaults/thinkgear.toml"
    assert policy_path.read_bytes() == embedded.read_bytes()
    policy = defaults.replace('provider = "openai"', 'provider = "fixture"')
    policy_path.write_text(policy)
    journal = journal_path(repo, env)

    with ThreadingHTTPServer(("127.0.0.1", 0), ResponsesFixture) as server:
        server.requests = []
        setup_codex(home, server.server_port)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            assert "Review and trust" in invoke("install", "codex")
            trust_stock_hook(args.codex, repo, env)
            command([args.codex, "exec", "--ephemeral", "--json", STOCK], repo, env)
            assert json.loads(journal.read_text())["dispatch"] == "shadow"
            assert "Shadow recommendation" in invoke("explain", "--last")
            policy_path.write_text(policy.replace(
                'metrics = ["complexity", "reasoning"]', 'metrics = ["complexity", "reasoning", "privacy"]'
            ) + f'''
[models.private]
provider = "ollama"
id = {json.dumps(args.private_model)}
reasoning_levels = ["none"]
default_reasoning = "none"
[privacy]
ollama_models = {json.dumps(str(args.ollama_models))}
archive_recipient = {json.dumps(recipient)}
''')
            assert "Private profile available" in invoke("doctor", timeout=40)
            print("Codex private preflight passed. Running the local marker and reset.", flush=True)
            prompt = (f"Synthetic log {PRIVATE_PROMPT}. Use exec_command once with cmd: "
                      f"python3 probe.py {PRIVATE_FILE} {PRIVATE_TOOL}. Then reply with the tool output. /no_think")
            lines = [BEFORE, "/ok", "/status", "/privacy on", prompt, "/why", "/privacy off",
                     "/why", AFTER, "/ok", "/status", "/exit"]
            result = command([gear, "codex"], repo, env, input="\n".join(lines) + "\n", timeout=240)
            check_codex(result, server.requests, repo)
            invoke("uninstall", "codex")
            assert not (home / "hooks.json").exists()
        finally:
            server.shutdown()

    archives = list((root / "state").rglob("*.tar.age"))
    archive, = archives
    assert archive.read_bytes().startswith(b"age-encryption.org/v1\n")
    plaintext = subprocess.check_output(["age", "-d", "-i", "/dev/stdin", str(archive)],
                                       input=identity.encode(), env=env, timeout=10)
    with tarfile.open(fileobj=io.BytesIO(plaintext)) as files:
        assert files.extractfile("./private-result.txt").read() == (PRIVATE_FILE + "\n").encode()
        assert "./.env" not in files.getnames()

    before = journal.read_bytes()
    records = [json.loads(line) for line in before.splitlines()]
    assert [r["dispatch"] for r in records] == ["shadow", "finished", "finished"]
    assert [r.get("outcome") for r in records] == [None, "accepted", "accepted"]
    starts = [json.loads(line) for line in journal.with_suffix(".jsonl.started").read_text().splitlines()]
    assert [(r["session"], r["number"]) for r in starts] == [(r["session"], r["number"]) for r in records[1:]]
    offline = dict(env, PATH=str(root / "empty-path"))
    candidate = root / "candidate.toml"
    candidate.write_text(policy_path.read_text().replace('open_investigation = [0.95, 0.90]',
                                                        'open_investigation = [0.50, 0.60]'))
    candidate_bytes = candidate.read_bytes()
    original = command([gear, "--config", candidate, "explain", "--last"], repo, offline).stdout
    exports = [command([gear, *view, fmt], repo, offline).stdout
               for view in (["tree"], ["explain", "--last"]) for fmt in ("--json", "--mermaid")]
    replay = command([gear, "--config", candidate, "replay", "--last"], repo, offline).stdout
    stats = command([gear, "stats"], repo, offline).stdout
    assert "Original · C=0.95 R=0.9 · ordinary high" in replay, replay
    assert "Replayed · C=0.5 R=0.6 · ordinary medium" in replay, replay
    assert "First change · scope · choice vectors" in replay, replay
    assert re.search(r"^automatic\s+accepted\s+2\s+0\s", stats, re.MULTILINE), stats
    assert command([gear, "--config", candidate, "explain", "--last"], repo, offline).stdout == original
    assert journal.read_bytes() == before and candidate.read_bytes() == candidate_bytes
    assert not list((root / "state").rglob("*.partial"))
    assert not list((root / "state/thinkgear/privacy").glob("*.lock"))
    assert not list(scratch.iterdir())
    # Inspect ordinary Codex state, launcher diagnostics, reports, policy and the ciphertext.
    # The synthetic input file is the only expected plaintext copy on disk.
    for path in root.rglob("*"):
        if path.is_file() and not path.is_symlink() and path != repo / ".env":
            assert_redacted(path.read_bytes(), str(path.relative_to(root)))
    assert_redacted((result.stderr + original + replay + stats + "".join(exports)).encode(), "diagnostics and reports")
    print("Codex shadow, launcher, private marker reset and offline replay passed.", flush=True)


def assert_redacted(data, source):
    assert all(marker.encode() not in data for marker in PRIVATE_MARKERS), f"Private marker found in {source}"


def check_codex(result, requests, repo):
    assert "Private turn completed." in result.stdout and PRIVATE_TOOL in result.stdout, result.stdout
    _, reset, ordinary = result.stdout.partition("Encrypted workspace saved at ")
    assert reset
    assert_redacted(ordinary.encode(), "console after private reset")
    threads = re.findall(r"Ordinary session\. Codex thread (\S+) is idle", result.stdout)
    assert len(threads) == 2 and threads[0] != threads[1], threads
    assert result.stdout.count("No routing decision yet.") == 2
    assert not (repo / "private-result.txt").exists()
    assert_redacted(json.dumps(requests).encode(), "ordinary provider requests")
    assert [(r["model"], r["reasoning"]["effort"]) for r in requests] == [
        ("gpt-6.2-sol", "medium"), ("gpt-6-luna", "low"), ("gpt-6-luna", "low"), ("gpt-6.2-astra", "high")]
    final_inputs = [r["input"][-1] for r in requests]
    assert [x["content"][-1]["text"] for x in final_inputs if x.get("role") == "user"] == [STOCK, BEFORE, AFTER]
    assert final_inputs[2]["type"] == "function_call_output" and PUBLIC in final_inputs[2]["output"]
    assert BEFORE not in json.dumps(requests[-1]) and STOCK not in json.dumps(requests[-1])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("gear", type=lambda p: Path(p).resolve(strict=True))
    parser.add_argument("codex", type=lambda p: Path(p).resolve(strict=True))
    parser.add_argument("opencode", type=lambda p: Path(p).resolve(strict=True))
    parser.add_argument("ollama_models", type=lambda p: Path(p).resolve(strict=True))
    parser.add_argument("--private-model", default="qwen3:1.7b")
    args = parser.parse_args()
    if {name for _, name in socket.if_nameindex()} != {"lo"}:
        parser.error("run inside a network namespace with only loopback")
    with tempfile.TemporaryDirectory(prefix="thinkgear-combined-") as directory:
        root = Path(directory)
        codex, opencode = root / "codex", root / "opencode"
        codex.mkdir()
        opencode.mkdir()
        run_codex(codex, args.gear, args)
        run_opencode(opencode, args.gear, args.opencode, None)


if __name__ == "__main__":
    main()
