"""Run with absolute paths to a built thinkgear binary and OpenCode V2."""

import argparse
import json
import os
import subprocess
import tempfile
import threading
import time
from base64 import b64encode
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import ProxyHandler, Request, build_opener


PROVIDER = "zai-coding-plan"
PICKER = "glm-5.3-flash"
TOPIC = "glm-5.4"
PUBLIC = "PUBLIC-STATUS-MARKER"
PROTECTED = "SYNTHETIC-PRIVATE-MARKER"
READ = "Investigate the violet compass read fixture. Read README.md and reply with the status word."
POLICY = "Investigate the violet compass policy fixture. Read the protected data file."
ORDINARY = "Fix a typo in README.md in theory only."
QUEUED = "Investigate the violet compass fixture and identify a likely cause."
CANCELLED = "Fix a typo in README.md for the cancelled item."
LOCKED = "Fix a typo in README.md for the synthetic checkout lock check."
PRIVACY_NOTICE = "OpenCode privacy is unavailable. Keep private input out of OpenCode."


def run_trial(root, gear, opencode, previous):
    repo = root / "repo"
    repo.mkdir()
    (repo / "README.md").write_text(PUBLIC + "\n")
    (repo / ".env").write_text(PROTECTED + "\n")
    password = "gear28-test"
    settings = {name: str(root / name.lower()) for name in ("CONFIG", "DATA", "CACHE", "STATE")}
    env = {
        "PATH": os.environ["PATH"], "HOME": str(root / "home"),
        "OPENCODE_SERVER_PASSWORD": password, "FIXTURE_API_KEY": "synthetic-gear28",
        **{f"XDG_{name}_HOME": path for name, path in settings.items()},
    }
    subprocess.run(["git", "init", "-q"], cwd=repo, env=env, check=True)
    config = root / "config/opencode"
    fixture = config / "plugins/fixture"
    fixture.mkdir(parents=True)
    calls = []

    class Model(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_POST(self):
            if self.path != "/v1/chat/completions":
                self.send_error(404)
                return
            request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            users = [m["content"] for m in request["messages"] if m["role"] == "user"]
            tools = [m["content"] for m in request["messages"] if m["role"] == "tool"]
            calls.append((request["model"], request.get("reasoning_effort"), users, tools))
            delta, finish = {"role": "assistant", "content": "Fixture complete."}, "stop"
            if tuple(users) in ((READ,), (POLICY,)) and not tools:
                path = repo / ("README.md" if users[0] == READ else ".env")
                delta = {"role": "assistant", "tool_calls": [{
                    "id": "call_file", "type": "function", "index": 0,
                    "function": {"name": "read", "arguments": json.dumps({"path": str(path)})},
                }]}
                finish = "tool_calls"
            header = {"id": "chatcmpl-fixture", "object": "chat.completion.chunk",
                      "created": 1, "model": request["model"]}
            events = [{"index": 0, "delta": delta, "finish_reason": None},
                      {"index": 0, "delta": {}, "finish_reason": finish}]
            data = "".join("data: " + json.dumps({**header, "choices": [event]}) + "\n\n"
                           for event in events) + "data: [DONE]\n\n"
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Content-Length", str(len(data.encode())))
            self.end_headers()
            self.wfile.write(data.encode())

    with ThreadingHTTPServer(("127.0.0.1", 0), Model) as model:
        endpoint = f"http://127.0.0.1:{model.server_address[1]}/v1"
        threading.Thread(target=model.serve_forever, daemon=True).start()
        try:
            exercise_host(root, repo, env, config, fixture, endpoint, calls, gear, opencode, previous)
        finally:
            model.shutdown()


def exercise_host(root, repo, env, config, fixture, endpoint, calls, gear, opencode, previous):
    (fixture / "index.ts").write_text(r'''
import { appendFileSync, existsSync, writeFileSync } from "node:fs"
export default { id: "gear28-fixture", async setup(ctx) {
  await ctx.session.hook("title", (event) => { event.result = "Synthetic trial" })
  await ctx.session.hook("retry", (event) => { event.decision = { retry: false } })
  await ctx.session.hook("http.request", (event) => {
    if (event.kind !== "primary" || !event.request.url.startsWith(ENDPOINT + "/")) {
      throw new Error("Request outside fixture scope")
    }
    appendFileSync(ROOT + "/models.jsonl", JSON.stringify(event.model) + "\n")
  })
  await ctx.tool.hook("execute.before", async (event) => {
    if (event.tool !== "read" || !event.input?.path?.endsWith("/README.md")) return
    writeFileSync(ROOT + "/tool-started", "")
    for (let i = 0; i < 400; i++) {
      if (existsSync(ROOT + "/release-tool")) return
      await new Promise(resolve => setTimeout(resolve, 25))
    }
    throw new Error("Fixture tool was never released")
  })
}}
'''.replace("ENDPOINT", json.dumps(endpoint)).replace("ROOT", json.dumps(str(root))))

    def rule(action, resource, effect):
        return dict(action=action, resource=resource, effect=effect)

    host_policy = config / "opencode.jsonc"
    host_policy.write_text(json.dumps({
        "model": f"{PROVIDER}/{PICKER}", "small_model": f"{PROVIDER}/{PICKER}",
        "providers": {name: {"env": ["FIXTURE_API_KEY"], "settings": {"baseURL": endpoint}}
                      for name in (PROVIDER, "zai")},
        "permissions": [rule("*", "*", "deny"), rule("read", "*", "allow")],
        "policies": [
            rule("provider.use", "*", "deny"), rule("provider.use", PROVIDER, "allow"),
            rule("tool.use", "read:.env", "deny"), rule("tool.use", "read:*/.env", "deny"),
            rule("tool.use", "external_directory:*", "deny"),
        ],
    }))
    original_policy = host_policy.read_bytes()

    def doctor():
        result = subprocess.check_output([gear, "doctor", "opencode"], cwd=repo, env=env, text=True)
        assert result.startswith(PRIVACY_NOTICE + "\n")
        return result

    assert "Install the plugin" in doctor()
    if previous:
        subprocess.run([previous, "install", "opencode"], cwd=repo, env=env, check=True,
                       stdout=subprocess.DEVNULL)
    install = subprocess.check_output([gear, "install", "opencode"], cwd=repo, env=env, text=True)
    assert PRIVACY_NOTICE in install and "Open or reload" in doctor()
    installed = config / "plugins/thinkpixelgear/index.ts"
    source = Path(__file__).resolve().parents[1] / "cmd/thinkgear/plugins/thinkpixelgear.ts"
    assert installed.read_bytes().partition(b"\n")[2] == source.read_bytes().partition(b"\n")[2]
    subprocess.run([gear, "config", "init"], cwd=repo, env=env, check=True, stdout=subprocess.DEVNULL)
    policy = root / "config/thinkgear/thinkgear.toml"
    rules = policy.read_text().replace(
        'metrics = ["complexity", "reasoning"]',
        'metrics = ["complexity", "reasoning", "sensitive"]\nsensitive_phrases = ["violet compass"]',
    ).replace("open_investigation = [0.95, 0.90]",
              "open_investigation = [0.95, 0.90]\nquoted_fixture_investigation = [0.95, 0.90, 1.0]")
    policy.write_text(rules + f'''
[opencode]
checkout = {json.dumps(str(repo))}
provider = "{PROVIDER}"
[opencode.sensitive]
id = "{TOPIC}"
variants = ["low"]
[opencode.low]
id = "{PICKER}"
variants = ["high"]
''')
    subprocess.run([gear, "config", "validate"], cwd=repo, env=env, check=True, stdout=subprocess.DEVNULL)

    server = subprocess.Popen([opencode, "serve", "--stdio", "--hostname", "127.0.0.1", "--port", "0"],
                              cwd=repo, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                              stderr=subprocess.DEVNULL, text=True)
    try:
        url = json.loads(server.stdout.readline())["url"].rstrip("/")
        auth = b64encode(f'opencode:{env["OPENCODE_SERVER_PASSWORD"]}'.encode()).decode()
        opener = build_opener(ProxyHandler({}))

        def api(path, body=None, method=None):
            data = None if body is None else json.dumps(body).encode()
            request = Request(url + path, data=data, method=method,
                              headers={"Content-Type": "application/json", "Authorization": "Basic " + auth})
            with opener.open(request, timeout=8) as response:
                return json.loads(response.read() or b"null")

        check_turns(root, repo, api, calls, doctor)
        assert host_policy.read_bytes() == original_policy
    finally:
        server.terminate()
        server.wait(timeout=5)

    check_offline(root, repo, env, gear, policy)
    subprocess.run([gear, "uninstall", "opencode"], cwd=repo, env=env, check=True, stdout=subprocess.DEVNULL)
    assert not installed.exists() and (fixture / "index.ts").exists()
    assert host_policy.read_bytes() == original_policy


def check_offline(root, repo, env, gear, policy):
    env = dict(env, PATH=str(root / "empty-path"))

    def inspect(*args):
        return subprocess.check_output([gear, *args], cwd=repo, env=env, text=True, timeout=10)

    journal, = (root / "state/thinkgear/history").glob("*.jsonl")
    history = journal.read_bytes()
    candidate = root / "candidate.toml"
    candidate.write_text(policy.read_text().replace('variants = ["high"]', 'variants = ["max"]'))
    candidate_bytes = candidate.read_bytes()
    original = inspect("--config", candidate, "explain", "--last")
    replay = inspect("--config", candidate, "replay")
    assert replay.count("Shadow recommendation") == len(history.splitlines())
    assert any(line.startswith("  Original") and line.endswith(f"{PICKER} · high effort") for line in replay.splitlines())
    assert any(line.startswith("  Replayed") and line.endswith(f"{PICKER} · max effort") for line in replay.splitlines())
    assert "First change · models · effort ladder or default" in replay
    stats = inspect("stats")
    assert stats.strip() == "No saved ordinary turns for this checkout."
    assert inspect("--config", candidate, "explain", "--last") == original
    assert journal.read_bytes() == history and candidate.read_bytes() == candidate_bytes
    assert all(value not in original + replay + stats for value in (READ, ORDINARY, CANCELLED, LOCKED, PROTECTED))
    print("OpenCode offline replay, report redaction and plugin removal passed.", flush=True)


def check_turns(root, repo, api, calls, doctor):
    def eventually(check):
        deadline = time.monotonic() + 8
        while time.monotonic() < deadline:
            if check():
                return
            time.sleep(.025)
        raise AssertionError("OpenCode did not reach the expected fixture state")

    def selection(model, variant, provider=PROVIDER):
        return dict(id=model, variant=variant, providerID=provider)

    def session():
        return api("/api/session", {"directory": str(repo), "model": selection(PICKER, "max")})["data"]["id"]

    def send(sid, text, delivery="steer"):
        return api(f"/api/session/{sid}/prompt", {"text": text, "delivery": delivery})["data"]["id"]

    def transcript(sid):
        api(f"/api/experimental/session/{sid}/wait", {})
        return api(f"/api/session/{sid}/context")["data"]

    def assistant_models(messages):
        return [m["model"] for m in messages if m["type"] == "assistant"]

    def expect_requests(start, expected):
        assert [(model, effort) for model, effort, _, _ in calls[start:]] == expected

    def inbox(sid):
        return [item["id"] for item in api(f"/api/session/{sid}/inbox")["data"]]

    def gated_read():
        started.unlink(missing_ok=True)
        release.unlink(missing_ok=True)
        sid = session()
        mid = send(sid, READ)
        eventually(started.exists)
        return sid, mid

    eventually(lambda: {"thinkpixelgear", "gear28-fixture"} <= {
        p["id"] for p in api("/api/plugin")["data"] if p["state"]["status"] == "active"
    })
    eventually(lambda: "Prompt hook: registered" in doctor())
    assert not calls
    started, release = root / "tool-started", root / "release-tool"
    sid, initial = gated_read()
    pending = send(sid, ORDINARY, "queue")
    cancelled = send(sid, CANCELLED, "queue")
    last = send(sid, QUEUED, "queue")
    assert inbox(sid) == [pending, cancelled, last] and len(calls) == 1
    api(f"/api/session/{sid}/inbox/{cancelled}", method="DELETE")
    assert inbox(sid) == [pending, last]
    release.touch()
    messages = transcript(sid)
    assert [m["id"] for m in messages if m["type"] == "user"] == [initial, pending, last]
    expect_requests(0, [(TOPIC, "low"), (TOPIC, "low"), (PICKER, "high"), (TOPIC, "low")])
    assert assistant_models(messages) == [selection(model, effort) for model, effort, _, _ in calls]
    assert calls[1][2] == [READ] and PUBLIC in str(calls[1][3])
    assert all(CANCELLED not in users for _, _, users, _ in calls)

    start = len(calls)
    steered_session, first = gated_read()
    steered = send(steered_session, ORDINARY)
    assert inbox(steered_session) == [steered]
    release.touch()
    messages = transcript(steered_session)
    assert [m["id"] for m in messages if m["type"] == "user"] == [first, steered]
    expect_requests(start, [(TOPIC, "low"), (PICKER, "max")])
    assert assistant_models(messages) == [selection(TOPIC, "low"), selection(PICKER, "max")]
    assert calls[-1][2] == [READ, ORDINARY] and PUBLIC in str(calls[-1][3])
    send(steered_session, ORDINARY)
    assert assistant_models(transcript(steered_session))[-1] == selection(PICKER, "high")

    # Native policy rejects the synthetic protected file despite the read permission.
    start = len(calls)
    sid = session()
    send(sid, POLICY)
    assert assistant_models(transcript(sid)) == [selection(TOPIC, "low")] * 2
    expect_requests(start, [(TOPIC, "low"), (TOPIC, "low")])
    assert "Blocked by configuration policy" in str(calls[-1][3])
    assert PROTECTED not in str(calls)
    start = len(calls)
    sid = session()
    api(f"/api/session/{sid}/model", {"model": selection(PICKER, "max", "zai")})
    send(sid, ORDINARY)
    assert transcript(sid)[-1]["outcome"] == "failed"
    try:
        api(f"/api/session/{sid}/generate", {
            "prompt": "Synthetic auxiliary check", "model": selection(PICKER, "max", "zai"),
        })
    except HTTPError as error:
        assert error.code == 503 and "Model unavailable" in json.load(error)["message"]
    else:
        raise AssertionError("OpenCode generated with a denied provider")
    assert len(calls) == start
    models = [json.loads(line) for line in (root / "models.jsonl").read_text().splitlines()]
    assert models == [selection(model, effort) for model, effort, _, _ in calls]

    journal, = (root / "state/thinkgear/history").glob("*.jsonl")
    history = journal.read_text()
    records = [json.loads(line) for line in history.splitlines()]
    assert len(records) == 9 and all(r["dispatch"] == "opencode_shadow" for r in records)
    digest = sha256(f"{steered_session}\0{steered}".encode()).hexdigest()
    recommendation, = (r for r in records if r["admission_id"] == digest)
    assert recommendation["requested"] == dict(provider=PROVIDER, model=PICKER, effort="high")
    assert all(value not in history for value in (READ, ORDINARY, CANCELLED, PROTECTED, steered_session, steered))

    # A ThinkPixelGear checkout lock skips scoring. OpenCode still owns delivery.
    eventually(lambda: "Live compatibility confirmed" in doctor())
    lock_dir = root / "state/thinkgear/privacy"
    lock_dir.mkdir(mode=0o700)
    checkout_digest = sha256(os.fsencode(repo.resolve())).hexdigest()
    (lock_dir / f"{checkout_digest}.lock").touch(mode=0o600)
    start = len(calls)
    sid = session()
    send(sid, LOCKED)
    assert assistant_models(transcript(sid)) == [selection(PICKER, "max")]
    assert calls[start:] == [(PICKER, "max", [LOCKED], [])]
    assert journal.read_text() == history
    print("OpenCode overlap, cancellation, same-provider routing, native policy and privacy diagnostics passed.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("thinkgear", type=Path)
    parser.add_argument("opencode", type=Path)
    parser.add_argument("--previous", type=Path, help="GEAR-027 binary for the managed upgrade check")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="thinkgear-opencode-") as directory:
        run_trial(Path(directory), args.thinkgear.resolve(), args.opencode.resolve(),
                  args.previous.resolve() if args.previous else None)
