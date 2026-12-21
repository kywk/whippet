"""Produce one strict G00 v1 stream per load and a private P01 summary."""
from collections import Counter, defaultdict
import json
import math
import os
import re
from replay import BASE, ROOT, run

MODES = ['instant', 'slow', '429', 'silent', 'dual']
CONTROL = ['tick', 'nextTick', 'cancel', 'query', 'recovery']


def adjusted(elapsed, spans, clock_error):
    if spans is None or clock_error is None:
        return None
    end = excluded = 0
    for span in sorted(spans, key=lambda s: s['startMs']):
        a, b = span['startMs'], span['endMs']
        if not 0 <= a <= b <= elapsed:
            raise ValueError('invalid interval')
        if span['stage'] in ('model', 'policy'):
            excluded += max(0, b - max(a, end))
            end = max(end, b)
    return elapsed - excluded


def distribution(values):
    data = sorted(values)
    n = len(data)
    if not n:
        return None
    stats = {'n': n, 'p50': data[math.ceil(.5*n)-1]}
    if n >= 30:
        for p in (95, 99):
            stats[f'p{p}'] = data[math.ceil(p*n/100)-1]
    return stats


def server(lines):
    batches = defaultdict(list)
    controls = {}
    for line in lines:
        name, kind, *fields = line.split()
        if name.endswith('/warmup'):
            continue
        if kind == 'CONTROL':
            if name in controls or len(fields) != 8:
                raise ValueError('invalid control')
            controls[name] = list(map(int, fields))
        elif kind == 'WP':
            a, b, c, d, success = fields
            times = list(map(int, (a, b, c, d)))
            if times != sorted(times) or times[0] < 0 or success not in ('true', 'false'):
                raise ValueError('invalid timeline')
            batches[name].append((times, success == 'true'))
        else:
            raise ValueError('invalid record')
    if len(controls) != 60 or len(batches) != 60:
        raise ValueError('incomplete RF-07 matrix')
    for mode in MODES:
        rows, waits = [], []
        for round_id in range(1, 4):
            for batch in range(4):
                key = f'TestCorgiControlLatency/{mode}/round{round_id}/batches/{batch}'
                control = controls[key]
                if len(batches[key]) != 10 or min(control) < 0 or control[5:] != [
                        0, 10 if mode == '429' else 0, 10 if mode == 'silent' else 0]:
                    raise ValueError('unexpected control or sample count')
                waits.append(dict(zip(CONTROL, [v/1e6 for v in control[:5]])))
                for times, success in batches[key]:
                    create, sent, returned, observed = (v/1e6 for v in times)
                    if success != (mode not in ('429', 'silent')):
                        raise ValueError('unexpected RF-07 result')
                    outcome = 'ok' if success else 'timeout' if mode == 'silent' else 'error'
                    rows.append(dict(elapsedMs=observed, outcome=outcome, createMs=create,
                                     queueMs=sent-create, stubMs=returned-sent,
                                     readUpperMs=observed-returned))
        yield mode, rows, {k+'Ms': distribution(w[k] for w in waits) for k in CONTROL}


def export(folder, version, index, mode, rows):
    group = {'worker': 'cold', 'instant': 'warm', 'slow': 'warm'}.get(mode, 'fault')
    stats = defaultdict(list)
    outcomes = Counter()
    with (folder / (mode+'.jsonl')).open('w') as output:
        for i, row in enumerate(rows):
            elapsed, outcome = row['elapsedMs'], row['outcome']
            if not math.isfinite(elapsed) or elapsed < 0 or outcome not in ('ok', 'error', 'timeout'):
                raise ValueError('invalid operation')
            outcomes[outcome] += 1
            record = dict(schema=1, service='whippet', version=version, trace=f'{index:02x}{i:06x}',
                          group=group, elapsedMs=elapsed, outcome=outcome, clockErrorMs=0, spans=None)
            print(json.dumps(record), file=output)
            stats['adjustedMs'].append(adjusted(elapsed, record['spans'], record['clockErrorMs']))
            for key, value in row.items():
                if key.endswith('Ms'):
                    stats[key].append(value)
            if row.get('calls'):
                stats['firstRequestMs'].append(row['calls'][0]['receivedMs'])
                for call in row['calls']:
                    for key in ('systemBytes', 'conversationBytes', 'toolsBytes', 'requestBytes'):
                        stats[key].append(call[key])
    return dict(outcomes=outcomes,
                **{k: None if None in v else distribution(v) for k, v in stats.items()})


def main():
    sha = run('git', '-C', str(ROOT), 'rev-parse', 'HEAD')
    if not re.fullmatch('[0-9a-f]{40}', sha) or BASE.resolve() != BASE:
        raise ValueError('invalid provenance')
    report = dict(sha=sha, machine=run('sysctl', '-n', 'hw.model'), node=run('node', '-v'),
                  go=run('go', 'version'), postgresImage=run('docker', 'image', 'inspect',
                  '--format', '{{.Id}}', 'postgres:16-alpine'),
                  poll=json.loads(run('node', str(ROOT / 'scripts/test/wp-01/poll.mjs'))),
                  unknown=['httpAccept', 'remoteAccept', 'commit', 'paint', 'clickToPaint',
                           'model', 'policy', 'tokens', 'realQuality', 'managerReady', 'allPageGets'])
    loads = list(server((BASE/'r07.txt').read_text().splitlines()))
    worker = [json.loads(line) for line in (BASE/'worker.txt').read_text().splitlines()]
    if len(worker) != 100:
        raise ValueError('incomplete cold set')
    for i, (mode, rows, control) in enumerate(loads + [('worker', worker, {})]):
        report[mode] = export(BASE, sha[:7], i+1, mode, rows) | control
    report['worker']['firstPass'] = sum(
        r['outcome'] == 'ok' and len(r['calls']) == 1 for r in worker) / len(worker)
    print(json.dumps(report, indent=2))


if __name__ == '__main__':
    os.umask(0o077)
    main()
