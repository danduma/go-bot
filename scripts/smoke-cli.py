#!/usr/bin/env python3
"""Exercise the Compose deployment using real Docker Hosts and Redis."""

import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import subprocess
import tempfile
import threading
import time
import urllib.error
import urllib.request
import uuid


ROOT = Path(__file__).resolve().parents[1]
BASE = ""
PROJECT = f"harness-smoke-{uuid.uuid4().hex[:8]}"
HOST_FIELDS = {"desiredState", "hostId", "hostToken", "hostEndpoint", "passwordHash"}
# Session tokens of the accounts signed in below.
TOKENS = {}
SETTINGS_FIELDS = {"profile", "mainSessionId", "models", "sessionModels", "webSearch", "imageGeneration", "proactive"}


class SmokePluginCatalog(BaseHTTPRequestHandler):
    """Keep lifecycle/settings smoke independent of public plugin downloads."""

    requests = 0
    request_lock = threading.Lock()

    def do_GET(self):
        if self.path == '/icon.svg':
            self.send_response(200)
            self.send_header("Content-Type", "image/svg+xml")
            self.end_headers()
            self.wfile.write(b'<svg xmlns="http://www.w3.org/2000/svg"/>')
            return
        with self.request_lock:
            type(self).requests += 1
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps([{
            "pluginId": "smoke", "package": "@fixture/smoke", "name": "Smoke fixture", "version": "1.0.0",
            "description": {"en": "Fixture", "zh-CN": "测试"}, "maintainer": "Fixture", "license": "MIT",
            "icon": "/assets/plugins/smoke/icon.svg",
            "assetBase": f"http://host.docker.internal:{self.server.server_port}/",
            "source": {"type": "registry", "spec": "@fixture/smoke@1.0.0"}
        }]).encode())

    def log_message(self, *_):
        pass


def run(*args, env=None):
    result = subprocess.run(args, cwd=ROOT, env=env, text=True, capture_output=True, check=False)
    if result.returncode:
        raise RuntimeError(f"{args[0]} {args[1]} failed: {result.stderr.strip()}")
    return result.stdout.strip()


def call(method, path, user=None, payload=None, expected=200):
    headers = {"Content-Type": "application/json"}
    if user:
        headers["X-User-ID"] = user
        headers["Authorization"] = "Bearer " + TOKENS.get(user, "")
    if path == "/v1/session":
        headers["X-Kami-Session"] = "token"
    data = json.dumps(payload).encode() if payload is not None else None
    request = urllib.request.Request(BASE + path, data, headers, method=method)
    try:
        with urllib.request.urlopen(request, timeout=35) as response:
            status, body = response.status, response.read()
    except urllib.error.HTTPError as error:
        status, body = error.code, error.read()
    if status != expected:
        raise AssertionError(f"{method} {path} returned {status}, expected {expected}: {body!r}")
    if not body or status >= 400:
        return None
    if path == "/":
        return body.decode()
    return json.loads(body)


def wait_for(check, timeout=35):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            if check():
                return
        except (AssertionError, RuntimeError, urllib.error.URLError):
            pass
        time.sleep(0.3)
    raise AssertionError("timed out waiting for deployment")


