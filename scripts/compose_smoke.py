"""Exercise the local Compose stack with Python's standard library."""

from base64 import b64encode
import hashlib
import json
import os
import time
import uuid
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode
from urllib.request import Request, urlopen


def request(url, headers=None, payload=None):
    body = json.dumps(payload).encode() if payload is not None else None
    headers = {"Content-Type": "application/json", **(headers or {})}
    with urlopen(Request(url, body, headers), timeout=3) as response:
        raw = response.read()
        return response.status, json.loads(raw) if raw else None


def eventually(description, check, timeout=45):
    deadline = time.monotonic() + timeout
    failure = None
    while time.monotonic() < deadline:
        try:
            if check():
                return
        except (URLError, TimeoutError, ValueError) as error:
            failure = error
        time.sleep(0.5)
    raise RuntimeError(f"{description} did not succeed: {failure}")


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def main():
    atlas = f"http://127.0.0.1:{os.getenv('ATLAS_HTTP_PORT') or '8080'}"
    prometheus = f"http://127.0.0.1:{os.getenv('ATLAS_PROMETHEUS_PORT') or '9090'}"
    grafana = f"http://127.0.0.1:{os.getenv('ATLAS_GRAFANA_PORT') or '3000'}"
    token = os.getenv("ATLAS_API_TOKEN")
    password = os.getenv("GRAFANA_ADMIN_PASSWORD")
    require(token and password, "Set ATLAS_API_TOKEN and GRAFANA_ADMIN_PASSWORD")
    auth = {"Authorization": f"Bearer {token}"}
    key = f"compose-smoke-{uuid.uuid4()}"
    payload = {"key": key, "kind": "hash", "payload": "atlas-smoke"}

    eventually("coordinator readiness", lambda: request(atlas + "/readyz")[0] == 200)

    try:
        request(atlas + "/jobs", payload=payload)
    except HTTPError as error:
        require(error.code == 401, f"expected 401, received {error.code}")
    else:
        raise RuntimeError("coordinator accepted a job without credentials")

    status, job = request(atlas + "/jobs", auth, payload)
    require(status == 201 and job["id"], "submission did not create a job")
    status, duplicate = request(atlas + "/jobs", auth, payload)
    require(status == 200 and duplicate["id"] == job["id"], "submission replay changed the job")
    job_url = f"{atlas}/jobs/{job['id']}"

    def worker_finished():
        _, current = request(job_url, auth)
        require(current["state"] != "dead", "smoke job exhausted its retry budget")
        if current["state"] != "done":
            return False
        expected = hashlib.sha256(payload["payload"].encode()).hexdigest()
        require(current["result"] == expected, "worker returned an incorrect result")
        return True

    eventually("worker completion", worker_finished)

    iris = {
        "key": f"compose-iris-{uuid.uuid4()}",
        "kind": "inference",
        "memory_mb": 128,
        "payload": json.dumps({"model": "iris-v1", "features": [[5.1, 3.5, 1.4, 0.2]]}),
    }
    status, inference = request(atlas + "/jobs", auth, iris)
    require(status == 201 and inference["id"], "inference submission failed")

    def inference_finished():
        _, current = request(f"{atlas}/jobs/{inference['id']}", auth)
        require(current["state"] != "dead", "inference exhausted its retry budget")
        if current["state"] != "done":
            return False
        prediction = json.loads(current["result"])
        require(prediction["model"] == "iris-v1", "unexpected inference model")
        require(prediction["predictions"][0]["class"] == "setosa", "unexpected classification")
        return True

    eventually("inference completion", inference_finished)

    def prometheus_scraped_queue():
        query = urlencode({"query": 'atlas_jobs{job="atlas",state="done"}'})
        _, result = request(f"{prometheus}/api/v1/query?{query}")
        return any(float(sample["value"][1]) >= 1 for sample in result["data"]["result"])

    eventually("Prometheus observed the completed job", prometheus_scraped_queue)
    grafana_auth = {"Authorization": "Basic " + b64encode(f"atlas:{password}".encode()).decode()}
    eventually(
        "Grafana dashboard provisioning",
        lambda: request(
            f"{grafana}/apis/dashboard.grafana.app/v1/namespaces/default/dashboards/atlasengine",
            grafana_auth,
        )[0] == 200,
    )
    print("Compose smoke passed: authenticated submission, replay, hash and Iris results, metrics, dashboard")


if __name__ == "__main__":
    main()
