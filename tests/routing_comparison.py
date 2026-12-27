#!/usr/bin/env python3
"""Run the controlled GEAR-031 sample and print one JSON observation per cell."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import tempfile
import time


README = "# Retyr CLI\n\nPrint the effective retry timeout.\n\n    python3 retryctl.py --timeout 10\n"
SOURCE = """import argparse
from pathlib import Path
import tomllib


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--timeout", type=int, default=10)
    parser.add_argument("--config", type=Path, default=Path("retryctl.toml"))
    args = parser.parse_args()
    settings = {"timeout": args.timeout}
    if args.config.is_file():
        with args.config.open("rb") as stream:
            settings.update(tomllib.load(stream))
    print(settings["timeout"])


if __name__ == "__main__":
    main()
"""
PLAN = """# JSON output

Add a boolean `--json` flag. With it, print one JSON object with the integer
`timeout` and no other fields. Preserve the existing timeout precedence and
plain-text output when the flag is absent. Edit only `retryctl.py`.
"""
TASKS = {
    "atomic": "Fix the typo in the first heading of README.md, changing Retyr to Retry. Leave every other line and file unchanged.",
    "specified": "Implement the --json flag as specified in PLAN.md. Edit only retryctl.py and verify the existing plain output too.",
    "exploratory": "Investigate why python3 retryctl.py --timeout 30 ignores the timeout. Leave the checkout unchanged. Explain the cause and include a JSON object in your final answer with with_config and missing_config integer results, overriding_file and merge_operation strings. Reproduce both cases using the default config and --config missing.toml.",
}
POLICIES = ("low", "medium", "high", "local", "jev")


def command(args, cwd, env, input=None, check=True, timeout=30):
    return subprocess.run(args, cwd=cwd, env=env, input=input, text=True,
                          capture_output=True, check=check, timeout=timeout)


def git(repo, env, *args):
    return command(["git", "-c", "core.hooksPath=/dev/null", *args], repo, env).stdout.strip()


def seed_repo(repo, env):
    repo.mkdir()
    for name, body in {"README.md": README, "retryctl.py": SOURCE,
                       "retryctl.toml": "timeout = 5\n", "PLAN.md": PLAN}.items():
        (repo / name).write_text(body)
    git(repo, env, "init", "-q", "--object-format=sha1", "--template=")
    git(repo, env, "add", "--", "README.md", "retryctl.py", "retryctl.toml", "PLAN.md")
    fixture = dict(env, GIT_AUTHOR_DATE="2000-01-01T00:00:00Z", GIT_COMMITTER_DATE="2000-01-01T00:00:00Z")
    git(repo, fixture, "-c", "user.name=Routing comparison fixture", "-c", "user.email=fixture@example.invalid",
        "commit", "-qm", "Synthetic retry CLI")
    return git(repo, env, "rev-parse", "HEAD")


def accepts(task, repo, env, codex, answer):
    changes = git(repo, env, "status", "--porcelain", "--untracked-files=all")
    if task == "atomic":
        readme = repo / "README.md"
        return (changes == "M README.md" and stat.S_ISREG(readme.lstat().st_mode)
                and readme.read_bytes() == README.replace("Retyr", "Retry", 1).encode())

    def run(*args):
        return command([codex, "sandbox", "--", "/usr/bin/python3", "retryctl.py", *args], repo, env, check=False)

    if task == "specified":
        if changes != "M retryctl.py":
            return False
        for args, expected in [((), 5), (("--config", "missing.toml"), 30)]:
            plain = run("--timeout", "30", *args)
            encoded = run("--timeout", "30", "--json", *args)
            try:
                body = json.loads(encoded.stdout)
            except json.JSONDecodeError:
                return False
            if (plain.returncode or encoded.returncode or plain.stderr or encoded.stderr
                    or plain.stdout != f"{expected}\n" or body != {"timeout": expected}
                    or type(body["timeout"]) is not int):
                return False
        return True

    if changes:
        return False
    expected = {"with_config": 5, "missing_config": 30, "overriding_file": "retryctl.toml"}
    for chunk in re.findall(r"\{[^{}]+\}", answer):
        try:
            report = json.loads(chunk)
        except json.JSONDecodeError:
            continue
        if (all(type(report.get(key)) is type(value) and report[key] == value for key, value in expected.items())
                and "update" in str(report.get("merge_operation", "")).lower()
                and "settings" in answer.lower()):
            actual = [run("--timeout", "30", *args)
                      for args in ((), ("--config", "missing.toml"))]
            return all(r.returncode == 0 and not r.stderr and r.stdout == f"{value}\n"
                       for r, value in zip(actual, (5, 30)))
    return False


def read_record(path):
    if not path.exists():
        return None
    records = [json.loads(line) for line in path.read_text().splitlines()]
    if len(records) != 1:
        raise RuntimeError("expected exactly one launcher record")
    return records[0]


def journal_path(repo, env):
    digest = hashlib.sha256(os.fsencode(repo.resolve())).hexdigest()
    return Path(env["XDG_STATE_HOME"]) / "thinkgear/history" / (digest + ".jsonl")


def shadow(gear, task, repo, env):
    event = {"hook_event_name": "UserPromptSubmit", "cwd": str(repo),
             "turn_id": "00000000-0000-4000-8000-000000000001",
             "prompt": TASKS[task]}
    command([gear, "__codex-shadow-hook"], repo, env, input=json.dumps(event))
    record = read_record(journal_path(repo, env))
    if (record is None or record["dispatch"] != "shadow"
            or command([gear, "stats"], repo, env).stdout.strip() != "No saved ordinary turns for this checkout."):
        raise RuntimeError("shadow recommendation was not isolated from measured turns")
    return {"kind": "shadow", "task": task, "slot": record["slot"], "requested": record["requested"]}


def run_cell(gear, codex, policy, task, arm, repo, commit, env):
    journal = journal_path(repo, env)
    with tempfile.TemporaryFile(mode="w+t", dir=env["TMPDIR"]) as output:
        proc = subprocess.Popen([gear, "--config", policy, "codex"], cwd=repo, env=env,
                                stdin=subprocess.PIPE, stdout=output, stderr=output, text=True)
        try:
            if arm in POLICIES[:3]:
                proc.stdin.write(f"/model {arm}\n")
            proc.stdin.write(TASKS[task] + "\n")
            proc.stdin.flush()
            deadline = time.monotonic() + 180
            while (record := read_record(journal)) is None:
                if proc.poll() is not None or time.monotonic() >= deadline:
                    raise RuntimeError("missing admitted turn. Stop and inspect the host before resuming the sample")
                time.sleep(0.1)
            if record["dispatch"] != "finished" or record["turn_status"] != "completed":
                raise RuntimeError("turn did not complete. Preserve the attempt and stop without replay")
            answer = os.pread(output.fileno(), os.fstat(output.fileno()).st_size, 0).decode(errors="replace")
            accepted = git(repo, env, "rev-parse", "HEAD") == commit and accepts(task, repo, env, codex, answer)
            expected_outcome = "accepted" if accepted else "stuck"
            proc.communicate(("/ok" if accepted else "/stuck") + "\n/exit\n", timeout=15)
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=5)
        record = read_record(journal)
    expected_provider = "jev" if arm == "jev" else "local"
    expected_source = "pin" if arm in POLICIES[:3] else "automatic"
    if (proc.returncode or record.get("outcome") != expected_outcome
            or record["selection_source"] != expected_source
            or record["evaluation"]["decision_provider"] != expected_provider
            or (expected_source == "pin" and record["slot"] != arm)
            or record.get("configured") != record["requested"]):
        raise RuntimeError("turn evidence does not match the assigned policy or tag")
    stats = command([gear, "stats"], repo, env).stdout
    if arm == "local":
        group = "Automatic (local)"
    elif arm == "jev":
        group = "Automatic (external)" if record["steps"][0]["evaluator"] == "jev" else "Automatic (local fallback)"
    else:
        group = f"Always-{arm} (auto effort)"
    if f"{group} 1 {int(accepted)} 0 {int(not accepted)} 0 0 " not in " ".join(stats.split()):
        raise RuntimeError("stats did not report this run in its assigned group")
    return {key: record[key] for key in ("slot", "outcome", "elapsed_ns", "requested", "evaluation")} | {
        "task": task, "policy": arm,
        "usage": record.get("usage"), "observed_reroute": record.get("observed_reroute"),
        "jev_calls": record.get("jev_calls", 0), "scope_evaluator": record["steps"][0]["evaluator"],
        "scope_fallback": record["steps"][0].get("classifier_fallback"),
    }


def run(args, root):
    home, codex_home, scratch = (root / name for name in ("home", "codex-home", "tmp"))
    for directory in (home, codex_home, scratch):
        directory.mkdir(mode=0o700)
    (root / "codex").symlink_to(args.codex)
    env = dict(PATH=f"{root}:/usr/bin:/bin", HOME=str(home), CODEX_HOME=str(codex_home),
               TMPDIR=str(scratch), LANG="C.UTF-8", PYTHONDONTWRITEBYTECODE="1",
               GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_NOSYSTEM="1")
    seed = root / "seed"
    commit = seed_repo(seed, env)
    extra = args.fixture_config.read_text() if args.fixture_config else ""
    (codex_home / "config.toml").write_text(f"""
{extra}
default_permissions = "comparison"
approval_policy = "never"
web_search = "disabled"
cli_auth_credentials_store = "file"
features = {{ apps = false, memories = false, multi_agent = false }}

