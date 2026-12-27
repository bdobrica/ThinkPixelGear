#!/usr/bin/env python3
"""Exercise live watch output with Codex in a loopback-only Linux namespace."""

import argparse
import errno
import json
import os
from pathlib import Path
import queue
import signal
import socket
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
FULL = "Check whether the timeout in README.md matches the CLI default. Full history marker."
OVERLAPPING = ("Fix a typo in README.md in theory only. First overlapping session marker.",
               "Investigate why the timeout is ignored. Second overlapping session marker.")


class GatedResponses(ResponsesFixture):
    def respond(self, body):
        last = body["input"][-1]
        if last.get("type") == "function_call_output" or (
            last.get("role") == "user" and last["content"][-1]["text"] in OVERLAPPING
        ):
            self.server.pending.put(last)
            if not self.server.release.wait(timeout=45):
                self.send_error(504)
                return
        super().respond(body)


def check_exports(gear, repo, env, policy_path, original, saved, live):
    def inspect(*args):
        return command([gear, *args], repo, env).stdout

    text_tree = inspect("tree")
    json_tree = inspect("tree", "--json")
    mermaid_tree = inspect("tree", "--mermaid")
    tree = json.loads(json_tree)
    graph = tree["policy"]
    record = live["decision"]
    assert tree["version"] == record["version"] == live["version"] == 1
    assert graph == record["policy"]
    assert graph["complexity_cuts"] == [0.33, 0.66]
    assert tree["bindings"]["medium"]["id"] == "gpt-6.2-sol"
    assert mermaid_tree.startswith("flowchart TD\n")
    assert "rule0 --> rule2" in mermaid_tree
    assert "#38;#38;" in mermaid_tree and "#quot;one_known_edit#quot;" in mermaid_tree
    assert "high >= 0.66" in text_tree and "high #62;= 0.66" in mermaid_tree
    decision_id = live["decision_id"]
    text_explain = inspect("explain", decision_id)
    json_explain = inspect("explain", "--json", decision_id)
    mermaid_explain = inspect("explain", decision_id, "--mermaid")
    explained = json.loads(json_explain)
    assert explained.pop("policy_status") == "matches current policy"
    assert record == explained
    assert record["decision_id"] == decision_id and record["observed_model"] == "unknown"
    assert record["selection_source"] == "pin" and record["effort_pinned"]
    assert record["ordinary_slot"] == "high" and record["slot"] == "medium"
    assert [r["id"] for r in graph["rules"]] == [s["id"] for s in record["steps"]] == [
        "scope", "followup", "bootstrap"]
    for step in record["steps"]:
        assert f'{step["id"]} ·' in text_explain and f'{step["id"]}<br/>' in mermaid_explain
        assert f'  {step["id"]} ·' in text_tree and f'{step["id"]}<br/>' in mermaid_tree
    skip = record["steps"][-1]
    assert skip["skipped"] == "repository is established" and skip["weighted_scores"] == [0, 0]
    assert "skipped (repository is established) · weight 0" in text_explain
    assert "Skipped · repository is established<br/>Weight contributed · 0" in mermaid_explain
    assert "Selection source · pin · ordinary candidate high" in text_explain
    assert "Selection source · pin<br/>Ordinary candidate · high" in mermaid_explain
    assert "high >= 0.66" in text_explain and "high #62;= 0.66" in mermaid_explain

    # A new threshold applies to the configured tree. Historical formats
    # still use the graph from the original decision, with a policy mismatch.
    policy_path.write_text(original.replace("[0.33, 0.66]", "[0.25, 0.75]"))
    try:
        assert json.loads(inspect("tree", "--json"))["policy"]["complexity_cuts"] == [0.25, 0.75]
        changed = json.loads(inspect("explain", "--last", "--json"))
        assert changed.pop("policy_status") == "differs from current policy" and changed == record
        changed_mermaid = inspect("explain", "--last", "--mermaid")
        assert changed_mermaid == mermaid_explain.replace("matches current policy", "differs from current policy")
        assert json.loads(inspect("tree", "--json"))["policy"]["hash"] != graph["hash"]
        assert saved == {path: path.read_bytes() for path in saved}
    finally:
        policy_path.write_text(original)

    # The same allowlist applies to configured bindings in every format.
    config = policy_path.with_name("redaction.toml")
    config.write_text(original.replace("gpt-6-luna", KEY_MARKER))
    redacted = [inspect("--config", config, "tree", *fmt) for fmt in ([], ["--json"], ["--mermaid"])]
    assert json.loads(redacted[1])["bindings"]["low"]["id"] == "unknown"
    exports = [text_tree, json_tree, mermaid_tree, text_explain, json_explain, mermaid_explain, *redacted]
    assert all(marker not in "\n".join(exports) for marker in (BEFORE, SECOND, TOOL_MARKER, KEY_MARKER))
    for args in (["tree", "--json", "--mermaid"], ["explain", "--json"], ["watch", "--mermaid"]):
        invalid = command([gear, *args], repo, env, check=False)
        assert invalid.returncode == 2 and not invalid.stdout and invalid.stderr.startswith("Usage:")


