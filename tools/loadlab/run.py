#!/usr/bin/env python3
"""Measure an isolated managed Docker stack; never targets the working game."""
import argparse
import datetime
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import threading
import time

ROOT = Path(__file__).resolve().parents[2]


def utc():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()


def command(argv, **kwargs):
    return subprocess.check_output(argv, text=True, timeout=30, **kwargs).strip()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--env-file', type=Path, required=True)
    parser.add_argument('--protocol-bin', type=Path, required=True)
    parser.add_argument('--node', default='node')
    parser.add_argument('--players', type=int, required=True)
    parser.add_argument('--browser-players', type=int, default=0)
    parser.add_argument('--match-size', type=int, choices=[2, 4], required=True)
    parser.add_argument('--seconds', type=int, default=30)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--source', required=True)
    parser.add_argument('--setup-parallel', type=int, default=8)
    parser.add_argument('--http-concurrency', type=int, default=0, help='Shared Go HTTP request budget including polls; 0 retains unrestricted admission')
    parser.add_argument('--profile-server', action='store_true', help='Use the separately built diagnostic image; results include profiler overhead')
    parser.add_argument('--protocol-docker', action='store_true', help='Run the same protocol generator in the app network namespace to diagnose host/VM transport overhead')
    parser.add_argument('--capture-trace', action='store_true', help='Keep bounded browser snapshot/input/DOM timelines for subsequent smoothness work')
    args = parser.parse_args()
    if not 0 <= args.http_concurrency <= 64:
        parser.error('http-concurrency must be in0..64')
    protocol_players = args.players - args.browser_players
    if args.protocol_docker and protocol_players < 2:
        parser.error('Container generator requires at least2 protocol players')
    if args.profile_server and args.seconds < 25:
        parser.error('Diagnostic CPU capture requires at least25s observation')
    if not (0 < args.players <= 1000 and 0 <= args.browser_players <= 4 and protocol_players >= 0 and args.players % args.match_size == 0 and args.browser_players % args.match_size == 0 and 1 <= args.seconds <= 120 and re.fullmatch(r'[0-9a-f]{40}', args.source)):
        parser.error('Invalid player counts, duration or source SHA')
    values = dict(line.split('=', 1) for line in args.env_file.read_text().splitlines() if line and not line.startswith('#'))
    project = values.get('COMPOSE_PROJECT_NAME', '')
    port = values.get('BOMBERS_PORT', '')
    if not (re.fullmatch(r'bombers-load-[a-z0-9-]+', project) and values.get('BOMBERS_MANAGED_DB') == '1' and not values.get('DATABASE_URL') and values.get('BOMBERS_BIND') == '127.0.0.1' and port.isdigit() and 1024 <= int(port) <= 65535 and port != '4303'):
        parser.error('Requires a dedicated bombers-load-* managed DB on a non4303 loopback port')
    target = f'http://127.0.0.1:{port}'
    lock = (ROOT/'.local'/f'{project}.lock').open('w')
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        parser.error('Another runner is using this load project')
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=False)
    compose = ['docker', 'compose', '-p', project, '--env-file', str(args.env_file.resolve()), '-f', str(ROOT/'deploy/compose.yml'), '-f', str(ROOT/'tools/loadlab/compose.yml'), '--profile', 'managed-db']
    if args.profile_server:
        compose += ['-f', str(ROOT/'tools/loadlab/profile-compose.yml')]
    compose_env = {**os.environ, **values}
    containers = [project+'-app-1', project+'-db-1']
    for name in containers:
        found = subprocess.run(['docker', 'inspect', '--format', '{{index .Config.Labels "com.docker.compose.project"}}', name], text=True, capture_output=True)
        if found.returncode == 0 and found.stdout.strip() != project:
            raise RuntimeError('Container project label mismatch; no reset performed')
    # Only this dedicated load project's generated profiles are discarded.
    with (output/'stack.log').open('w') as log:
        subprocess.run(compose + ['down', '--volumes'], env=compose_env, stdout=log, stderr=subprocess.STDOUT, check=True, timeout=60)
        subprocess.run(compose + ['up', '-d', '--no-build', '--wait', 'db'], env=compose_env, stdout=log, stderr=subprocess.STDOUT, check=True, timeout=90)
        subprocess.run(compose + ['up', '-d', '--no-build', '--wait', 'app'], env=compose_env, stdout=log, stderr=subprocess.STDOUT, check=True, timeout=90)
    metadata = {
        'source_label': args.source, 'started_at': utc(), 'url': target,
        'project': project, 'players': args.players, 'protocol_players': protocol_players,
        'browser_players': args.browser_players, 'match_size': args.match_size,
        'requested_seconds': args.seconds, 'world_seed': '1',
        'setup_parallel': args.setup_parallel, 'http_concurrency': args.http_concurrency,
        'profiling_enabled': args.profile_server,
        'motion_trace_enabled': args.capture_trace,
        'protocol_placement': ('docker-app-network-namespace' if args.protocol_docker else 'mac-host') if protocol_players else 'none',
        'harness_source': command(['git', 'rev-parse', 'HEAD'], cwd=ROOT),
        'generator_sha256': hashlib.sha256(args.protocol_bin.read_bytes()).hexdigest() if protocol_players else None,
        'server_sha256': command(['docker', 'exec', containers[0], 'sha256sum', '/usr/local/bin/playable']).split()[0],
        'image': command(['docker', 'inspect', '--format', '{{.Image}}', containers[0]]),
    }
    start_file = output/'start'
    protocol_container = project+'-protocol-'+str(os.getpid()) if args.protocol_docker else None
    processes = {}
    logs = []
    stop = threading.Event()
    phase = ['setup']
    resource_errors = []

    def resource_loop():
        with (output/'resources.jsonl').open('w') as stream:
            while not stop.is_set():
                row = {'at': utc(), 'phase': phase[0]}
                try:
                    raw = command(['docker', 'stats', '--no-stream', '--format', '{{json .}}', *containers])
                    row['docker'] = [json.loads(line) for line in raw.splitlines() if line]
                    raw = command(['ps', '-axo', 'pid=,ppid=,%cpu=,rss='])
                    rows = [line.split() for line in raw.splitlines() if len(line.split()) == 4]
                    row['clients'] = {}
                    for name, proc in processes.items():
                        children = {proc.pid}
                        for _ in range(8):
                            before = len(children)
                            children.update(int(p[0]) for p in rows if int(p[1]) in children)
                            if len(children) == before:
                                break
                        selected = [p for p in rows if int(p[0]) in children]
                        row['clients'][name] = {'processes': len(selected), 'cpu_percent_sum': sum(float(p[2]) for p in selected), 'rss_kib_sum': sum(int(p[3]) for p in selected)}
                    row['host_load_average'] = os.getloadavg()
                except Exception as exc:
                    row['error'] = str(exc)
                    resource_errors.append(str(exc))
                stream.write(json.dumps(row)+'\n'); stream.flush()
                stop.wait(.5)

    sampler = threading.Thread(target=resource_loop, daemon=True)
    profile_errors = []

    def capture_profiles():
        # These profiles are diagnostic and intentionally excluded from capacity
        # comparisons. Requests stay on the container's own loopback interface.
        endpoints = [('cpu.pprof', 'profile?seconds=15'), ('mutex.pprof', 'mutex'),
                     ('block.pprof', 'block'), ('heap.pprof', 'heap'),
                     ('goroutines.txt', 'goroutine?debug=2')]
        for filename, endpoint in endpoints:
            try:
                with (output/filename).open('wb') as stream:
                    subprocess.run(['docker', 'exec', containers[0], 'wget', '-q', '-O', '-',
                                    'http://127.0.0.1:6060/debug/pprof/'+endpoint],
                                   stdout=stream, stderr=subprocess.PIPE, check=True,
                                   timeout=25 if filename == 'cpu.pprof' else 7)
                if (output/filename).stat().st_size == 0:
                    raise RuntimeError('Empty profile response')
            except Exception as exc:
                profile_errors.append(filename+': '+str(exc))
                break

    profiler = threading.Thread(target=capture_profiles, daemon=True)

    def spawn(name, argv):
        log = (output/(name+'.log')).open('w')
        logs.append(log)
        processes[name] = subprocess.Popen(argv, cwd=ROOT, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)

    def durable_counts():
        query = "SELECT json_build_object('generation',(SELECT generation FROM runtime_control WHERE id=1),'profiles',(SELECT count(*) FROM profiles),'active_sessions',(SELECT count(*) FROM sessions WHERE ended_at IS NULL),'match_states',(SELECT json_object_agg(state,n) FROM (SELECT state,count(*) n FROM matches GROUP BY state) s))"
        return json.loads(command(['docker', 'exec', containers[1], 'psql', '-U', 'bombers', '-d', 'bombers', '-XAt', '-v', 'ON_ERROR_STOP=1', '-c', query]))

    try:
        prefix = 'L'+str(int(time.time()))[-7:]
        if protocol_players:
            protocol_target = 'http://127.0.0.1:18102' if args.protocol_docker else target
            protocol_output = Path('/output') if args.protocol_docker else output
            argv = [str(args.protocol_bin.resolve())]
            if args.protocol_docker:
                argv = ['docker', 'run', '--name', protocol_container,
                        '--label', 'com.bombers.loadlab.project='+project,
                        '--network', 'container:'+containers[0], '--read-only', '--cap-drop', 'ALL',
                        '--security-opt', 'no-new-privileges:true', '--user', str(os.getuid())+':'+str(os.getgid()),
                        '--mount', 'type=bind,src='+str(output)+',dst=/output', 'bombers-load-protocol:local']
                metadata['protocol_container'] = protocol_container
                metadata['protocol_image'] = command(['docker', 'image', 'inspect', '--format', '{{.Id}}', 'bombers-load-protocol:local'])
                metadata['generator_sha256'] = None  # The Linux generator belongs to protocol_image.
                containers.append(protocol_container)
            spawn('protocol', argv + ['-base-url', protocol_target, '-players', str(protocol_players), '-match-size', str(args.match_size), '-duration', str(args.seconds)+'s', '-prefix', prefix+'P', '-output', str(protocol_output/'protocol.json'), '-setup-parallel', str(args.setup_parallel), '-http-concurrency', str(args.http_concurrency), '-ready-file', str(protocol_output/'protocol-ready.json'), '-start-file', str(protocol_output/'start'), '-barrier-wait', '150s'])
        if args.browser_players:
            spawn('browser', [args.node, str(ROOT/'tools/loadlab/browser.mjs'), '--base-url', target, '--players', str(args.browser_players), '--match-size', str(args.match_size), '--duration-ms', str(args.seconds*1000), '--prefix', prefix+'B', '--output', str(output/'browser.json'), '--screenshot', str(output/'browser.png'), '--ready-file', str(output/'browser-ready.json'), '--start-file', str(start_file), '--barrier-wait-ms', '150000', '--capture-trace', str(args.capture_trace).lower(), '--source', args.source])
        if protocol_container:
            until = time.monotonic() + 10
            while True:
                found = subprocess.run(['docker', 'inspect', '--format', '{{.State.Running}}', protocol_container], text=True, capture_output=True, timeout=5)
                if found.returncode == 0 and found.stdout.strip() == 'true':
                    break
                if time.monotonic() >= until or processes['protocol'].poll() is not None:
                    raise RuntimeError('Protocol container did not start; see protocol.log')
                time.sleep(.05)
            metadata['generator_sha256'] = command(['docker', 'exec', protocol_container, 'sha256sum', '/usr/local/bin/loadplayable']).split()[0]
        sampler.start()
        until = time.monotonic() + 150
        while not all((output/(name+'-ready.json')).is_file() for name in processes):
            for name, proc in processes.items():
                if proc.poll() is not None:
                    raise RuntimeError(name+' exited before all clients became ready; see its log/JSON')
            if time.monotonic() > until:
                raise RuntimeError('Combined setup exceeded150s; observation did not begin')
            time.sleep(.1)
        metadata['durable_before'] = durable_counts()
        phase[0] = 'observation'
        metadata['barrier_at'] = utc()
        start_file.write_text(metadata['barrier_at']+'\n')
        if args.profile_server:
            profiler.start()
        print(json.dumps({'event': 'observation_started', 'players': args.players, 'browser_players': args.browser_players, 'output': str(output)}), flush=True)
        observation_end = time.monotonic() + args.seconds
        deadline = observation_end + 30
        while any(proc.poll() is None for proc in processes.values()):
            if phase[0] == 'observation' and time.monotonic() >= observation_end:
                phase[0] = 'cleanup'
                metadata['resource_observation_window_end'] = utc()
            if time.monotonic() > deadline:
                raise RuntimeError('Client observation/shutdown exceeded deadline')
            time.sleep(.1)
        phase[0] = 'cleanup'
        metadata['exit_codes'] = {name: proc.returncode for name, proc in processes.items()}
        metadata['durable_after'] = durable_counts()
        metadata['health_after'] = command(['docker', 'inspect', '--format', '{{.State.Health.Status}}', containers[0]])
        metadata['completed_at'] = utc()
    except Exception as exc:
        metadata['runner_error'] = str(exc)
        raise
    finally:
        phase[0] = 'cleanup'
        for proc in processes.values():
            if proc.poll() is None:
                os.killpg(proc.pid, signal.SIGTERM)
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    os.killpg(proc.pid, signal.SIGKILL); proc.wait(timeout=5)
        stop.set()
        if sampler.is_alive():
            sampler.join(timeout=35)
        if profiler.is_alive():
            profiler.join(timeout=55)
            if profiler.is_alive():
                profile_errors.append('Profiler did not finish within its bounded capture window')
        for log in logs:
            log.close()
        if protocol_container:
            found = subprocess.run(['docker', 'inspect', '--format', '{{index .Config.Labels "com.bombers.loadlab.project"}}', protocol_container], text=True, capture_output=True, timeout=10)
            if found.returncode == 0:
                if found.stdout.strip() != project:
                    resource_errors.append('Generator container label mismatch; cleanup refused')
                else:
                    subprocess.run(['docker', 'rm', '-f', protocol_container], check=True, stdout=subprocess.DEVNULL, timeout=15)
        metadata['resource_errors'] = resource_errors
        metadata['profile_errors'] = profile_errors
        (output/'run.json').write_text(json.dumps(metadata, indent=2)+'\n')
    print(json.dumps(metadata), flush=True)
    if any(metadata['exit_codes'].values()) or resource_errors or profile_errors:
        raise SystemExit(1)


if __name__ == '__main__':
    main()
