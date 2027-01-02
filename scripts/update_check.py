# SPDX-License-Identifier: Apache-2.0
# Copyright 2026 the Conductor Authors and RockSolid Labs, Inc.
"""An update carries forward what people have stored.

    python3 scripts/update_check.py [bin/conductor] [--published FILE]

The server of the newest published release, taken out of its Linux package
(downloaded, or FILE, a server of a release), makes one of each kind of thing
over a data folder: a project, tickets, a comment, a label, saved agents, a
crew, its run, a session, the screens' layout. Then the server given starts
over that folder, as after an update, with nothing run in between. Every page
must say what it said, the log must not say that something stored did not
read, and each kind of thing must take a change.

What is new and stored gets its line in Sitting.make.

Linux on x86-64 alone, as the package is. Exit 0 when all of it holds, 1 with
what does not, 2 when the published release could not be fetched or run.
"""

import argparse
import json
import os
import pathlib
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import uuid

RELEASES = "https://api.github.com/repos/rocksolidlabs/conductor/releases?per_page=50"
PACKAGE = "_amd64.deb"  # the asset's name ends so
SERVER = "opt/Conductor/resources/conductor"  # in the package
TOKEN = "update-check-" + uuid.uuid4().hex

# A server's log line that says something stored did not read, or is not written.
COMPLAINT = re.compile(r"level=ERROR|unknown field|read-only|(cannot|could not|does not|did not) (be )?(read|parse|decode)|newer Conductor|unreadable|left out")

# The agent both members of a crew run. As any agent does, it shows itself and waits, quiet, for the line that gives it its task:
# a server types that a second after the last output, and takes no result before. Then it does the task and stays.
ROBOT = """
import os, subprocess, sys, time
def conductor(*args):
    return subprocess.run([os.environ.get("CONDUCTOR_BIN", "conductor"), "task", *args], capture_output=True, text=True)
print("ready", flush=True)
sys.stdin.readline()
if os.environ.get("CONDUCTOR_TASK"):
    told = conductor("context").stdout
    if "Do not commit" in told and "Find a fault" in told:
        result = ["--verdict", "needs_changes", "--summary", "not yet", "--finding", "major not yet"]
    elif "Do not commit" in told:
        result = ["--verdict", "approved", "--summary", "it holds"]
    else:
        result = ["--summary", "made it"]
        with open("made-%s.txt" % os.environ["CONDUCTOR_TASK"], "a") as f:
            f.write("made\\n")
        subprocess.run(["git", "add", "-A", "--", "."], check=True)
        subprocess.run(["git", "-c", "user.name=Robot", "-c", "user.email=robot@example.com", "commit", "-q", "-m", "Made"], check=True)
    for _ in range(60):
        said = conductor("result", *result)
        if said.returncode == 0:
            break
        time.sleep(1)
    print(said.stdout + said.stderr, flush=True)
for line in sys.stdin:
    pass
"""


class Failed(Exception):
    """Something a person stored is not there, or cannot be changed."""


def newest(releases):
    """The newest published release: its tag and its Linux package's address. One without the package is an error, never an older one."""
    r = max((r for r in releases if not r["draft"]), key=lambda r: r["published_at"], default=None)
    url = next((a["url"] for a in r["assets"] if a["name"].endswith(PACKAGE)), None) if r else None
    if not url:
        raise RuntimeError(f"{r['tag_name']} has no Linux package" if r else "no release is published")
    return r["tag_name"], url


def fetch(directory):
    """The newest published release's server, taken out of its package into directory."""
    headers = {"User-Agent": "conductor-update-check"}
    if os.environ.get("GITHUB_TOKEN"):
        headers["Authorization"] = "Bearer " + os.environ["GITHUB_TOKEN"]

    def get(url, accept, to):
        for left in (2, 1, 0):  # the network may fail once
            try:
                request = urllib.request.Request(url, headers={**headers, "Accept": accept})
                with urllib.request.urlopen(request, timeout=120) as r, open(to, "wb") as f:
                    shutil.copyfileobj(r, f)
                return to
            except OSError as e:
                if not left:
                    raise
                print(f"{url}: {e}; again", flush=True)
                time.sleep(5)

    tag, url = newest(json.loads(get(RELEASES, "application/vnd.github+json", directory / "releases.json").read_text()))
    print(f"the newest published release is {tag}", flush=True)
    package = get(url, "application/octet-stream", directory / "published.deb")
    subprocess.run(["dpkg-deb", "-x", str(package), str(directory / "published")], check=True)
    package.unlink()
    return directory / "published" / SERVER


