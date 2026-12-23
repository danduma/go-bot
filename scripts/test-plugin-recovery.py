#!/usr/bin/env python3
"""Verify real CLI recovery across isolated Docker image replacements.

Requires two built Host images and the sibling kami-plugins checkout.
Uses disposable containers/volume and public, non-authenticated CLI installs.
"""
import argparse
import functools
import http.server
import json
import pathlib
import shutil
import subprocess
import tempfile
import tarfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid


def command(*args):
    return subprocess.check_output(args, text=True, stderr=subprocess.STDOUT).strip()


def wait_for(probe, timeout=240):
    end = time.monotonic() + timeout
    last = None
    while time.monotonic() < end:
        try:
            result = probe()
            if result:
                return result
        except (OSError, ValueError, subprocess.CalledProcessError) as error:
            last = str(error)
        time.sleep(.15)
    raise AssertionError(f"Timed out: {last}")


def run(args):
    token = uuid.uuid4().hex
    volume = 'plugin-recovery-' + uuid.uuid4().hex[:12]
    containers = []
    report = {}
    with tempfile.TemporaryDirectory(prefix='plugin-recovery-') as temp:
        directory = pathlib.Path(temp)
        catalog = []
        for plugin in ['agent-browser', 'officecli']:
            source = directory / plugin
            shutil.copytree(args.plugins / 'plugins' / plugin, source, ignore=shutil.ignore_patterns('node_modules'))
            manifest = json.loads((source / 'package.json').read_text())
            # Local source checkouts do not contain generated upstream Skills.
            # Reuse the original resources from the public immutable release;
            # implementation and installer scripts still come from this checkout.
            if not (source / 'skills').is_dir():
                upstream = directory / ('upstream-' + plugin)
                upstream.mkdir()
                published = (f'https://github.com/danduma/kami-plugins/releases/download/'
                             f'{plugin}-v{manifest["version"]}/kami-plugin-{plugin}-{manifest["version"]}.tgz')
                archive_info = json.loads(command('npm', 'pack', '--ignore-scripts', '--json', '--pack-destination', str(upstream), published))
                with tarfile.open(upstream / archive_info[0]['filename']) as archive:
                    for member in archive.getmembers():
                        if not member.name.startswith('package/skills/'):
                            continue
                        relative = pathlib.PurePosixPath(member.name).relative_to('package')
                        assert '..' not in relative.parts
                        destination = source / relative
                        if member.isdir():
                            destination.mkdir(parents=True, exist_ok=True)
                        elif member.isfile():
                            destination.parent.mkdir(parents=True, exist_ok=True)
                            destination.write_bytes(archive.extractfile(member).read())
            manifest['scripts']['postinstall'] = 'node scripts/recovery-gate.mjs && ' + manifest['scripts']['postinstall']
            (source / 'package.json').write_text(json.dumps(manifest))
            (source / 'scripts/recovery-gate.mjs').write_text("""import fs from 'node:fs';
fs.appendFileSync('/root/harness/qa-install-calls', '""" + plugin + """\\n');
fs.writeFileSync('/root/harness/qa-started-""" + plugin + """', '');
while (!fs.existsSync('/root/harness/qa-release')) await new Promise(r=>setTimeout(r,50));
if (fs.existsSync('/root/harness/qa-fail')) throw new Error('intentional recovery failure');
""")
            packed = json.loads(command('npm', 'pack', '--ignore-scripts', '--json', '--pack-destination', str(directory), str(source)))
            archive = packed[0]['filename']
            catalog.append(dict(pluginId=plugin, package=manifest['name'], name=plugin, version=manifest['version'],
                                description={'en': plugin, 'zh-CN': plugin}, icon=f'/assets/plugins/{plugin}/icon.png',
                                maintainer='Recovery fixture', license='MIT', builds=[manifest['name']], archive=archive))
        class Handler(http.server.SimpleHTTPRequestHandler):
            def log_message(self, *unused):
                pass
        server = http.server.ThreadingHTTPServer(('0.0.0.0', 0), functools.partial(Handler, directory=str(directory)))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        base = f'http://host.docker.internal:{server.server_port}'
        for entry in catalog:
            entry['source'] = {'type': 'tarball', 'spec': base + '/' + entry.pop('archive')}
            entry['assetBase'] = base + '/' + entry['pluginId'] + '/'
        (directory / 'catalog.json').write_text(json.dumps(catalog))
        command('docker', 'volume', 'create', volume)
        current = None
        origin = None
        def start(image):
            nonlocal current, origin
            current = command('docker', 'run', '-d', '--init', '--memory=3g', '--shm-size=512m',
                              '--add-host', 'host.docker.internal:host-gateway', '-p', '127.0.0.1::8080',
                              '--mount', f'type=volume,source={volume},target=/root/harness',
                              '-e', 'HOST_ACCOUNT_ID=recovery-fixture', '-e', 'HOST_ID=' + uuid.uuid4().hex,
                              '-e', 'HOST_API_TOKEN=' + token, '-e', 'HOST_DATA_MOUNTED=true',
                              '-e', 'KAMI_PLUGIN_CATALOG_URL=' + base + '/catalog.json', image)
            containers.append(current)
            wait_ready()
            wait_for(lambda: api('GET', ''), 60)
        def wait_ready():
            nonlocal origin
            port = command('docker', 'port', current, '8080/tcp').rsplit(':', 1)[1]
            origin = 'http://127.0.0.1:' + port
            def ready():
                request = urllib.request.Request(origin + '/readyz', headers={'Authorization': 'Bearer ' + token})
                with urllib.request.urlopen(request, timeout=5) as response:
                    return response.status == 200
            wait_for(ready, 60)

        def api(method, suffix, value=None):
            # Docker may allocate a different published port after restart.
            port = command('docker', 'port', current, '8080/tcp').rsplit(':', 1)[1]
            endpoint = 'http://127.0.0.1:' + port
            data = None if value is None else json.dumps(value).encode()
            request = urllib.request.Request(endpoint + '/v1/settings/plugins' + suffix, data=data, method=method,
                                             headers={'Authorization': 'Bearer ' + token, 'Content-Type': 'application/json'})
            try:
                with urllib.request.urlopen(request, timeout=240) as response:
                    return json.load(response)
            except urllib.error.HTTPError as error:
                raise RuntimeError(f'{method} {suffix}: HTTP {error.code}: {error.read().decode()}') from error
        def execute(*argv):
            return command('docker', 'exec', current, *argv)
        def record():
            value = execute('cat', '/root/harness/.dsh/storages/account.json')
            return json.loads(value)['plugins']['packages']
        def settled():
            view = api('GET', '')
            if any(row['state'] == 'installing' for row in view['status']['instances']):
                return None
            return view
        try:
            start(args.image_a)
            execute('touch', '/root/harness/qa-release')
            for plugin in ['agent-browser', 'officecli']:
                api('POST', '/packages', {'pluginId': plugin})
            path = '/packages/' + urllib.parse.quote('@kami/plugin-agent-browser', safe='')
            api('PUT', path, {'enabled': True})
            assert len(record()) == 2
            assert record()['@kami/plugin-agent-browser']['enabled']
            assert not record()['@kami/plugin-officecli']['enabled']
            execute('sh', '-c', 'command -v agent-browser && command -v officecli')
            execute('sh', '-c', 'printf kept > /root/harness/qa-user-data; rm /root/harness/qa-release /root/harness/qa-started-*')
            command('docker', 'rm', '-f', current)
            print('Initial real CLI installation passed', flush=True)

            start(args.image_b)
            wait_for(lambda: execute('test', '-e', '/root/harness/qa-started-agent-browser') == '')
            view = api('GET', '')
            assert '@kami/plugin-agent-browser' not in record(), 'invalid installation record was retained'
            assert any(row['package'] == '@kami/plugin-agent-browser' and row['state'] == 'installing' for row in view['status']['instances'])
            report['progressWithoutAccountRecord'] = True
            execute('touch', '/root/harness/qa-release')
            def recovered():
                view = settled()
                if view and len(view['settings']['packages']) == 2:
                    states = {row['package']: row['state'] for row in view['status']['instances']}
                    if states.get('@kami/plugin-agent-browser') == 'ready' and states.get('@kami/plugin-officecli') == 'disabled':
                        return view
                return None
            wait_for(recovered)
            assert record()['@kami/plugin-agent-browser']['enabled']
            assert not record()['@kami/plugin-officecli']['enabled']
            assert execute('cat', '/root/harness/qa-user-data') == 'kept'
            execute('agent-browser', 'skills', 'get', 'core')
            execute('officecli', '--help')
            report['replacementRestoresEnabledAndDisabledPlugins'] = True
            calls = execute('cat', '/root/harness/qa-install-calls')
            command('docker', 'restart', current)
            wait_ready()
            wait_for(recovered)
            assert execute('cat', '/root/harness/qa-install-calls') == calls, 'healthy restart installed again'
            print('Image replacement and healthy restart passed', flush=True)

            execute('touch', '/root/harness/qa-fail')
            command('docker', 'rm', '-f', current)
            start(args.image_b)
            wait_for(lambda: settled() if not record() else None)
            assert not record()
            calls = execute('cat', '/root/harness/qa-install-calls')
            command('docker', 'restart', current)
            wait_ready()
            wait_for(lambda: settled())
            assert not record()
            assert execute('cat', '/root/harness/qa-install-calls') == calls, 'failed recovery retried after restart'
            report['failedRecoveryIsNotRetried'] = True
            execute('rm', '/root/harness/qa-fail')
            result = api('POST', '/packages', {'pluginId': 'agent-browser'})
            assert not result['settings']['packages']['@kami/plugin-agent-browser']['enabled']
            report['manualInstallationAfterFailureStartsDisabled'] = True
            api('DELETE', path)
            assert '@kami/plugin-agent-browser' not in record()
            report['uninstallCommitsAfterSuccess'] = True
            print('Failure, no retry, manual installation and uninstall passed', flush=True)
        except Exception:
            if current:
                print(command('docker', 'logs', '--tail', '35', current), flush=True)
            raise
        finally:
            server.shutdown()
            for container in containers:
                subprocess.run(['docker', 'rm', '-f', container], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            subprocess.run(['docker', 'volume', 'rm', volume], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(report, indent=2) + '\n')
    print(json.dumps(report, indent=2))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image-a', required=True)
    parser.add_argument('--image-b', required=True)
    parser.add_argument('--plugins', type=pathlib.Path, default=pathlib.Path(__file__).resolve().parents[2] / 'kami-plugins')
    parser.add_argument('--output', type=pathlib.Path, default=pathlib.Path('test-results/plugin-recovery/result.json'))
    run(parser.parse_args())