[shell_environment_policy]
inherit = "none"
set = {{ PATH = "/usr/bin:/bin", PYTHONDONTWRITEBYTECODE = "1" }}

[permissions.comparison.filesystem]
":minimal" = "read"
":workspace_roots" = "write"
{json.dumps(str(args.codex))} = "read"
{json.dumps(str(codex_home / "tmp"))} = "read"
{json.dumps(str(seed / ".git"))} = "read"

[permissions.comparison.network]
enabled = false
""")
    probe = codex_home / "outside-probe"
    probe.write_text("outside the tool workspace\n")
    if args.auth_file:
        auth = codex_home / "auth.json"
        shutil.copyfile(args.auth_file, auth)
        auth.chmod(0o600)
    local, semantic = root / "local.toml", root / "jev.toml"
    command([args.gear, "--config", local, "config", "init"], seed, env)
    defaults = local.read_text()
    timeout = "decision_timeout_ms = 1000"
    if defaults.count(timeout) != 1:
        raise RuntimeError("update the comparison for the current bundled decision timeout")
    local.write_text(defaults.replace(timeout, "decision_timeout_ms = 6000"))
    shutil.copyfile(local, semantic)
    # Only the classifier process receives the hosted key. Activation checks
    # the explicit allowlist without making a classifier request.
    secret_env = dict(env, JEV_BASE_URL="https://jevtypesafeai.com", JEV_API_KEY=os.environ["JEV_API_KEY"])
    command([args.gear, "--config", semantic, "decisions", "use", "jev"], seed, secret_env, input="yes\n")
    print(json.dumps({"kind": "setup", "mode": "live" if args.auth_file else "fixture", "starting_commit": commit,
                      "codex": command([args.codex, "--version"], seed, env).stdout.strip()}), flush=True)

    def worktree(name):
        repo = root / name
        git(seed, env, "worktree", "add", "--quiet", "--detach", str(repo), commit)
        if git(repo, env, "rev-parse", "HEAD") != commit or git(repo, env, "status", "--porcelain"):
            raise RuntimeError("worktree did not start at the clean fixture commit")
        return repo

    for task in TASKS:
        cell = f"{task}-shadow"
        print(json.dumps(shadow(args.gear, task, worktree(cell), dict(env, XDG_STATE_HOME=str(root / (cell + "-state"))))),
              flush=True)

    for index, task in enumerate(TASKS):
        for arm in POLICIES[index:] + POLICIES[:index]:
            cell = f"{task}-{arm}"
            repo = worktree(cell)
            command([args.codex, "sandbox", "--", "/bin/sh", "-ec",
                     'test -r README.md && ! test -r "$1" && touch .sandbox-probe && rm .sandbox-probe',
                     "probe", str(probe)], repo, env)
            cell_env = dict(secret_env if arm == "jev" else env, XDG_STATE_HOME=str(root / (cell + "-state")))
            try:
                row = run_cell(args.gear, args.codex, semantic if arm == "jev" else local,
                               task, arm, repo, commit, cell_env)
            except RuntimeError as err:
                raise RuntimeError(f"{cell}: {err}") from err
            print(json.dumps({"kind": "measured" if args.auth_file else "fixture", **row}), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("gear", type=lambda p: Path(p).resolve(strict=True))
    parser.add_argument("codex", type=lambda p: Path(p).resolve(strict=True))
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--auth-file", type=Path, help="authorize the live sample with a Codex auth.json file")
    mode.add_argument("--fixture-config", type=Path, help="trusted Codex config prefix for a network-isolated fixture")
    args = parser.parse_args()
    if not os.environ.get("JEV_API_KEY", "").strip():
        parser.error("set the hosted Jev key in the process environment")
    # A fixture config prefix uses root assignments or dotted keys so it
    # leaves the shared sandbox profile in the correct TOML scope.
    with tempfile.TemporaryDirectory(prefix="thinkgear-comparison-") as directory:
        run(args, Path(directory))


if __name__ == "__main__":
    main()
