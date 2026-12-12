"""Test double for the Compose analysis acceptance script."""
import json
import os
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

FIXTURE = json.loads(Path("/contract/response-analysis.json").read_text(encoding="utf-8"))
RESULT = next(row for row in FIXTURE["results"] if row["code"] == "PART-NEW")
ECHOES = ("schema_version", "run_id", "snapshot_hash", "as_of", "seed", "horizon_months", "iterations", "mode")
attempts = {}
lock = threading.Lock()


class Handler(BaseHTTPRequestHandler):
    def send_json(self, status, body):
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        try:
            self.wfile.write(data)
        except (BrokenPipeError, ConnectionResetError):
            pass

    def do_GET(self):
        self.send_json(200 if self.path == "/readyz" else 404, {"status": "ready"})

    def do_POST(self):
        if self.path != "/internal/v1/analyze":
            self.send_json(404, {})
            return
        if self.headers.get("Authorization") != f"Bearer {os.environ['ANALYTICS_TOKEN']}":
            self.send_json(401, {"detail": "Invalid bearer token"})
            return
        wire = self.rfile.read(int(self.headers["Content-Length"]))
        request = json.loads(wire)
        run = request["run_id"]
        with lock:
            previous, number = attempts.get(run, (wire, 0))
            attempts[run] = previous, number + 1

        if previous != wire or request["schema_version"] != "1.0":
            self.send_json(422, {"detail": "Request or retry snapshot mismatch"})
            return
        seed = request["seed"]
        if seed == 44:
            time.sleep(5)
        if seed == 48 and number == 0:
            time.sleep(1.8)
        if seed == 43 or (seed == 46 and number == 0):
            self.send_json(503, {"detail": "Test outage"})
            return
        if seed == 45:
            self.send_json(422, {"detail": "Test validation failure"})
            return
        response = {key: request[key] for key in ECHOES}
        if seed == 47:
            response["snapshot_hash"] = "incorrect-test-hash"
        response["results"] = [dict(RESULT, code=item["code"]) for item in request["materials"]]
        if seed in (49, 50):
            for item in response["results"]:
                item.update(action="REVIEW_POLICY", proposal={"pp": 2, "sm": seed - 44, "qty": 0},
                            reason_codes=["POLICY_CHANGE"], requires_technical=False)
        self.send_json(200, response)


ThreadingHTTPServer(("0.0.0.0", 8001), Handler).serve_forever()