def main():
    global BASE
    work = ROOT / ".cache"
    work.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="compose-smoke-", dir=work) as directory:
        profile = Path(directory) / ".env"
        profile_text = ("HOST_IMAGE=" + os.environ.get("HARNESS_TEST_HOST_IMAGE", "ghcr.io/danduma/kami-host:latest") + "\n"
                        "ALIBABA_CLOUD_ACCESS_KEY_SECRET=literal$not_interpolated #fixture=1\n")
        profile.write_text(profile_text)
        profile.chmod(0o600)
        market = ThreadingHTTPServer(("0.0.0.0", 0), SmokePluginCatalog)
        threading.Thread(target=market.serve_forever, daemon=True).start()
        controller_image = os.environ.get("HARNESS_TEST_CONTROLLER_IMAGE", "ghcr.io/danduma/kami-controller:latest")
        controller_command = ["serve", "--env-file", "/config/deployment.env", "--config", "/runtime.yaml",
                              "--plugin-catalog", f"http://host.docker.internal:{market.server_port}/catalog.json"]
        ports = Path(directory) / "ports.yaml"
        ports.write_text(
            'services:\n'
            '  controller:\n'
            f'    image: {json.dumps(controller_image)}\n'
            f'    command: {json.dumps(controller_command)}\n'
            '    ports: !override ["127.0.0.1::8080"]\n'
            '  redis:\n'
            '    ports: !override ["127.0.0.1::6379"]\n'
        )
        env = dict(os.environ, KAMI_ENV_FILE=str(profile),
                   KAMI_CONFIG_FILE=str(ROOT / "configs/default.yaml"))
        alice, bob = (f"{PROJECT}-{name}" for name in ("alice", "bob"))
        names = {}
        sessions = {}
        main_sessions = {}
        model_selections = {}

        def compose(*args):
            return run("docker", "compose", "--project-directory", str(profile.parent), "-p", PROJECT,
                       "-f", str(ROOT / "compose.yaml"), "-f", str(ports), *args, env=env)

        def redis(*args):
            return compose("exec", "-T", "redis", "redis-cli", "--raw", *args)

        def record(user):
            raw = compose("exec", "-T", "redis", "redis-cli", "--json", "HGETALL", f"user:{user}")
            fields = json.loads(raw)
            assert set(fields) <= HOST_FIELDS, "Redis retained Host-owned settings"
            assert fields.pop("passwordHash").startswith("$argon2id$")
            return {key: value for key, value in fields.items() if value != ""}

        def account_settings(user):
            return json.loads(run("docker", "exec", names[user], "cat", "/root/harness/.dsh/storages/account.json"))

        def saved_settings(user):
            # Plugin preparation is asynchronous and has its own integration tests.
            return {key: value for key, value in account_settings(user).items() if key in SETTINGS_FIELDS}

        def credentials(user):
            return json.loads(run("docker", "exec", names[user], "python3", "-c",
                                  "import json,yaml;print(json.dumps(yaml.safe_load(open('/root/harness/.dsh/.credentials.yaml'))))"))["records"]

        try:
            compose("up", "-d", "--no-build", "--pull", "never", "--wait")
            BASE = "http://" + compose("port", "controller", "8080")
            wait_for(lambda: call("GET", "/readyz", expected=200) is None)
            assert profile.read_text() == profile_text
            assert "Kami" in call("GET", "/")
            assert redis("DBSIZE") == "0"
            call("POST", "/v1/host/start", "unknown", expected=401)

            for account in (alice, bob):
                model = {"apiKey": f"fixture-{account}", "baseUrl": f"https://models.example/{account}/v1", "name": account, "models": [account]}
                payload = {"userId": account, "password": f"password of {account}"}
                call("POST", "/v1/accounts", payload={"userId": account}, expected=400)
                call("POST", "/v1/accounts", payload=payload, expected=201)
                TOKENS[account] = call("POST", "/v1/session", payload=payload)["token"]
                call("GET", "/v1/host", expected=401)
                call("POST", "/v1/session", payload={**payload, "password": "wrong"}, expected=401)
                call("POST", "/v1/accounts", payload=payload, expected=409)
                assert redis("TYPE", f"user:{account}") == "hash"
                created = record(account)
                assert created == {"desiredState": "stopped"}
                assert redis("TTL", f"user:{account}") == "-1"
                started = call("POST", "/v1/host/start", account)
                main_sessions[account] = started["mainSessionId"]
                uuid.UUID(main_sessions[account])
                assert call("POST", "/v1/host/start", account) == {"mainSessionId": main_sessions[account]}
                state = call("GET", "/v1/host", account)
                assert state["status"] == "ready"
                names[account] = f"kami-{state['hostId']}"
                initial = account_settings(account)
                assert initial["profile"] == {"userId": account}
                assert initial["mainSessionId"] == main_sessions[account]
                # Each Host owns its catalog. Client refresh reads the cached
                # directory and actual status through the Controller proxy.
                wait_for(lambda: call("GET", "/v1/settings/plugins", account)["catalog"])
                market_view = call("GET", "/v1/settings/plugins?refresh=true", account)
                assert market_view["catalog"][0]["pluginId"] == "smoke"
                icon = market_view["catalog"][0]["icon"]
                request = urllib.request.Request(BASE + icon, headers={"Authorization": "Bearer " + TOKENS[account]})
                with urllib.request.urlopen(request, timeout=10) as response:
                    assert response.status == 200 and b"<svg" in response.read()
                port = run("docker", "port", names[account], "8080/tcp").rsplit(":", 1)[-1]
                saved = record(account)
                assert saved["hostEndpoint"] == f"http://host.docker.internal:{port}"
                call("POST", "/v1/sessions", account, expected=409)
                endpoint = call("POST", "/v1/settings/models/endpoints", account, model, expected=201)
                session = call("POST", "/v1/sessions", account, expected=201)
                sessions[account] = session["sessionId"]
                rows = call("GET", "/v1/sessions", account)["sessions"]
                assert {row["sessionId"] for row in rows} == {sessions[account], main_sessions[account]}
                assert next(row for row in rows if row["sessionId"] == main_sessions[account])["isMain"]
                selection = call("GET", f"/v1/sessions/{sessions[account]}/model", account)
                assert selection["selection"] == {"endpointId": endpoint["endpointId"], "modelId": account}
                model_selections[account] = selection["selection"]
                configured = call("GET", "/v1/settings/models", account)["endpoints"][endpoint["endpointId"]]
                assert "apiKey" not in configured and configured["hasApiKey"]
                persisted = account_settings(account)
                saved_endpoint = persisted["models"]["endpoints"][endpoint["endpointId"]]
                assert saved_endpoint["baseUrl"] == model["baseUrl"]
                assert saved_endpoint["models"] == model["models"]
                assert model["apiKey"] not in json.dumps(persisted)
                assert credentials(account)[saved_endpoint["credentialKey"]] == {"kind": "api-key", "key": model["apiKey"]}
                assert persisted["sessionModels"] == {sessions[account]: selection["selection"]}
                record(account)
            before_refresh = SmokePluginCatalog.requests
            assert before_refresh == 2, "Controller fetched a directory or Hosts shared a cache"
            for account in (alice, bob):
                for _ in range(3):
                    call("GET", "/v1/settings/plugins?refresh=true", account)
            assert SmokePluginCatalog.requests == before_refresh, "client refresh fetched upstream"
            assert sessions[alice] != sessions[bob]
            call("GET", f"/v1/sessions/{sessions[alice]}", bob, expected=404)
            search = {"provider": "deepseek", "apiKey": "fixture-search"}
            image = {"provider": "openai", "apiKey": "fixture-image", "model": "gpt-image-1"}
            for route, field, settings in (("web-search", "webSearch", search),
                                            ("image-generation", "imageGeneration", image)):
                view = call("PUT", "/v1/settings/" + route, bob, settings)
                provider = settings["provider"]
                assert view["provider"] == provider and view["entries"][provider]["hasApiKey"]
                assert "apiKey" not in view["entries"][provider]
                persisted = account_settings(bob)
                saved_provider = persisted[field]
                assert saved_provider["provider"] == provider
                entry = saved_provider["entries"][provider]
                assert {key: value for key, value in entry.items() if key != "credentialKey"} == {
                    key: value for key, value in settings.items() if key not in {"provider", "apiKey"}
                }
                assert settings["apiKey"] not in json.dumps(persisted)
                assert credentials(bob)[entry["credentialKey"]] == {"kind": "api-key", "key": settings["apiKey"]}
                assert not account_settings(alice)[field].get("entries")
                record(alice)
                record(bob)
            stored = redis("KEYS", "*").splitlines()
            assert {key for key in stored if key.startswith("user:")} == {f"user:{alice}", f"user:{bob}"}
            assert sorted(key.split(":")[0] for key in stored if not key.startswith("sign-ins:")) == ["app-access"] * 2 + ["session"] * 2 + ["user"] * 2
            assert not any(token in key for token in TOKENS.values() for key in stored)
            assert names[alice] != names[bob]
            host_ports = {
                run("docker", "port", name, "8080/tcp").rsplit(":", 1)[-1]
                for name in names.values()
            }
            assert len(host_ports) == 2 and "8080" not in host_ports
            for port in host_ports:
                request = urllib.request.Request(f"http://127.0.0.1:{port}/readyz")
                try:
                    urllib.request.urlopen(request, timeout=3).close()
                except urllib.error.HTTPError as error:
                    assert error.code == 401
                else:
                    raise AssertionError("direct Host request bypassed its bearer token")
            for name in names.values():
                metadata = json.loads(run("docker", "inspect", name))[0]
                assert "com.docker.compose.project" not in metadata["Config"]["Labels"]
            old_bob = record(bob)
            old_alice = record(alice)
            settings_before = {account: saved_settings(account) for account in (alice, bob)}
            credentials_before = {account: credentials(account) for account in (alice, bob)}
            call("GET", f"/v1/hosts/{old_alice['hostId']}", bob, expected=404)

            # Recreate Controller while the Host containers keep running.
            compose("up", "-d", "--force-recreate", "--no-deps", "controller")
            BASE = "http://" + compose("port", "controller", "8080")
            wait_for(lambda: call("GET", "/readyz") is None)
            rows = call("GET", "/v1/sessions", alice)["sessions"]
            assert {row["sessionId"] for row in rows} == {sessions[alice], main_sessions[alice]}
            assert call("POST", "/v1/host/start", alice) == {"mainSessionId": main_sessions[alice]}
            assert record(alice)["hostId"] == old_alice["hostId"]
            assert saved_settings(alice) == settings_before[alice]

            compose("stop", "controller")
            compose("restart", "redis")
            wait_for(lambda: redis("PING") == "PONG")
            compose("start", "controller")
            BASE = "http://" + compose("port", "controller", "8080")
            wait_for(lambda: call("GET", "/readyz") is None)
            assert record(bob) == old_bob
            assert call("GET", "/v1/host", bob)["status"] == "ready"
            selection = call("GET", f"/v1/sessions/{sessions[bob]}/model", bob)["selection"]
            assert selection == model_selections[bob]
            assert saved_settings(bob) == settings_before[bob]
            call("POST", "/v1/host/stop", bob, expected=204)
            assert call("GET", "/v1/host", bob)["status"] == "stopped"
            stopped_bob = record(bob)
            assert stopped_bob["hostId"] == old_bob["hostId"] and "hostEndpoint" not in stopped_bob
            assert call("POST", "/v1/host/start", bob) == {"mainSessionId": main_sessions[bob]}
            assert record(bob)["hostId"] == old_bob["hostId"]
            for account in names:
                host_id = record(account)["hostId"]
                call("DELETE", "/v1/host/instance", account, expected=204)
                released = record(account)
                assert released["desiredState"] == "stopped"
                assert {"hostId", "hostToken", "hostEndpoint"}.isdisjoint(released)
                assert released == {"desiredState": "stopped"}
                call("GET", f"/v1/hosts/{host_id}", account, expected=404)
                # Replacing the container must retain Host settings and credentials.
                assert call("POST", "/v1/host/start", account) == {"mainSessionId": main_sessions[account]}
                replacement = record(account)
                assert replacement["hostId"] != host_id
                names[account] = f"kami-{replacement['hostId']}"
                assert saved_settings(account) == settings_before[account]
                assert credentials(account) == credentials_before[account]
                selection = call("GET", f"/v1/sessions/{sessions[account]}/model", account)["selection"]
                assert selection == model_selections[account]
                call("DELETE", "/v1/host/instance", account, expected=204)
                assert record(account) == {"desiredState": "stopped"}
            assert len(redis("KEYS", "user:*").splitlines()) == 2
            call("DELETE", "/v1/session", alice, expected=204)
            call("GET", "/v1/host", alice, expected=401)
            call("GET", "/v1/host", bob)
            print("Compose smoke passed: lifecycle-only Redis, Host settings and credentials, isolated accounts, restarts and container replacement.")
        except Exception:
            print(compose("logs", "--tail", "25", "controller"))
            raise
        finally:
            for account in (alice, bob):
                if account not in names:
                    try:
                        saved = record(account)
                    except (ValueError, RuntimeError):
                        continue
                    host_id = saved.get("hostId")
                    if host_id:
                        names[account] = f"kami-{host_id}"
            for name in names.values():
                subprocess.run(["docker", "rm", "-f", name], capture_output=True, check=False)
            for account in (alice, bob):
                subprocess.run(["docker", "volume", "rm", f"kami-{account}-data"], capture_output=True, check=False)
            compose("down", "--volumes", "--remove-orphans")
            market.shutdown()
            market.server_close()


if __name__ == "__main__":
    main()