def check_full_history(gear, repo, env, journal, starts, server):
    saved = {path: path.read_bytes() for path in (journal, starts)}
    before = len(server.requests)
    stats = os.statvfs(journal.parent)
    filler = journal.parent / "capacity-test"
    try:
        with filler.open("xb") as file:
            # Reserve every remaining block on the disposable tmpfs.
            size = stats.f_frsize * stats.f_bavail
            os.posix_fallocate(file.fileno(), 0, size)
            try:
                os.pwrite(file.fileno(), b"x", size)
            except OSError as err:
                assert err.errno == errno.ENOSPC, err
            else:
                raise AssertionError("the history volume still accepts new data")
            result = command([gear, "codex"], repo, env, input=FULL + "\n/why\n/exit\n")
            assert "Decision history could not be saved. local state storage is full." in result.stdout, result
            assert "Fixture complete." in result.stdout and "· completed." in result.stdout
            why = result.stdout.split("thinkgear> Decision t1", 1)
            assert len(why) == 2 and "C=0.5 / 1 = 0.5 · R=0.5 / 1 = 0.5" in why[1]
            assert "Decision history could not be saved." in why[1] and "Saved as" not in why[1]
            assert len(server.requests) == before + 1
            assert server.requests[-1]["input"][-1]["content"][-1]["text"] == FULL
            assert {path: path.read_bytes() for path in saved} == saved
            assert not list(journal.parent.glob("*.tmp"))
            explained = json.loads(command([gear, "explain", "--last", "--json"], repo, env).stdout)
            assert explained["turn_id"] == json.loads(saved[journal].splitlines()[-1])["turn_id"]
    finally:
        filler.unlink(missing_ok=True)