def pick(value, path):
    """The member of a JSON value at a dotted path, None when there is none."""
    for part in path.split("."):
        if isinstance(value, list) and part.isdigit() and int(part) < len(value):
            value = value[int(part)]
        elif isinstance(value, dict):
            value = value.get(part)
        else:
            return None
    return value


def name(entry):
    """What tells an entry of a list from the others, None for nothing."""
    return next((entry[k] for k in ("key", "id", "opId", "name") if entry.get(k)), None) if isinstance(entry, dict) else None


# What a restart itself moves, by where a page has it: what a server says of a run it holds, the records' own counts, and a task's
# result's time, by the microseconds between the server's word and the ledger's.
MOVES = re.compile(r"\.live$|\.members\[\w+\]\.(status|diff)$|\.records\[\w+\]\.entries$|\.record\.seq$|\.run\.record$|\.task\.result\.at$")


def lost(was, now, at=""):
    """What the JSON value was says and now does not."""
    if isinstance(was, dict) and isinstance(now, dict):
        out = []
        for k, v in was.items():
            where = f"{at}.{k}"
            if MOVES.search(where):
                continue
            if k in now:
                out += lost(v, now[k], where)
            elif v not in (None, "", [], {}, False, 0):  # what is empty may be left out
                out.append(f"{where} {json.dumps(v)[:120]}")
        return out
    if isinstance(was, list) and isinstance(now, list) and any(isinstance(v, (dict, list)) for v in was):
        out, left = [], list(now)
        for v in was:
            # The entry of its name or, for one with none, the one most like it that no other is taken for.
            who = name(v)
            tries = [(lost(v, w, f"{at}[{who or ''}]"), i) for i, w in enumerate(left) if name(w) == who]
            gone, i = min(tries, key=lambda t: len(t[0]), default=([f"{at} {who or json.dumps(v)[:120]}"], None))
            if i is not None:
                del left[i]
            out += gone
        return out
    same = was == now and isinstance(was, bool) == isinstance(now, bool)
    return [] if same else [f"{at} was {json.dumps(was)[:120]}, is {json.dumps(now)[:120]}"]


