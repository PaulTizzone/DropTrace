#!/usr/bin/env python3
"""Serves make.sh's stand-in release as GitHub serves releases (testing only).

    packaging/testrelease/serve.py DIR HOST:PORT

Every request is printed, and the files are read from DIR each time, so they
can be changed while it runs: DIR/version is the newest release's tag, and
DIR/published (optional) when it came out, as GitHub writes it.
"""
import http.server
import json
import pathlib
import ssl
import sys
import time

root, at = pathlib.Path(sys.argv[1]), sys.argv[2]
host, port = at.rsplit(":", 1)


def release():
    tag = (root / "version").read_text().strip()
    out = root / "published"
    when = out.read_text().strip() if out.exists() else time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    return {
        "tag_name": tag, "draft": False, "published_at": when,
        "html_url": f"https://github.com/PaulTizzone/droptrace/releases/tag/{tag}",
        "assets": [{"name": f.name, "browser_download_url": f"https://{at}/file/{f.name}"}
                   for f in sorted((root / "release").iterdir())],
    }


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        path = self.path.split("?")[0]
        if path == "/releases":
            body = json.dumps([release()]).encode()
        elif path == "/releases/latest":
            body = json.dumps(release()).encode()
        else:
            files = {f"/file/{f.name}": f for f in (root / "release").iterdir()}
            if path not in files:
                self.send_error(404)
                return
            body = files[path].read_bytes()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


server = http.server.ThreadingHTTPServer((host, int(port)), Handler)
tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
tls.load_cert_chain(root / "tls.pem", root / "tls.key")
server.socket = tls.wrap_socket(server.socket, server_side=True)
print(f"serving {root}/release on https://{at}/releases", flush=True)
server.serve_forever()
