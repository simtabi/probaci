"""Needs LOCAL_CI_BIN; `go test .` in src/ builds the program and runs this."""

import tempfile
import unittest
from pathlib import Path

import local_ci

CONFIG = """version: 1
runner: {isolation: host}
jobs:
  - {name: good, kind: custom, tiers: [pre-commit], run: "true"}
  - {name: bad, kind: custom, tiers: [pre-commit], run: "echo broken; exit 1"}
"""


class LocalCITest(unittest.TestCase):
    def setUp(self) -> None:
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.project = Path(folder.name)
        (self.project / ".local-ci.yml").write_text(CONFIG, encoding="utf-8")

    def test_a_run_that_passes_and_one_that_fails(self) -> None:
        report = local_ci.run(self.project, tier="pre-commit")
        self.assertEqual((report.ok, report.exit_code), (False, 1))
        self.assertEqual([f["job"] for f in report.failures], ["bad"])
        self.assertEqual(local_ci.failures(self.project)["exit_code"], 1)
        self.assertTrue(local_ci.run(self.project, tier="pre-commit", jobs=["good"]).ok)
        self.assertTrue(local_ci.run(self.project, tier="pre-commit", skip=["bad"]).ok)

    def test_what_cannot_run_is_an_error(self) -> None:
        with self.assertRaises(local_ci.LocalCIError) as wrong:
            local_ci.run(self.project, tier="never")
        self.assertEqual(wrong.exception.exit_code, 2)
        (self.project / ".local-ci.yml").write_text("version: 9\n", encoding="utf-8")
        with self.assertRaises(local_ci.LocalCIError) as wrong:
            local_ci.run(self.project)
        self.assertEqual(wrong.exception.exit_code, 3)
        with self.assertRaises(local_ci.LocalCIError) as wrong:
            local_ci.detect(self.project, program="no-such-program")
        self.assertEqual(wrong.exception.exit_code, 4)

    def test_detect(self) -> None:
        self.assertIn("packages", local_ci.detect(self.project))


if __name__ == "__main__":
    unittest.main()