class Sitting:
    """A server over the data folder, from its start to its stop, and a person at it."""

    def __init__(self, binary, where):
        self.root = where
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            self.url = "http://127.0.0.1:%d" % s.getsockname()[1]
        env = {k: os.environ[k] for k in ("PATH", "LANG", "USER") if k in os.environ}
        env.update(HOME=str(where / "home"), SHELL="/bin/sh", CONDUCTOR_DATA_DIR=str(where / "data"), CONDUCTOR_WORKBENCH_TOKEN=TOKEN)
        env.update(CONDUCTOR_REACH="off", CONDUCTOR_RENDEZVOUS="0", CONDUCTOR_ALLOWED_ROOTS=str(where / "home"), CONDUCTOR_DEFAULT_CWD=str(where / "home" / "repo"))
        env.update(CONDUCTOR_CREWS_WAIT_FOR_ROOM="0")  # the machine's own free room decides nothing here
        self.log = where / "server.log"
        with open(self.log, "wb") as out:
            argv = [str(binary), "serve", "--config", str(where / "conductor.json"), "--listen", self.url.removeprefix("http://")]
            self.process = subprocess.Popen(argv, env=env, stdin=subprocess.DEVNULL, stdout=out, stderr=out, start_new_session=True)
        try:
            self.wait("start", lambda: self.process.poll() is not None or self.answers())
            if self.process.poll() is not None:
                raise Failed("it does not start: " + self.log.read_text(errors="replace").strip().splitlines()[-1])
        except Failed:
            self.stop()
            raise

    def answers(self):
        try:
            return self.call("GET", "/api/health")[0] == 200
        except OSError:
            return False

    def stop(self):
        if self.process.poll() is None:
            self.process.send_signal(signal.SIGTERM)
            self.process.wait(60)

    def wait(self, what, met, seconds=120):
        until = time.monotonic() + seconds
        while not (got := met()):
            if time.monotonic() > until:
                raise Failed(f"it did not {what} within {seconds} s")
            time.sleep(0.2)
        return got

    def call(self, method, path, body=None):
        data = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(self.url + path, data, {"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json"}, method=method)
        try:
            with urllib.request.urlopen(request, timeout=60) as r:
                text = r.read().decode()
                return r.status, json.loads(text) if text.strip() else {}
        except urllib.error.HTTPError as e:
            return e.code, e.read().decode(errors="replace").strip()

    def do(self, method, path, body=None):
        """A call a person's press makes, which must be taken."""
        status, reply = self.call(method, path, body)
        if status >= 300:
            raise Failed(f"{method} {path} is refused: {status} {reply}")
        return reply

    def op(self, path, **body):
        return self.do("POST", "/api/dispatch" + path, {"opId": uuid.uuid4().hex, **body})

    def pages(self):
        """Every page a person opens over what is stored: the replies by path."""
        out = {}

        def read(path):
            out[path] = self.do("GET", path)
            return out[path]

        def run(id):
            for task in read(f"/api/runs/{id}")["run"].get("tasks") or []:
                read(f"/api/runs/{id}/tasks/{task['id']}")  # its attempts and what each handed in, the ledger's own
            read(f"/api/runs/{id}/candidates")

        for path in ("/api/dispatch/people", "/api/dispatch/views", "/api/ui/layout", "/api/ui/palette", "/api/ui/pins", "/api/launch/last"):
            read(path)
        for record in read("/api/history/sessions")["records"]:
            read(f"/api/history/sessions/{record['id']}")
        for agent in self.saved():
            read("/api/catalog/" + agent)
        for crew in read("/api/crews")["crews"]:
            read(f"/api/crews/{crew['id']}")
            for r in read(f"/api/crews/{crew['id']}/runs")["runs"]:
                run(r["id"])
        for project in read("/api/dispatch/projects")["projects"]:
            key = project.get("project", project)["key"]
            read(f"/api/dispatch/projects/{key}")
            for ticket in read(f"/api/dispatch/tickets?project={key}&limit=200")["tickets"]:
                at = f"/api/dispatch/tickets/{ticket['key']}"
                read(at)
                for part in ("comments", "history", "reviews"):
                    read(f"{at}/{part}")
                for plan in read(f"{at}/plans")["plans"]:
                    read(f"/api/dispatch/plans/{plan['id']}")
                for entry in read(f"{at}/runs")["entries"]:
                    run(entry["run"]["id"])
        return out

    def saved(self):
        return [a["id"] for a in self.do("GET", "/api/catalog")["agents"] if a.get("source") == "saved"]

    def edit_agent(self, agent, **change):
        """The Agents page's save: every field it was given sent back, with the change."""
        got = self.do("GET", "/api/catalog/" + agent)["agent"]
        left_out = {"source", "replaces", "available", "version", "identity", "path", "opensChat", "protocol"}
        self.do("POST", "/api/catalog", {**{k: v for k, v in got.items() if k not in left_out}, **change})

    def crew(self, name, check, tests=()):
        """The run of a new crew: a builder, and a checker told check, whose work tests are run on beside that."""
        tasks = [{"id": "build", "member": "builder", "kind": "work", "instructions": "Make it."}, {"id": "check", "member": "checker", "kind": "review", "instructions": check, "needs": ["build"]}]
        if tests:
            tasks[0]["checks"], tasks[1]["besideTests"] = list(tests), True
        members = [{"name": n, "agentId": "robot", "prompt": "", "start": {"when": "task"}} for n in ("builder", "checker")]
        crew = self.do("POST", "/api/crews", {"name": name, "goal": "make it", "cwd": str(self.root / "home" / "repo"), "where": "server", "isolation": "worktree", "members": members, "tasks": tasks})
        return self.do("POST", f"/api/crews/{crew.get('crew', crew)['id']}/launch", {})["run"]["id"]

    def start(self, plan):
        """The run of a plan of UP-1, approved and started, once it ended."""
        self.op(f"/plans/{plan['id']}/approve", expectedRev=plan["rev"])
        return self.ends(self.op("/tickets/UP-1/launch", plan=plan["id"])["run"]["id"])

    def ends(self, run):
        """The run, once it ended: a failure fails here."""
        try:
            got = self.wait("finish a run", lambda: (r := self.do("GET", "/api/runs/" + run)["run"]).get("outcome") and r)
        except Failed as e:
            r = self.do("GET", "/api/runs/" + run)["run"]
            raise Failed(f"{e}: tasks {json.dumps(r.get('tasks'))[:1500]}, its log {json.dumps(r.get('log'))[-1500:]}") from None
        if got["outcome"] != "succeeded":
            raise Failed(f"the run {run} ended {got['outcome']}: {json.dumps(got.get('tasks'))[:2000]}")
        return run

    def make(self, tag, first):
        """One of each kind of thing made, or each changed and one more made: what each page must say of it then."""
        said = {}
        if first:
            self.op("/projects", key="UP", name="Update", cwd=str(self.root / "home" / "repo"))
            self.op("/tickets", project="UP", title="First")
            self.do("POST", "/api/catalog", {"id": "mine", "name": "Mine", "command": ["cat"], "allowArgs": False})
        for agent in {"codex", *self.saved()}:
            self.edit_agent(agent, description=tag)
            said["/api/catalog/" + agent, "agent.description"] = tag
        self.op("/tickets/UP-1/edit", set={"title": tag})
        said["/api/dispatch/tickets/UP-1", "ticket.title"] = tag
        self.op("/tickets/UP-1/comments", body="From " + tag)
        self.op("/tickets", project="UP", title="Made in " + tag)
        self.op("/projects/UP/labels", name=tag, color="green")
        width = 0.4 if first else 0.6
        self.do("PUT", "/api/ui/layout", {"v": 1, "editor": {"layout": "side", "split": width}})
        said["/api/ui/layout", "editor.split"] = width
        run = self.ends(self.crew("Crew " + tag, "Read it."))
        if not first:  # The plan of before the update.
            self.start(self.do("GET", "/api/dispatch/tickets/UP-1/plans")["plans"][-1])
        self.op("/tickets/UP-1/plans", crew=self.do("GET", "/api/runs/" + run)["run"]["crewId"])
        session = self.do("POST", "/api/sessions", {"agentId": "shell", "name": "Shell " + tag, "cwd": str(self.root / "home" / "repo")})
        self.do("DELETE", "/api/sessions/" + session.get("session", session)["id"])
        if not first:  # What the published release has no route or field for yet: the last launch's effort, its place, a check that asks a person, tests beside one, and a plan's files and tests left to the CI.
            session = self.do("POST", "/api/sessions", {"agentId": "thinker", "effort": "high", "cwd": str(self.root / "home" / "repo")})
            self.do("DELETE", "/api/sessions/" + session.get("session", session)["id"])
            said["/api/launch/last", "models.thinker.effort"] = "high"
            self.op("/keep", folder=str(self.root / "home" / "repo"), words="Kept " + tag)
            said["/api/launch/last", "place"] = "keep"
            run = self.crew("Asks " + tag, "Find a fault.")
            self.wait("ask a person", lambda: self.do("GET", "/api/runs/" + run)["run"]["tasks"][1]["state"] == "failed")
            said["/api/runs/" + run, "run.tasks.1.reason"] = "1 finding after the fix"
            run = self.ends(self.crew("Tests " + tag, "Read it.", [{"id": "builds", "argv": ["true"], "builds": True}, {"id": "tests", "argv": ["true"]}]))
            said["/api/runs/" + run, "run.tasks.0.result.tests.0.state"] = "passed"
            repo = self.root / "home" / "repo"
            (repo / ".env").write_text("KEY=1\n")
            (repo / ".git" / "info" / "exclude").write_text(".env\n")  # the robot adds all that git does not ignore
            ready = {"builder": "robot", "checker": "robot", "checks": [{"id": "env", "argv": ["test", "-f", ".env"]}], "files": [".env"], "ci": ["the load test"]}
            plan = self.op("/tickets/UP-1/plans", ready=ready)["plan"]
            said["/api/runs/" + self.start(plan), "run.ci.0"] = "the load test"
            said["/api/dispatch/plans/" + plan["id"], "plan.body.ready.files.0"] = ".env"
        return said

    def said(self):
        """The log's lines that say something stored did not read."""
        return [line[:400] for line in self.log.read_text(errors="replace").splitlines() if COMPLAINT.search(line)]


