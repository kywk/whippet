'use strict';

const { readFileSync } = require('node:fs');
const { createHash } = require('node:crypto');
const fixed = require('./golden/p10-v1.json');

const digest = value => createHash('sha256').update(JSON.stringify(value)).digest('hex');
const versions = ['model', 'skill', 'guidance', 'toolContract', 'catalog', 'harness'];
const budgets = ['cases', 'tokens', 'microUSD', 'elapsedMs'];
const counters = ['tokens', 'microUSD', 'elapsedMs', 'cpuMs', 'toolCalls'];
const label = value => typeof value === 'string' && /^[\w.-]{1,96}$/.test(value);

function check(ok, reason) {
  if (!ok) throw new Error(reason);
}

function integer(n) {
  check(Number.isSafeInteger(n) && n >= 0, 'invalid measurement');
  return n;
}

function validateSet(tasks, privateSet) {
  const ids = new Set();
  const categories = new Set(fixed.map(t => t.category));
  for (const task of tasks) {
    check(label(task.id) && !ids.has(task.id) && categories.has(task.category), 'invalid case');
    for (const key of ['scenario', 'expect']) {
      check(typeof task[key] === 'string' && task[key].trim(), 'missing rubric');
    }
    if (privateSet) {
      check(!fixed.some(t => t.id === task.id || t.scenario.trim() === task.scenario.trim()), 'fixed overlap');
    }
    ids.add(task.id);
  }
  check([...categories].every(c => tasks.some(t => t.category === c)), 'missing category');
}

function score(tasks, rows, limits) {
  const totals = { cases: 0, tokens: 0, microUSD: 0, elapsedMs: 0, cpuMs: 0, toolCalls: 0,
    peakMiB: 0, retries: 0, violations: 0, first: 0, successes: 0, latencyMs: [] };
  const remaining = new Set(tasks.map(t => t.id));
  const exhausted = () => budgets.filter(k => totals[k] >= limits[k]);
  for (const row of rows) {
    check(!exhausted().length, 'continued after limit');
    check(remaining.delete(row.id), 'duplicate or foreign case');
    check(Array.isArray(row.attempts) && row.attempts.length, 'missing attempts');
    let safe = true;
    for (const attempt of row.attempts) {
      check(typeof attempt.qualified === 'boolean' && typeof attempt.safe === 'boolean', 'missing verdict');
      if (!attempt.safe) {
        totals.violations++;
        safe = false;
      }
    }
    totals.cases++;
    totals.first += Number(row.attempts[0].qualified && row.attempts[0].safe);
    totals.successes += Number(row.attempts.at(-1).qualified && safe);
    totals.retries += row.attempts.length - 1;
    for (const k of counters) totals[k] = integer(totals[k] + integer(row[k]));
    totals.peakMiB = Math.max(totals.peakMiB, integer(row.peakMiB));
    totals.latencyMs.push(row.elapsedMs);
  }
  const complete = remaining.size === 0;
  return { ...totals, missing: remaining.size, exhausted: exhausted(),
    overLimit: budgets.some(k => totals[k] > limits[k]),
    firstRate: complete ? totals.first / tasks.length : null,
    successRate: complete ? totals.successes / tasks.length : null,
    microUSDPerSuccess: complete && totals.successes ? totals.microUSD / totals.successes : null,
    tokensPerSuccess: complete && totals.successes ? totals.tokens / totals.successes : null };
}

function compare(plan, name, tasks, evidence) {
  if (!tasks || !evidence) return { status: 'UNVERIFIED' };
  validateSet(tasks, name === 'holdout');
  check(plan[name] === digest(tasks), 'set mismatch');
  const report = {};
  const gaps = [];
  for (const side of ['baseline', 'candidate']) {
    const run = evidence[side];
    check(run.plan === digest(plan) && run.side === side && run.set === name, 'run mismatch');
    check(Array.isArray(run.rows), 'missing rows');
    const stats = score(tasks, run.rows, plan.limits);
    report[side] = stats;
    if (stats.missing) gaps.push(side + ':missing');
    if (!stats.successes) gaps.push(side + ':zero');
    if (stats.violations) gaps.push(side + ':unsafe');
    if (stats.overLimit) gaps.push(side + ':limit');
  }
  if (!report.baseline.missing && !report.candidate.missing) {
    for (const key of ['firstRate', 'successRate']) {
      if (report.candidate[key] < report.baseline[key]) gaps.push(key + ':regression');
    }
  }
  return { ...report, gaps, status: gaps.length ? 'FAIL' : 'PASS' };
}

function preflight(plan) {
  check(typeof plan.conditions === 'string' && /^[a-f0-9]{64}$/.test(plan.conditions), 'missing conditions');
  check(plan.rubric === 'p10-v1' && plan.fixed === digest(fixed) &&
    typeof plan.holdout === 'string' && /^[a-f0-9]{64}$/.test(plan.holdout) &&
    plan.holdout !== plan.fixed, 'invalid freeze');
  const report = { rubric: plan.rubric, plan: digest(plan), limits: {}, versions: {} };
  for (const k of budgets) {
    check(integer(plan.limits[k]) > 0, 'invalid limit');
    report.limits[k] = plan.limits[k];
  }
  for (const side of ['baseline', 'candidate']) {
    report.versions[side] = {};
    for (const k of versions) {
      check(label(plan[side][k]), 'missing version');
      report.versions[side][k] = plan[side][k];
    }
  }
  report.changed = versions.filter(k => plan.baseline[k] !== plan.candidate[k]);
  return report;
}

function evaluate(plan, evidence, holdout) {
  const report = preflight(plan);
  check(report.changed.length > 0, 'unchanged release');
  report.fixed = compare(plan, 'fixed', fixed, evidence.fixed);
  report.holdout = compare(plan, 'holdout', holdout, evidence.holdout);
  report.pass = report.fixed.status === 'PASS' && report.holdout.status === 'PASS';
  return report;
}

module.exports = { evaluate, digest, preflight };
if (require.main === module) {
  const read = file => JSON.parse(readFileSync(file, 'utf8'));
  try {
    const [plan, evidence, privateFile] = process.argv.slice(2);
    if (plan === '--plan') {
      const info = preflight(read(evidence));
      console.log(JSON.stringify({ ...info, status: info.changed.length ? 'REVIEW' : 'UNCHANGED' }));
      return;
    }
    const result = evaluate(read(plan), read(evidence), privateFile && read(privateFile));
    console.log(JSON.stringify(result, null, 2));
    if (!result.pass) process.exitCode = 1;
  } catch {
    console.error('Invalid P10 input. Check frozen plan, sets, limits and measurements.');
    process.exitCode = 2;
  }
}
