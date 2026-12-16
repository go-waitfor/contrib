"""Model the GitHub operations used here, including an accepted but lost upload."""
import json
import os
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
import subprocess
import sys
import threading
from urllib.parse import parse_qs, urlsplit

work = Path(sys.argv[1])
record, assets, trace = {}, {}, []


class GitHub(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def reply(self, body, status=200):
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(body).encode())

    def do_GET(self):
        path = urlsplit(self.path).path
        if path.endswith("/rate_limit"):
            return self.reply({"resources": {"core": {"limit": 5000, "remaining": 4000}}})
        if path.endswith("/repos/fixture/example"):
            return self.reply({"full_name": "fixture/example"})
        if path.endswith("/releases"):
            return self.reply([record] if record else [])
        if "/releases/tags/" in path:
            if record and not record["draft"]:
                return self.reply(record)
            return self.reply({"message": "Not Found"}, 404)
        trace.append("unexpected GET " + path)
        self.reply({}, 404)

    def do_POST(self):
        url = urlsplit(self.path)
        data = self.rfile.read(int(self.headers["Content-Length"]))
        if url.path.endswith("/releases"):
            trace.append("create")
            record.update(json.loads(data), id=42)
            return self.reply(record, 201)
        if url.path.endswith("/releases/42"):
            trace.append("edit-draft" if record["draft"] else "edit-public")
            record.update(json.loads(data))
            return self.reply(record)
        if not url.path.endswith("/releases/42/assets"):
            trace.append("unexpected " + self.path)
            return self.reply({}, 404)
        name = parse_qs(url.query)["name"][0]
        if name in assets:
            trace.append("duplicate:" + name)
            return self.reply({"message": "already_exists"}, 422)
        assets[name] = data
        if mode == "lost" and len(assets) == 1:
            trace.append("accepted-no-response:" + name)
            self.close_connection = True
            return
        trace.append("upload:" + name)
        self.reply({"id": len(assets), "name": name}, 201)

    do_PATCH = do_POST


with HTTPServer(("127.0.0.1", 0), GitHub) as server:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    url = f"http://127.0.0.1:{server.server_port}/"
    env = dict(os.environ, GITHUB_TOKEN="fixture-only", GOPROXY="off",
               HTTPS_PROXY="http://127.0.0.1:1", HTTP_PROXY="http://127.0.0.1:1",
               NO_PROXY="127.0.0.1")
    for mode in ("fresh", "public", "lost", "resume", "mixed"):
        if mode == "public":
            record.update(draft=False, name="existing public title", body="existing public notes")
        if mode == "lost":
            record.clear()
            assets.clear()
        if mode == "mixed":
            # Missing one file, another occupied by different bytes.
            names = sorted(assets)
            del assets[names[0]]
            assets[names[-1]] = b"wrong bytes"
        trace.clear()
        config = (work / "plain-next.yaml").read_text().replace("plain-next.dist", mode + ".dist")
        assert "github: {owner: fixture, name: example}" in config and "draft: true" in config
        if mode in ("lost", "resume", "mixed"):
            config = config.replace("draft: true", "draft: true\n  use_existing_draft: true")
        assert config.count("http://127.0.0.1:1/") == 2
        config = config.replace("http://127.0.0.1:1/", url)
        path = work / (mode + ".yaml")
        path.write_text(config)
        with (work / (mode + ".log")).open("w") as log:
            result = subprocess.run(["goreleaser", "release", "-f", path, "-p", "1",
                                     "--skip=announce,sign,changelog"], env=env,
                                    stdout=log, stderr=subprocess.STDOUT, timeout=90)
        print(mode, "exit", result.returncode, *trace, flush=True)
        if mode == "fresh":
            assert result.returncode == 0 and record["draft"] and len(assets) == 7
            assert assets == {f.name: f.read_bytes() for f in (work / "plain-next").iterdir()}
        else:
            assert result.returncode != 0 and any(x.startswith("duplicate:") for x in trace)
        if mode == "public":
            print("public title retained:", record["name"] == "existing public title",
                  "notes retained:", record["body"] == "existing public notes")
        if mode == "mixed":
            assert assets[names[-1]] == b"wrong bytes" and len(assets) == 7
    server.shutdown()
