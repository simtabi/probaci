"""Run local-ci from Python. Needs the local-ci program, and nothing besides Python 3.10.

    import local_ci

    report = local_ci.run("../shop", tier="pre-commit")
    if not report.ok:
        for failure in report.failures:
            print(failure["job"], failure["message"])

It starts `local-ci ... --json` and reads what that prints, so a run has the same
configuration, sandbox, records and guardrails as one from a shell.
"""

from __future__ import annotations

import json
import os
import subprocess
from collections.abc import Iterable, Mapping
from dataclasses import dataclass
from typing import Any

__all__ = ["LocalCIError", "Report", "call", "detect", "failures", "run"]


class LocalCIError(Exception):
    """local-ci could not do what was asked; exit_code says why (docs/tools/commands.md)."""

    def __init__(self, message: str, exit_code: int) -> None:
        super().__init__(message)
        self.exit_code = exit_code


@dataclass(frozen=True)
class Report:
    """What a run found: the document `local-ci run --json` prints."""

    data: Mapping[str, Any]
    exit_code: int

    @property
    def ok(self) -> bool:
        return self.exit_code == 0

    @property
    def failures(self) -> list[dict[str, Any]]:
        return list(self.data.get("failures") or [])


def call(*args: str, program: str | None = None, timeout: float | None = None) -> tuple[dict[str, Any], int]:
    """Run one command with --json and return its document and exit code.

    The program is `program`, else $LOCAL_CI_BIN, else local-ci from PATH.
    """
    command = [program or os.environ.get("LOCAL_CI_BIN") or "local-ci", *args, "--json"]
    try:
        done = subprocess.run(command, capture_output=True, text=True, encoding="utf-8", timeout=timeout, stdin=subprocess.DEVNULL, check=False)
    except FileNotFoundError as e:
        raise LocalCIError(f"{command[0]} is not installed", 4) from e
    try:
        document = json.loads(done.stdout)
    except ValueError as e:
        raise LocalCIError(done.stderr.strip() or "local-ci printed no JSON", done.returncode or 70) from e
    if "error" in document and "jobs" not in document:
        raise LocalCIError(str(document["error"]), done.returncode)
    return document, done.returncode


def run(
    path: str | os.PathLike[str] = ".",
    *,
    tier: str = "",
    jobs: Iterable[str] = (),
    skip: Iterable[str] = (),
    changed_only: bool = False,
    only_failed: bool = False,
    staged: bool = False,
    committed: bool = False,
    config: str = "",
    detect: bool = False,
    no_container: bool = False,
    pull: str = "",
    program: str | None = None,
    timeout: float | None = None,
) -> Report:
    """Run a project's checks. A failed check is in the Report; LocalCIError means there was no run."""
    args = ["run", os.fspath(path), "--quiet"]
    for name, value in (("--tier", tier), ("--config", config), ("--pull", pull)):
        if value:
            args += [name, value]
    for name in jobs:
        args += ["--job", name]
    for name in skip:
        args += ["--skip", name]
    for flag, on in (("--changed-only", changed_only), ("--only-failed", only_failed), ("--staged", staged), ("--committed", committed), ("--detect", detect), ("--no-container", no_container)):
        if on:
            args.append(flag)
    return Report(*call(*args, program=program, timeout=timeout))


def failures(path: str | os.PathLike[str] = ".", *, program: str | None = None) -> dict[str, Any]:
    """The last run's failures, without running again."""
    return call("failures", os.fspath(path), program=program)[0]


def detect(path: str | os.PathLike[str] = ".", *, program: str | None = None) -> dict[str, Any]:
    """The languages, tools and checks local-ci finds in a project."""
    return call("detect", os.fspath(path), program=program)[0]
