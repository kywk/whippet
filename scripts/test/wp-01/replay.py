"""WP-01. Instrument only the RF-07 test, in a temporary Go overlay."""
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[3]
SERVER = ROOT / 'services/server'
SOURCE = SERVER / 'internal/server/assembly/corgi_latency_postgres_test.go'
BASE = Path.home() / 'workspace/tests/whippet/ai-perf-w0'


def overlay(folder, fixture=SOURCE):
    source = fixture.read_text()
    # Four batches per round give 120 samples per mode, excluding warmup.
    for old, new in [
        ('samples [3]', 'samples [4]'),
        ('(waits[14]+waits[15])/2, waits[28]', '(waits[19]+waits[20])/2, waits[37]'),
        ('enqueue :=', 'began, queued := map[string]time.Time{}, map[string]time.Time{}\n enqueue :='),
        ('sub, err :=', 'before := time.Now()\n sub, err :='),
        ('return sub.Run.ID', 'began[sub.Run.ID], queued[sub.Run.ID] = before, time.Now()\n return sub.Run.ID'),
        ('type latencyGateway struct {', 'type latencyGateway struct {\n returned map[string]time.Time'),
        ('g.sends = make', 'g.returned = map[string]time.Time{}\n g.sends = make'),
        ('if first != nil {', '''defer func() {
            g.mu.Lock()
            g.returned[l.id] = time.Now()
            g.mu.Unlock()
        }()
        if first != nil {'''),
        ('if f.runState(t, run) == "succeeded" {', '''success := f.runState(t, run) == "succeeded"
        start := began[run]
        t.Logf("WP %d %d %d %d %t", queued[run].Sub(start), sent.Sub(start),
            g.returned[id].Sub(start), time.Since(start), success)
        if success {'''),
        ('bStates :=', '''t.Logf("CONTROL %d %d %d %d %d %d %d %d", first, second,
            g.cancelled.Sub(intent), g.queried.Sub(due), g.recovered.Sub(due),
            g.retries, g.failures, g.timeouts)
        bStates :='''),
    ]:
        if source.count(old) != 1:
            raise ValueError(f'RF-07 fixture changed at {old}')
        source = source.replace(old, new)
    target = folder / SOURCE.name
    target.write_text(source)
    config = folder / 'overlay.json'
    config.write_text(json.dumps({'Replace': {str(SOURCE): str(target)}}))
    return config


def run(*args):
    return subprocess.check_output(args, text=True).strip()


def replay(folder):
    config = overlay(folder)
    data = folder / 'pg'
    data.mkdir()
    os.environ['POSTGRES_PASSWORD'] = secrets.token_hex(16)
    container = run('docker', 'run', '--rm', '-d', '--pull=never',
                    '-p', '127.0.0.1::5432', '-e', 'POSTGRES_PASSWORD',
                    '-v', f'{data}:/var/lib/postgresql/data', 'postgres:16-alpine')
    try:
        port = run('docker', 'port', container, '5432/tcp').split(':')[-1]
        for _ in range(100):
            if subprocess.call(['docker', 'exec', container, 'pg_isready', '-h', '127.0.0.1'],
                               stdout=subprocess.DEVNULL) == 0:
                break
            time.sleep(.2)
        else:
            raise RuntimeError('PostgreSQL unavailable')
        password = os.environ.pop('POSTGRES_PASSWORD')
        os.environ.update(TEST_DATABASE_URL=f'postgres://postgres:{password}@127.0.0.1:{port}/postgres?sslmode=disable',
                          RF07='1', GOPROXY='off', GOCACHE=str(folder / 'cache'))
        cmd = ['go', 'test', '-json', '-count=1', '-parallel=4', '-tags=integration',
               '-overlay', str(config), '-run', '^TestCorgiControlLatency$', './internal/server/assembly']
        with subprocess.Popen(cmd, cwd=SERVER, stdout=subprocess.PIPE, text=True) as proc:
            for line in proc.stdout:
                event = json.loads(line)
                name = event.get('Test', '')
                msg = event.get('Output', '').strip().split(': ', 1)[-1]
                if msg.startswith(('WP ', 'CONTROL ')):
                    print(name, msg, flush=True)
                if event['Action'] == 'fail':
                    print('failed', name, file=sys.stderr)
            if proc.wait():
                raise RuntimeError('RF-07 failed')
    finally:
        run('docker', 'stop', container)


if __name__ == '__main__':
    if BASE.resolve() != BASE or Path(os.environ['TMPDIR']).resolve() != BASE:
        raise ValueError('Set TMPDIR to ' + str(BASE))
    with tempfile.TemporaryDirectory(dir=BASE) as tmp:
        replay(Path(tmp))
