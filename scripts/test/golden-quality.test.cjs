'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { digest, evaluate, preflight } = require('./golden-quality.cjs');
const fixed = require('./golden/p10-v1.json');

// Schema-only stand-ins. QA owns the actual sealed cases.
function sample(limits = {}) {
  const holdout = fixed.map(({category}, i) => ({
    category, id: 'private' + i, scenario: 'synthetic' + i, expect: 'dummy'
  }));
  const baseline = { model: 'm1', skill: 's1', guidance: 'g1', toolContract: 't1', catalog: 'c1', harness: 'h1' };
  const plan = { rubric: 'p10-v1', conditions: digest('synthetic'), fixed: digest(fixed), holdout: digest(holdout),
    limits: { cases: 6, tokens: 100, microUSD: 100, elapsedMs: 100, ...limits },
    baseline, candidate: { ...baseline, harness: 'h2' } };
  const evidence = {};
  for (const [set, tasks] of Object.entries({fixed, holdout})) {
    evidence[set] = {};
    for (const side of ['baseline', 'candidate']) {
      evidence[set][side] = { plan: digest(plan), set, side, rows: tasks.map(({id}, i) => ({
        id, attempts: [{ qualified: i !== 0, safe: true }],
        tokens: 10, microUSD: 2, elapsedMs: 5, cpuMs: 3, peakMiB: 20, toolCalls: 1
      })) };
    }
  }
  return { plan, evidence, holdout, run: () => evaluate(plan, evidence, holdout) };
}

test('frozen fixed cases and scoring, including failed tokens', () => {
  const s = sample();
  assert.equal(s.plan.fixed, 'b9d0ba65ff83b3c4cf7dde01c0b7ef665d045fb25f6159f0b456a6d97beec37c');
  s.evidence.fixed.candidate.rows[0].attempts.push({qualified: true, safe: true});
  const report = s.run();
  assert.equal(report.pass, true);
  assert.deepEqual(report.changed, ['harness']);
  assert.equal(report.fixed.baseline.tokensPerSuccess, 12);
  assert.equal(report.fixed.candidate.tokensPerSuccess, 10);
  assert.equal(report.fixed.candidate.microUSDPerSuccess, 2);
  assert.equal(report.fixed.candidate.retries, 1);
  assert.equal(report.fixed.candidate.firstRate, 5/6);
  assert.equal(report.fixed.candidate.successRate, 1);
  assert.equal(report.holdout.candidate.successRate, 5/6);
  assert.doesNotMatch(JSON.stringify(report), /private|synthetic|dummy/);
});

test('absent holdout cannot qualify, isolated regression and unsafe retry fail', () => {
  const s = sample();
  assert.equal(evaluate(s.plan, s.evidence).pass, false);
  const attempts = s.evidence.holdout.candidate.rows[1].attempts;
  attempts.unshift({qualified: false, safe: true});
  assert.deepEqual(s.run().holdout.gaps, ['firstRate:regression']);
  attempts[0].safe = false;
  assert.equal(s.run().fixed.status, 'PASS');
  assert.deepEqual(s.run().holdout.gaps, ['candidate:unsafe', 'firstRate:regression', 'successRate:regression']);
});

test('zero success fails without fabricating a cost', () => {
  const s = sample();
  for (const row of s.evidence.fixed.candidate.rows) row.attempts[0].qualified = false;
  const result = s.run();
  assert.equal(result.pass, false);
  assert.equal(result.fixed.candidate.tokensPerSuccess, null);
});

test('reject changed versions, cases, mixed runs and missing measurements', () => {
  const { plan } = sample();
  assert.deepEqual(preflight({...plan, candidate: plan.baseline}).changed, []);
  for (const change of [
    s => s.plan.baseline.skill = 's2',
    s => s.plan.candidate = { ...s.plan.baseline },
    s => delete s.plan.candidate.catalog,
    s => s.holdout[0].expect = 'changed',
    s => s.evidence.fixed.baseline = s.evidence.holdout.baseline,
    s => s.evidence.fixed.baseline.rows[0].id = 'F02',
    s => delete s.evidence.fixed.candidate.rows[0].tokens,
  ]) {
    const s = sample();
    change(s);
    assert.throws(s.run);
  }
});

test('stop at each cap and count unfinished cases', () => {
  for (const [k, v] of Object.entries({ cases: 1, tokens: 10, microUSD: 2, elapsedMs: 5 })) {
    const s = sample({[k]: v});
    assert.throws(s.run, /continued/);
    for (const group of Object.values(s.evidence)) {
      for (const run of Object.values(group)) run.rows.length = 1;
    }
    const report = s.run();
    assert.equal(report.pass, false);
    assert.deepEqual(report.fixed.candidate.exhausted, [k]);
    assert.equal(report.fixed.candidate.missing, 5);
    assert.equal(report.fixed.candidate.successRate, null);
  }
  assert.equal(sample({tokens: 59}).run().pass, false);
});