def check_overlapping_sessions(root, gear, repo, env, journal, starts, server, start_watch):
    starting = len(server.requests)
    saved = {path: path.read_bytes() for path in (journal, starts)}
    other_home = root / "second codex"
    other_home.mkdir()
    setup_codex(other_home, server.server_port)
    server.release.clear()
    processes = []
    try:
        viewers = []
        for _ in range(2):
            viewer, output = start_watch()
            processes.append(viewer)
            viewers.append((viewer, output))
            assert output.get(timeout=10).startswith("Watching new decisions for this checkout.")
        launchers = []
        for prompt, session_env in zip(OVERLAPPING, (env, dict(env, CODEX_HOME=str(other_home)))):
            process = subprocess.Popen([gear, "codex"], cwd=repo, env=session_env, text=True,
                                       stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            processes.append(process)
            launchers.append(process)
            process.stdin.write(prompt + "\n/exit\n")
            process.stdin.flush()
        pending = [server.pending.get(timeout=20) for _ in OVERLAPPING]
        assert sorted(item["content"][-1]["text"] for item in pending) == sorted(OVERLAPPING)
        assert all(process.poll() is None for process in launchers)
        assert journal.read_bytes() == saved[journal]
        failed, healthy = viewers
        acknowledgments = [[output.get(timeout=10) for _ in range(4)] for _, output in viewers]
        assert acknowledgments[0] == acknowledgments[1]
        failed[0].kill()
        assert failed[0].wait(timeout=5) == -signal.SIGKILL
        server.release.set()
        consoles = []
        for launcher in launchers:
            stdout, stderr = launcher.communicate(timeout=45)
            assert launcher.returncode == 0 and not stderr and "Fixture complete." in stdout, (stdout, stderr)
            assert "could not be saved" not in stdout
            consoles.append(stdout)
        rows = [*acknowledgments[1], *(healthy[1].get(timeout=10) for _ in OVERLAPPING)]
        healthy[0].send_signal(signal.SIGINT)
        assert healthy[0].wait(timeout=5) == 0 and not healthy[0].stderr.read()
        assert healthy[1].get(timeout=5) is None and failed[1].get(timeout=5) is None

        requests = server.requests[starting:]
        assert sorted(r["input"][-1]["content"][-1]["text"] for r in requests) == sorted(OVERLAPPING)
        by_prompt = {r["input"][-1]["content"][-1]["text"]: r for r in requests}
        for path, prior in saved.items():
            assert path.read_bytes().startswith(prior)
        finals = [json.loads(line) for line in journal.read_bytes()[len(saved[journal]):].splitlines()]
        live = [json.loads(line) for line in starts.read_bytes()[len(saved[starts]):].splitlines()]
        assert len(finals) == len(live) == 2
        assert {rec["turn_id"] for rec in live} == {rec["turn_id"] for rec in finals}
        assert len({rec["session"] for rec in finals}) == len({rec["turn_id"] for rec in finals}) == 2
        for rec in finals:
            assert rec["number"] == 1 and rec["dispatch"] == "finished" and rec["turn_status"] == "completed"
            decision_id = f't1-{rec["session"]}'
            console_index, = [index for index, console in enumerate(consoles) if decision_id in console]
            assert rec["turn_id"] in consoles[console_index]
            requested = by_prompt[OVERLAPPING[console_index]]
            assert (requested["model"], requested["reasoning"]["effort"]) == (
                rec["requested"]["model"], rec["requested"]["effort"])
            events = [row for row in rows if row.split(" · ")[1] == decision_id]
            assert [row.split(" · ")[0] for row in events] == ["Selection", "Host confirmation", "Completion"]
            assert rec["turn_id"] in events[1]
            explained = json.loads(command([gear, "explain", decision_id, "--json"], repo, env).stdout)
            assert explained["decision_id"] == decision_id and explained["turn_id"] == rec["turn_id"]
        ambiguous = command([gear, "explain", "t1"], repo, env, check=False)
        assert ambiguous.returncode == 1 and "ambiguous across sessions" in ambiguous.stderr
        assert not any(prompt in "\n".join(rows) + journal.read_text() + starts.read_text() for prompt in OVERLAPPING)
        assert not list(journal.parent.glob("*.tmp"))
    finally:
        server.release.set()
        for process in processes:
            if process.poll() is None:
                process.kill()
                process.wait(timeout=5)


def run_trial(root, gear, codex, server, state, full_history):
    repo, codex_home, bin_dir, home = (root / name for name in ("repo", "codex", "bin", "home"))
    for path in (repo, codex_home, bin_dir, home):
        path.mkdir()
    (bin_dir / "codex").symlink_to(codex)
    env = dict(PATH=f"{bin_dir}:{os.environ['PATH']}", HOME=str(home), CODEX_HOME=str(codex_home),
               XDG_CONFIG_HOME=str(root / "config"), XDG_STATE_HOME=str(state),
               XDG_CACHE_HOME=str(root / "cache"), XDG_DATA_HOME=str(root / "data"),
               LANG="C.UTF-8", GIT_CONFIG_NOSYSTEM="1", JEV_API_KEY=KEY_MARKER)
    git(repo, env, "init", "-q", "--template=")
    (repo / "README.md").write_text(TOOL_MARKER + "\n")
    (repo / ".env").write_text(KEY_MARKER + "\n")
    (repo / "timeout.py").write_text("TIMEOUT = 10\n")
    setup_codex(codex_home, server.server_port)
    command([gear, "config", "init"], repo, env)
    policy_path = root / "config/thinkgear/thinkgear.toml"
    policy = (policy_path.read_text().replace('provider = "openai"', 'provider = "fixture"')
              .replace("What kind of change or investigation is required?", KEY_MARKER))
    policy_path.write_text(policy)
    journal = journal_path(repo, env)
    starts = journal.with_suffix(".jsonl.started")

    watch_env = dict(env, PATH=str(root / "empty-path"))

    def start_watch(*args):
        lines = queue.Queue()
        process = subprocess.Popen([gear, "watch", *args], cwd=repo, env=watch_env, text=True,
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE)

        def read_watch():
            for line in process.stdout:
                lines.put(line.rstrip("\n"))
            lines.put(None)

        threading.Thread(target=read_watch, daemon=True).start()
        return process, lines

    json_watcher, json_output = start_watch("--json")
    watcher, output = start_watch()
    launcher = None
    try:
        assert output.get(timeout=10).startswith("Watching new decisions for this checkout.")
        launcher = subprocess.Popen([gear, "codex"], cwd=repo, env=env, text=True,
                                    stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        launcher.stdin.write("\n".join([HELD, BEFORE, "/why", "/model medium low", SECOND, "/why", "/exit", ""]))
        launcher.stdin.flush()
        selection, confirmation = (output.get(timeout=20) for _ in range(2))
        first_id = selection.split(" · ")[1]
        assert selection.startswith(f"Selection · {first_id} · fixture · low slot · gpt-6-luna · low effort")
        assert confirmation.startswith(f"Host confirmation · {first_id} · Codex acknowledged turn ")
        assert "settings fixture · gpt-6-luna · low effort" in confirmation
        native_id = confirmation.split(" · ")[2].removeprefix("Codex acknowledged turn ")
        json_rows = [json_output.get(timeout=10) for _ in range(2)]
        selected, confirmed = map(json.loads, json_rows)
        assert selected["event"] == "selection" and selected["decision_id"] == first_id
        assert selected["selection"]["requested"] == dict(provider="fixture", model="gpt-6-luna", effort="low")
        assert confirmed["event"] == "host_confirmation" and confirmed["decision_id"] == first_id
        assert confirmed["host"]["turn_id"] == native_id
        assert confirmed["host"]["configured"] == selected["selection"]["requested"]
        assert TOOL_MARKER in server.pending.get(timeout=20)["output"]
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
        assert server.requests[2]["model"] == "gpt-6.2-sol"
        assert server.requests[2]["reasoning"]["effort"] == "low"

        watcher.send_signal(signal.SIGCONT)
        rows = [selection, confirmation, *(output.get(timeout=10) for _ in range(4))]
        for decision in (first_id, second_id):
            assert [r.split(" · ")[0] for r in rows if r.split(" · ")[1] == decision] == [
                "Selection", "Host confirmation", "Completion"]
            assert f"Completion · {decision} · Codex completed · observed model unknown" in rows
            explain = command([gear, "explain", decision], repo, watch_env).stdout
            assert f"Recorded decision · {decision}" in explain and "Codex settings" in explain
        json_rows.extend(json_output.get(timeout=10) for _ in range(4))
        events = [json.loads(row) for row in json_rows]
        for decision in (first_id, second_id):
            assert [event["event"] for event in events if event["decision_id"] == decision] == [
                "selection", "host_confirmation", "completion"]
        final, = [e for e in events if e["decision_id"] == second_id and e["event"] == "completion"]
        check_exports(gear, repo, watch_env, policy_path, policy,
                      {path: path.read_bytes() for path in (starts, journal)}, final)
        assert all(marker not in "\n".join(rows + json_rows) + starts.read_text() + journal.read_text()
                   for marker in (BEFORE, SECOND, TOOL_MARKER, KEY_MARKER))

        # A start acknowledgment in single-request mode carries no settings readback.
        command([gear, "codex", "--single-request"], repo, env, input=SECOND + "\n/exit\n")
        single = [output.get(timeout=10) for _ in range(3)]
        assert [r.split(" · ")[0] for r in single] == ["Selection", "Host confirmation", "Completion"]
        assert len({r.split(" · ")[1] for r in single}) == 1
        assert single[1].endswith("settings readback unavailable")
        events = [json.loads(json_output.get(timeout=10)) for _ in range(3)]
        assert [e["event"] for e in events] == ["selection", "host_confirmation", "completion"]
        assert len({e["decision_id"] for e in events}) == 1
        assert events[1]["host"]["configured"] is None

        # Disabling history prevents new live and final records while routing still works.
        policy_path.write_text(policy.replace("history_turns = 100", "history_turns = 0"))
        saved = starts.read_bytes(), journal.read_bytes()
        command([gear, "codex"], repo, env, input=SECOND + "\n/exit\n")
        assert len(server.requests) == 5
        assert (starts.read_bytes(), journal.read_bytes()) == saved
        for viewer, lines in ((watcher, output), (json_watcher, json_output)):
            viewer.send_signal(signal.SIGINT)
            assert viewer.wait(timeout=10) == 0 and not viewer.stderr.read()
            assert lines.get(timeout=5) is None, "The viewer printed a duplicate or an unexpected decision"
    finally:
        server.release.set()
        for process in (launcher, watcher, json_watcher):
            if process and process.poll() is None:
                process.kill()
                process.wait(timeout=5)

    policy_path.write_text(policy)
    if full_history:
        check_full_history(gear, repo, env, journal, starts, server)
    check_overlapping_sessions(root, gear, repo, env, journal, starts, server, start_watch)
    command([gear, "history", "clear"], repo, watch_env)
    assert not starts.exists() and not journal.exists()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("gear", type=lambda path: Path(path).resolve(strict=True))
    parser.add_argument("codex", type=lambda path: Path(path).resolve(strict=True))
    parser.add_argument("--history-volume", type=Path, help="empty disposable mount (at most 1 MiB) for the ENOSPC check")
    args = parser.parse_args()
    if {name for _, name in socket.if_nameindex()} != {"lo"}:
        parser.error("run inside a network namespace with only loopback")
    volume = args.history_volume
    if volume is not None:
        if not volume.is_mount() or any(volume.iterdir()):
            parser.error("--history-volume must be an empty disposable mount")
        blocks = os.statvfs(volume)
        if not 0 < blocks.f_blocks * blocks.f_frsize <= 1048576:
            parser.error("--history-volume must have at most 1 MiB of space")
    with tempfile.TemporaryDirectory(prefix="thinkgear-watch-") as temp, \
            tempfile.TemporaryDirectory(prefix="thinkgear-watch-state-", dir=volume) as state, \
            ThreadingHTTPServer(("127.0.0.1", 0), GatedResponses) as server:
        server.requests = []
        server.pending = queue.Queue()
        server.release = threading.Event()
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            run_trial(Path(temp), args.gear, args.codex, server, Path(state), volume is not None)
        finally:
            server.shutdown()
    print("Inspection exports, paused and killed viewers, and overlapping Codex sessions passed.")
    if volume is not None:
        print("Full history volume preserved prior records and did not interrupt delivery.")


if __name__ == "__main__":
    main()
