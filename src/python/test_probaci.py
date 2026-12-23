"""Needs PROBACI_BIN; `go test .` in src/ builds the program and runs this."""

import tempfile
import unittest
from pathlib import Path

import probaci

CONFIG = """version: 1
runner: {isolation: host}
jobs:
  - {name: good, kind: custom, tiers: [pre-commit], run: "true"}
  - {name: bad, kind: custom, tiers: [pre-commit], run: "echo broken; exit 1"}
"""


class ProbaciTest(unittest.TestCase):
    def setUp(self) -> None:
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.project = Path(folder.name)
        (self.project / ".probaci.yml").write_text(CONFIG, encoding="utf-8")

    def test_a_run_that_passes_and_one_that_fails(self) -> None:
        report = probaci.run(self.project, tier="pre-commit")
        self.assertEqual((report.ok, report.exit_code), (False, 1))
        self.assertEqual([f["job"] for f in report.failures], ["bad"])
        self.assertEqual(probaci.failures(self.project)["exit_code"], 1)
        self.assertTrue(probaci.run(self.project, tier="pre-commit", jobs=["good"]).ok)
        self.assertTrue(probaci.run(self.project, tier="pre-commit", skip=["bad"]).ok)

    def test_what_cannot_run_is_an_error(self) -> None:
        with self.assertRaises(probaci.ProbaciError) as wrong:
            probaci.run(self.project, tier="never")
        self.assertEqual(wrong.exception.exit_code, 2)
        (self.project / ".probaci.yml").write_text("version: 9\n", encoding="utf-8")
        with self.assertRaises(probaci.ProbaciError) as wrong:
            probaci.run(self.project)
        self.assertEqual(wrong.exception.exit_code, 3)
        with self.assertRaises(probaci.ProbaciError) as wrong:
            probaci.detect(self.project, program="no-such-program")
        self.assertEqual(wrong.exception.exit_code, 4)

    def test_detect(self) -> None:
        self.assertIn("packages", probaci.detect(self.project))


if __name__ == "__main__":
    unittest.main()
