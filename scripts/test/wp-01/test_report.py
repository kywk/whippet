import json
import tempfile
import unittest
from pathlib import Path

from replay import BASE, SOURCE, overlay
from report import adjusted, distribution, export, server


class Baseline(unittest.TestCase):
    def test_overlap(self):
        spans = [dict(stage=k, startMs=a, endMs=b) for k, a, b in [
            ('policy', 10000, 14000), ('model', 2000, 12000),
            ('model', 3000, 4000), ('business', 0, 20000)]]
        self.assertEqual(adjusted(20000, spans, 0), 8000)
        self.assertIsNone(adjusted(20000, None, 0))
        self.assertIsNone(adjusted(20000, spans, None))
        with self.assertRaises(ValueError):
            adjusted(1000, spans, 0)

    def test_percentiles_and_incomplete_matrix(self):
        self.assertEqual(distribution(range(120, 0, -1))['p95'], 114)
        self.assertNotIn('p95', distribution(range(12)))
        with self.assertRaises(ValueError):
            list(server([]))

    def test_overlay_drift(self):
        with tempfile.TemporaryDirectory(dir=BASE) as tmp:
            folder = Path(tmp)
            overlay(folder)
            fixture = folder / 'fixture'
            for replacement in ('samples [5]', 'samples [3] samples [3]'):
                fixture.write_text(SOURCE.read_text().replace('samples [3]', replacement))
                with self.assertRaises(ValueError):
                    overlay(folder, fixture)

    def test_timeout_and_allowlist(self):
        with tempfile.TemporaryDirectory(dir=BASE) as tmp:
            folder = Path(tmp)
            row = dict(elapsedMs=300, outcome='timeout', raw='discard')
            stats = export(folder, '9406820', 4, 'silent', [row])
            self.assertIsNone(stats['adjustedMs'])
            self.assertEqual(json.loads((folder/'silent.jsonl').read_text()), dict(
                schema=1, service='whippet', version='9406820', trace='04000000',
                group='fault', elapsedMs=300, outcome='timeout', clockErrorMs=0, spans=None))


if __name__ == '__main__':
    unittest.main()
