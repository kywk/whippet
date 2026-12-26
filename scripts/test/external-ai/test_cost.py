import json
import subprocess
import sys
import unittest
from pathlib import Path
from uuid import UUID

import cost


def batch(entry="native"):
    def attempt(i, success):
        row = dict.fromkeys(cost.METRICS, 0)
        row.update(requestId=str(UUID(int=i)), stage="query", incrementalCost=i)
        return dict(case=1, scenario="reuse", success=success, stages=[row])

    return dict(entry=entry, fixtureHash="a" * 64, currency="TWD", fixedLicense=10,
                attempts=[attempt(1, False), attempt(2, True)])


def cli(data, *options):
    return subprocess.run([sys.executable, "-B", str(Path(cost.__file__)), *options],
                          input=json.dumps(data), capture_output=True, text=True)


class CostTest(unittest.TestCase):
    def test_failed_attempt_and_distinct_publications(self):
        data = batch()
        data["attempts"].append(dict(case=1, scenario="reuse", success=True, stages=[
            dict(data["attempts"][0]["stages"][0], requestId=str(UUID(int=3)), stage="summary")]))
        result = cost.compare([data])["entries"]["native"]
        self.assertEqual(result["batch"]["costPerPublishedCase"], 4)
        self.assertEqual(result["batch"]["successRate"], 2 / 3)
        self.assertEqual(result["stages"]["summary"]["incrementalCost"], 1)

    def test_unknown(self):
        for change in ("missing", "failed", "report"):
            data = batch()
            if change == "missing":
                del data["attempts"][0]["stages"][0]["credits"]
            elif change == "failed":
                data["attempts"][1]["success"] = False
            else:
                for attempt in data["attempts"]:
                    attempt["scenario"] = "report"
            self.assertIsNone(cost.compare([data])["entries"]["native"]["batch"]["costPerPublishedCase"])

    def test_external_calls_and_redaction(self):
        data = [batch(e) for e in cost.ENTRIES]
        data[0]["attempts"][0]["stages"][0]["modelCalls"] = 1
        data[1]["attempts"][0]["stages"][0]["modelCalls"] = 1
        data[2]["attempts"][0]["stages"][0].update(stage="plan_propose", modelCalls=None)
        result = cli(data)
        self.assertEqual(result.returncode, 1)
        self.assertNotIn(str(UUID(int=1)), result.stdout)
        self.assertEqual([i["status"] for i in json.loads(result.stdout)["zeroCallIssues"]],
                         ["nonzero", "unknown"])

    def test_rollout_requires_complete_measurements(self):
        data = [batch(e) for e in cost.ENTRIES]
        for entry in data:
            entry["attempts"] = [
                dict(case=i, scenario=scenario, success=True, stages=[
                    dict(entry["attempts"][0]["stages"][0], requestId=str(UUID(int=i)), stage=stage)
                    for stage in (("query",) if scenario == "report" else
                                  ("plan_propose", "validation", "summary", "publish"))])
                for i, scenario in enumerate(cost.SCENARIOS, 1)]
        self.assertEqual(cli(data, "--require-complete").returncode, 0)
        data[1]["fixedLicense"] = None
        data[1]["attempts"][1]["stages"].pop()
        self.assertEqual(cli(data).returncode, 0)
        result = cli(data, "--require-complete")
        self.assertEqual(result.returncode, 1)
        self.assertEqual(json.loads(result.stdout)["measurementGaps"],
                         [{"entry": "copilot", "missing": ["fixedLicense", "2.publish"]}])

    def test_invalid_input(self):
        for field in (dict(fixtureHash="b" * 64), dict(currency="USD")):
            with self.assertRaises(ValueError):
                cost.compare([batch(), dict(batch("second"), **field)])
        data = batch()
        data["attempts"] *= 2
        with self.assertRaises(ValueError):
            cost.compare([data])
        result = cli([dict(batch(), note="private-text")])
        self.assertEqual(result.returncode, 2)
        self.assertNotIn("private-text", result.stderr + result.stdout)
