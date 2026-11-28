"""Run the AtlasEngine release checks, optionally against an isolated Compose stack."""

import argparse
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile


ROOT = Path(__file__).resolve().parent.parent


def run(*command, env, timeout=180, capture=False):
    print("+", " ".join(map(str, command)), flush=True)
    result = subprocess.run(
        command, cwd=ROOT, env=env, check=True, timeout=timeout,
        text=True, stdout=subprocess.PIPE if capture else None,
    )
    return result.stdout.strip() if capture else None


def go_checks(env, race):
    run("go", "vet", "./...", env=env)
    flags = ("-race",) if race else ()
    run("go", "test", *flags, "-count=1", "./...", env=env, timeout=300)


def compose_checks(env, race):
    run("docker", "info", "--format", "{{.ServerVersion}}", env=env, timeout=15)
    project = "atlas-release-" + secrets.token_hex(5)
    credentials = {
        name: secrets.token_urlsafe(24)
        for name in ("ATLAS_POSTGRES_PASSWORD", "ATLAS_API_TOKEN", "GRAFANA_ADMIN_PASSWORD")
    }
    if env.get("GITHUB_ACTIONS") == "true":
        for value in credentials.values():
            print(f"::add-mask::{value}", flush=True)
    isolated = env | credentials | {
        "ATLAS_HTTP_PORT": "0",
        "ATLAS_PROMETHEUS_PORT": "0",
        "ATLAS_GRAFANA_PORT": "0",
        "ATLAS_SCHEDULER": "optimal",
        "WORKER_MEMORY_MB": "512",
        "WORKER_KIND": "",
    }
    with tempfile.TemporaryDirectory(prefix="atlas-compose-check-") as temp:
        override = Path(temp) / "compose-check.yaml"
        override.write_text('services:\n  postgres:\n    ports: ["127.0.0.1:0:5432"]\n', encoding="utf-8")
        compose = ("docker", "compose", "--project-name", project, "-f", ROOT / "compose.yaml", "-f", override)
        run(*compose, "config", "--quiet", env=isolated, timeout=15)
        try:
            run(*compose, "run", "--rm", "--no-deps", "--entrypoint", "/bin/promtool",
                "prometheus", "check", "config", "/etc/prometheus/prometheus.yml", env=isolated)
            run(*compose, "up", "--build", "--detach", "--wait", "--wait-timeout", "120", "--scale", "worker=3",
                env=isolated, timeout=600)

            def port(service, container_port):
                address = run(*compose, "port", service, container_port, env=isolated, timeout=15, capture=True)
                host, separator, published = address.rpartition(":")
                if host != "127.0.0.1" or separator != ":" or not published.isdecimal() or int(published) < 1:
                    raise RuntimeError(f"Compose did not publish a loopback port for {service}: {address!r}")
                return published

            db_port = port("postgres", "5432")
            test_env = isolated | {
                "ATLAS_HTTP_PORT": port("coordinator", "8080"),
                "ATLAS_PROMETHEUS_PORT": port("prometheus", "9090"),
                "ATLAS_GRAFANA_PORT": port("grafana", "3000"),
                "ATLAS_TEST_DATABASE_URL": f"postgres://atlas@127.0.0.1:{db_port}/atlas?sslmode=disable",
                "PGPASSWORD": credentials["ATLAS_POSTGRES_PASSWORD"],
                "ATLAS_TEST_CHAOS": "1",
                "ATLAS_TEST_NETWORK": "1",
            }
            go_checks(test_env, race)
            run(sys.executable, ROOT / "scripts" / "compose_smoke.py", env=test_env, timeout=180)
            run("go", "run", "./cmd/atlasload", "-url", f"http://127.0.0.1:{test_env['ATLAS_HTTP_PORT']}",
                "-jobs", "100", "-concurrency", "16", "-timeout", "45s", env=test_env)
        except (OSError, RuntimeError, subprocess.SubprocessError):
            try:
                run(*compose, "logs", "--no-color", "--tail", "60", env=isolated, timeout=30)
            except (OSError, subprocess.SubprocessError):
                pass
            raise
        finally:
            # Only this generated Compose project owns the volumes removed here.
            run(*compose, "down", "--volumes", "--remove-orphans", env=isolated, timeout=90)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compose", action="store_true", help="run live PostgreSQL, chaos, and Compose checks")
    parser.add_argument("--race", action="store_true", help="enable Go's race detector (requires a C toolchain)")
    options = parser.parse_args()
    env = {key: value for key, value in os.environ.items() if not key.startswith("ATLAS_TEST_")}
    try:
        if options.compose:
            compose_checks(env, options.race)
        else:
            go_checks(env, options.race)
    except (OSError, RuntimeError, subprocess.SubprocessError) as error:
        print(f"Release checks failed: {error}", file=sys.stderr)
        return 1
    print("AtlasEngine release checks passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
