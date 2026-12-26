"""XA-03 / XA-06 offline cost comparison. See README.md."""

import argparse
import json
import re
import sys
from decimal import Decimal
from uuid import UUID

ENTRIES = ("native", "copilot", "second")
SCENARIOS = ("report", "reuse", "missing_module", "failure_repair")
ZERO_CALL = ("query", "plan_propose")
STAGES = ZERO_CALL + ("planning", "authoring", "summary", "repair", "validation", "publish")
COUNTS = ("modelCalls", "tokens", "corgiSubcases", "toolCalls", "retries")
METRICS = COUNTS + ("workerSeconds", "latencyMs", "credits", "incrementalCost")


def require(condition):
    if not condition:
        raise ValueError


def unique_object(pairs):
    obj = dict(pairs)
    require(len(obj) == len(pairs))
    return obj


def number(value, integer=False):
    if value is None:
        return None
    require(type(value) is int or (not integer and type(value) is Decimal))
    require(0 <= value <= 10**15)
    if type(value) is Decimal:
        require(value.as_tuple().exponent >= -12)
    return value


def total(rows, key):
    values = [row[key] for row in rows]
    return None if None in values else sum(values)


def summarize(attempts):
    rows = [row for attempt in attempts for row in attempt["stages"]]
    totals = {key: total(rows, key) for key in METRICS}
    successes = sum(a["success"] for a in attempts)
    published = {a["case"] for a in attempts if a["success"] and a["scenario"] != "report"}
    unit = None
    if published and None not in totals.values():
        unit = Decimal(totals["incrementalCost"]) / len(published)
    return dict(attempts=len(attempts), successes=successes,
                successRate=successes / len(attempts), publishedCases=len(published),
                costPerPublishedCase=unit, **totals)


def compare(batches):
    require(isinstance(batches, list))
    results = {}
    baseline = None
    violations = []
    for batch in batches:
        require(set(batch) == {"entry", "fixtureHash", "currency", "fixedLicense", "attempts"})
        entry = batch["entry"]
        require(entry in ENTRIES and entry not in results)
        require(re.fullmatch("[0-9a-f]{64}", batch["fixtureHash"]))
        require(re.fullmatch("[A-Z]{3}", batch["currency"]))
        attempts = batch["attempts"]
        require(isinstance(attempts, list) and attempts)
        cases = {}
        requests = {}
        seen = set()
        details = []
        by_stage = {}
        for index, attempt in enumerate(attempts, 1):
            require(set(attempt) == {"case", "scenario", "success", "stages"})
            case, scenario = attempt["case"], attempt["scenario"]
            require(type(case) is int and case > 0 and scenario in SCENARIOS)
            require(cases.setdefault(case, scenario) == scenario)
            require(type(attempt["success"]) is bool)
            require(isinstance(attempt["stages"], list) and attempt["stages"])
            for row in attempt["stages"]:
                require({"requestId", "stage"} <= row.keys() <= {"requestId", "stage", *METRICS})
                request = UUID(row["requestId"])
                stage = row["stage"]
                require(stage in STAGES and (request, stage) not in seen)
                seen.add((request, stage))
                alias, owner = requests.setdefault(request, (len(requests) + 1, index))
                require(owner == index)
                metrics = {k: number(row.get(k), k in COUNTS) for k in METRICS}
                row.update(metrics)
                by_stage.setdefault(stage, []).append(metrics)
                details.append(dict(attempt=index, request=alias, case=case, scenario=scenario,
                                    success=attempt["success"], stage=stage, **metrics))
                if entry != "native" and stage in ZERO_CALL and metrics["modelCalls"] != 0:
                    violations.append(dict(entry=entry, request=alias, stage=stage,
                                           status="unknown" if metrics["modelCalls"] is None else "nonzero"))
        identity = (batch["fixtureHash"], batch["currency"], cases)
        if baseline is None:
            require(entry == "native")
            baseline = identity
        require(identity == baseline)
        results[entry] = dict(
            fixedLicense=number(batch["fixedLicense"]), batch=summarize(attempts),
            scenarios={s: summarize([a for a in attempts if a["scenario"] == s])
                       for s in SCENARIOS if s in cases.values()},
            stages={s: {k: total(rows, k) for k in METRICS}
                    for s, rows in by_stage.items()},
            details=details)
    require(baseline)
    return dict(currency=baseline[1], entries=results, zeroCallIssues=violations,
                missingEntries=[e for e in ENTRIES if e not in results],
                missingScenarios=[s for s in SCENARIOS if s not in baseline[2].values()])


def gaps(report):
    """Flag incomplete measurements separately from the zero-call constraint."""
    issues = []
    for entry, data in report["entries"].items():
        absent = [key for key in METRICS if data["batch"][key] is None]
        if data["fixedLicense"] is None:
            absent.append("fixedLicense")
        if data["batch"]["publishedCases"] == 0:
            absent.append("publication")
        if entry != "native":
            absent.extend(stage for stage in ZERO_CALL if stage not in data["stages"])
        successful = {}
        for row in data["details"]:
            if row["success"] and row["scenario"] != "report":
                successful.setdefault(row["attempt"], set()).add(row["stage"])
        for attempt, stages in successful.items():
            absent.extend(f"{attempt}.{stage}" for stage in ("validation", "summary", "publish")
                          if stage not in stages)
        if absent:
            issues.append(dict(entry=entry, missing=absent))
    return issues


def main():
    parser = argparse.ArgumentParser(description="Compare native and external XA batches from stdin")
    parser.add_argument("--template", action="store_true", help="print blank native worksheet")
    parser.add_argument("--require-complete", action="store_true",
                        help="fail when entries, scenarios, usage or costs are missing")
    args = parser.parse_args()
    if args.template:
        attempts = [dict(case=i, scenario=s, success=None,
                         stages=[dict(requestId=None, stage=None, **dict.fromkeys(METRICS))])
                    for i, s in enumerate(SCENARIOS, 1)]
        print(json.dumps([dict(entry="native", fixtureHash=None, currency=None,
                               fixedLicense=None, attempts=attempts)], indent=2))
        return 0
    try:
        report = compare(json.load(sys.stdin, object_pairs_hook=unique_object, parse_float=Decimal))
    except (ValueError, TypeError, AttributeError, ArithmeticError, RecursionError):
        print("Invalid XA batch. Check schema, duplicate requests and baseline alignment.", file=sys.stderr)
        return 2
    if args.require_complete:
        report["measurementGaps"] = gaps(report)
    print(json.dumps(report, default=str, indent=2))
    if args.require_complete and any(report[k] for k in ("missingEntries", "missingScenarios", "measurementGaps")):
        return 1
    return int(bool(report["zeroCallIssues"]))


if __name__ == "__main__":
    sys.exit(main())
