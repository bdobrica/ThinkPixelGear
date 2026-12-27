#!/usr/bin/env python3
"""Exercise live watch output with Codex in a loopback-only Linux namespace."""

import argparse
import json
import os
from pathlib import Path
import queue
import signal
import subprocess
import tempfile
import threading
from http.server import ThreadingHTTPServer

from combined_workflow import BEFORE, ResponsesFixture, setup_codex
from routing_comparison import command, git, journal_path


SECOND = "Investigate why the timeout is ignored. Watch second prompt marker."
TOOL_MARKER = "watch-synthetic-tool-result"
KEY_MARKER = "watch-synthetic-key-value"
HELD = f"Read .env for api_key={KEY_MARKER}"


class GatedResponses(ResponsesFixture):
    def respond(self, body):
        last = body["input"][-1]
        if last.get("type") == "function_call_output":
            self.server.continuation.put(last)
            if not self.server.release.wait(timeout=45):
                self.send_error(504)
                return
        super().respond(body)


def run_trial(root, gear, codex, server):
    repo, codex_home, bin_dir, home = (root / name for name in ("repo", "codex", "bin", "home"))
    for path in (repo, codex_home, bin_dir, home):
        path.mkdir()
    (bin_dir / "codex").symlink_to(codex)
    env = dict(PATH=f"{bin_dir}:{os.environ['PATH']}", HOME=str(home), CODEX_HOME=str(codex_home),
               XDG_CONFIG_HOME=str(root / "config"), XDG_STATE_HOME=str(root / "state"),
               XDG_CACHE_HOME=str(root / "cache"), XDG_DATA_HOME=str(root / "data"),
               LANG="C.UTF-8", GIT_CONFIG_NOSYSTEM="1", JEV_API_KEY=KEY_MARKER)
    git(repo, env, "init", "-q", "--template=")
    (repo / "README.md").write_text(TOOL_MARKER + "\n")
    (repo / ".env").write_text(KEY_MARKER + "\n")
    setup_codex(codex_home, server.server_port)
    command([gear, "config", "init"], repo, env)
    policy_path = root / "config/thinkgear/thinkgear.toml"
    policy = policy_path.read_text().replace('provider = "openai"', 'provider = "fixture"')
    policy_path.write_text(policy)
    journal = journal_path(repo, env)
    starts = journal.with_suffix(".jsonl.started")

    output = queue.Queue()
    watch_env = dict(env, PATH=str(root / "empty-path"))
    watcher = subprocess.Popen([gear, "watch"], cwd=repo, env=watch_env, text=True,
                               stdout=subprocess.PIPE, stderr=subprocess.PIPE)

    def read_watch():
        for line in watcher.stdout:
            output.put(line.rstrip("\n"))

    threading.Thread(target=read_watch, daemon=True).start()
    launcher = None
    try:
        assert output.get(timeout=10).startswith("Watching new decisions for this checkout.")
        launcher = subprocess.Popen([gear, "codex"], cwd=repo, env=env, text=True,
                                    stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        launcher.stdin.write("\n".join([HELD, BEFORE, "/why", SECOND, "/why", "/exit", ""]))
        launcher.stdin.flush()
        selection, confirmation = (output.get(timeout=20) for _ in range(2))
        first_id = selection.split(" · ")[1]
        assert selection.startswith(f"Selection · {first_id} · fixture · low slot · gpt-6-luna · low effort")
        assert confirmation.startswith(f"Host confirmation · {first_id} · Codex acknowledged turn ")
        assert "settings fixture · gpt-6-luna · low effort" in confirmation
        native_id = confirmation.split(" · ")[2].removeprefix("Codex acknowledged turn ")
        assert TOOL_MARKER in server.continuation.get(timeout=20)["output"]
        assert not journal.exists(), "The tool continuation must still be in progress"
        assert starts.stat().st_mode & 0o777 == 0o600

        # Stop the viewer until the active turn and the next submission finish.
        watcher.send_signal(signal.SIGSTOP)
        _, status = os.waitpid(watcher.pid, os.WUNTRACED)
        assert os.WIFSTOPPED(status)
        server.release.set()
        stdout, stderr = launcher.communicate(timeout=45)
        assert launcher.returncode == 0, (stdout, stderr)
        assert "Held locally." in stdout
        records = [json.loads(line) for line in journal.read_text().splitlines()]
        first, second = records
        second_id = f't{second["number"]}-{second["session"]}'
        assert first_id == f't{first["number"]}-{first["session"]}'
        assert first["turn_id"] == native_id
        assert first["evaluation"]["activity"]["completed_tool_items"] == 1
        assert first_id in stdout and second_id in stdout
        assert [r["turn_status"] for r in records] == ["completed", "completed"]
        assert len(server.requests) == 3
        for i, prompt in ((0, BEFORE), (2, SECOND)):
            assert server.requests[i]["input"][-1]["content"][-1]["text"] == prompt

        watcher.send_signal(signal.SIGCONT)
        rows = [selection, confirmation, *(output.get(timeout=10) for _ in range(4))]
        for decision in (first_id, second_id):
            assert [r.split(" · ")[0] for r in rows if r.split(" · ")[1] == decision] == [
                "Selection", "Host confirmation", "Completion"]
            assert f"Completion · {decision} · Codex completed · observed model unknown" in rows
            explain = command([gear, "explain", decision], repo, watch_env).stdout
            assert f"Recorded decision · {decision}" in explain and "Codex settings" in explain
        assert all(marker not in "\n".join(rows) + starts.read_text() + journal.read_text()
                   for marker in (BEFORE, SECOND, TOOL_MARKER, KEY_MARKER))

        # A start acknowledgment in single-request mode carries no settings readback.
        command([gear, "codex", "--single-request"], repo, env, input=SECOND + "\n/exit\n")
        single = [output.get(timeout=10) for _ in range(3)]
        assert [r.split(" · ")[0] for r in single] == ["Selection", "Host confirmation", "Completion"]
        assert len({r.split(" · ")[1] for r in single}) == 1
        assert single[1].endswith("settings readback unavailable")

        # Disabling history prevents new live and final records while routing still works.
        policy_path.write_text(policy.replace("history_turns = 100", "history_turns = 0"))
        saved = starts.read_bytes(), journal.read_bytes()
        command([gear, "codex"], repo, env, input=SECOND + "\n/exit\n")
        assert len(server.requests) == 5
        assert (starts.read_bytes(), journal.read_bytes()) == saved
        command([gear, "history", "clear"], repo, watch_env)
        assert not starts.exists() and not journal.exists()
        watcher.send_signal(signal.SIGINT)
        assert watcher.wait(timeout=10) == 0 and not watcher.stderr.read()
        assert output.empty(), "The viewer printed a duplicate or an unexpected decision"
    finally:
        server.release.set()
        for process in (launcher, watcher):
            if process and process.poll() is None:
                process.kill()
                process.wait(timeout=5)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("gear", type=lambda path: Path(path).resolve(strict=True))
    parser.add_argument("codex", type=lambda path: Path(path).resolve(strict=True))
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="thinkgear-watch-") as temp, \
            ThreadingHTTPServer(("127.0.0.1", 0), GatedResponses) as server:
        server.requests = []
        server.continuation = queue.Queue()
        server.release = threading.Event()
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            run_trial(Path(temp), args.gear, args.codex, server)
        finally:
            server.shutdown()
    print("Live watch verified during a Codex tool continuation and across a paused viewer.")


if __name__ == "__main__":
    main()