# The pages of what a second make adds to and never changes.
UNCHANGED = re.compile(r"/api/(crews/.+|runs/.+|history/sessions/.+|dispatch/tickets/UP-1/(comments|history)|dispatch/tickets/UP-2.*)$")


def compare(what, was, now):
    """Failed, unless every page of was is among now and says what it said."""
    gone = [f"no page {page}" for page in was if page not in now]
    gone += [f"{page}: {x}" for page, v in was.items() if page in now for x in lost(v, now[page])]
    if gone:
        raise Failed(f"{len(gone)} things are lost or changed {what}:\n    " + "\n    ".join(gone[:12]))


def check(published, this, where):
    """The published release's sitting, then this build's over the same folder: Failed at what does not hold."""
    (where / "home" / "repo").mkdir(parents=True)
    git = ["git", "-C", str(where / "home" / "repo"), "-c", "user.name=Person", "-c", "user.email=person@example.com"]
    subprocess.run([*git, "init", "-q", "-b", "main"], check=True)
    subprocess.run([*git, "commit", "-q", "--allow-empty", "-m", "First"], check=True)
    (where / "robot.py").write_text(ROBOT)
    robot = {"id": "robot", "name": "Robot", "command": [sys.executable, str(where / "robot.py")], "allowArgs": True, "signal": {"kind": "none"}}
    thinker = {**robot, "id": "thinker", "name": "Thinker", "adapter": "claude"}
    (where / "conductor.json").write_text(json.dumps({"catalog": {"agents": [robot, thinker]}}))
    s = Sitting(published, where)
    try:
        s.make("before the update", True)
        was = s.pages()
    finally:
        s.stop()
    s = Sitting(this, where)
    try:
        compare("by the update", was, s.pages())
        made = s.make("after the update", False)
        after = s.pages()
        for (page, path), want in made.items():
            if (got := pick(after.get(page), path)) != want:
                raise Failed(f"{page} says {path} is {got!r} once it was made {want!r}")
        # What nobody changed is as it was after the first changes too.
        kept = {p: v for p, v in was.items() if UNCHANGED.match(p)}
        project = "/api/dispatch/projects/UP"
        kept[project] = {k: v for k, v in was[project].items() if k == "labels"}
        compare("by the first changes after it", kept, after)
    finally:
        s.stop()
    if said := s.said():
        raise Failed("the log says:\n    " + "\n    ".join(said[:8]))
    return len(was)


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("this", nargs="?", default="bin/conductor", type=pathlib.Path)
    parser.add_argument("--published", type=pathlib.Path, help="a published release's server, in place of the newest one's")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="conductor-update-", ignore_cleanup_errors=True) as tmp:
        try:
            published = args.published or fetch(pathlib.Path(tmp))
            for binary in (published, args.this):
                print(subprocess.run([str(binary), "version"], capture_output=True, text=True, check=True).stdout.splitlines()[0], flush=True)
        except (OSError, RuntimeError, ValueError, subprocess.CalledProcessError) as e:
            print(f"update_check: the two servers are not both here to run: {e}", file=sys.stderr)
            return 2
        try:
            pages = check(published.resolve(), args.this.resolve(), pathlib.Path(tmp) / "sittings")
        except Failed as e:
            print(f"FAILED  {e}", file=sys.stderr)
            return 1
    print(f"all {pages} pages say what they said before the update, and each kind of thing takes a change")
    return 0


if __name__ == "__main__":
    sys.exit(main())
