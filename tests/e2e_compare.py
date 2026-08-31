#!/usr/bin/env python3
"""Compare the pinned Python reference with the built Go CLI end to end."""

from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unicodedata


ROOT = Path(__file__).resolve().parents[1]
TESTS = ROOT / "tests"
DOCS = TESTS / "docs"
REFERENCE = TESTS / "reference" / "novocab.py"
REFERENCE_SHA256 = "41dcf7afcd06afc25feadf334e41d7a80c2fa1d9ed52d0933229758c93a29fc1"


def load_reference():
    if unicodedata.unidata_version != "16.0.0":
        raise RuntimeError(
            "E2E comparison requires Python unicodedata 16.0.0; found "
            + unicodedata.unidata_version
        )
    actual_digest = hashlib.sha256(REFERENCE.read_bytes()).hexdigest()
    if actual_digest != REFERENCE_SHA256:
        raise RuntimeError(
            f"Python reference digest mismatch: {actual_digest} != {REFERENCE_SHA256}"
        )
    sys.dont_write_bytecode = True
    spec = importlib.util.spec_from_file_location("novocab_reference", REFERENCE)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"cannot load Python reference: {REFERENCE}")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def verify_corpus() -> list[dict[str, object]]:
    manifest = json.loads((DOCS / "SOURCES.json").read_text(encoding="utf-8"))
    documents = manifest["documents"]
    for entry in documents:
        path = DOCS / entry["file"]
        data = path.read_bytes()
        actual_digest = hashlib.sha256(data).hexdigest()
        if actual_digest != entry["sha256"]:
            raise RuntimeError(
                f"corpus digest mismatch for {path.name}: "
                f"{actual_digest} != {entry['sha256']}"
            )
        if len(data) != entry["bytes"]:
            raise RuntimeError(
                f"corpus size mismatch for {path.name}: "
                f"{len(data)} != {entry['bytes']}"
            )
    return documents


def build_go_binary() -> tuple[Path, tempfile.TemporaryDirectory[str]]:
    temporary = tempfile.TemporaryDirectory(prefix="novocab-go-e2e-")
    binary = Path(temporary.name) / "novocab"
    subprocess.run(
        ["go", "build", "-o", str(binary), "./cmd/novocab"],
        cwd=ROOT,
        check=True,
    )
    return binary, temporary


def run_go(binary: Path, arguments: list[str]) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [str(binary), *arguments],
        cwd=ROOT,
        check=True,
        capture_output=True,
        text=True,
        encoding="utf-8",
    )


def parse_counts(stderr: str) -> dict[str, int]:
    counts = {}
    for line in stderr.splitlines():
        name, value = line.split("\t", 1)
        counts[name] = int(value)
    return counts


def compare(binary: Path, quiet: bool) -> int:
    reference = load_reference()
    documents = verify_corpus()
    differences: list[str] = []
    checks = 0
    total_bytes = 0

    for entry in documents:
        path = DOCS / entry["file"]
        text = path.read_text(encoding="utf-8")
        total_bytes += int(entry["bytes"])

        python_counts = reference.bucket_counts(text)
        go_bucket_run = run_go(binary, ["--buckets", str(path)])
        go_counts = parse_counts(go_bucket_run.stderr)
        for name, expected in python_counts.items():
            checks += 1
            actual = go_counts.get(name)
            if actual != expected:
                differences.append(
                    f"{path.name}: bucket {name}: Python={expected}, Go={actual}"
                )
        unexpected = sorted(set(go_counts) - set(python_counts))
        if unexpected:
            differences.append(f"{path.name}: unexpected Go buckets: {unexpected}")

        document_results = {}
        for profile in ("default", "multilingual"):
            for split_cjk in (False, True):
                for generation in reference.GENERATIONS:
                    arguments = ["-g", generation, "--profile", profile]
                    if split_cjk:
                        arguments.append("--split-cjk-punct")
                    arguments.append(str(path))
                    actual = int(run_go(binary, arguments).stdout.strip())
                    expected = reference.estimate(
                        text,
                        generation,
                        split_cjk_punct=split_cjk,
                        profile=profile,
                    )
                    checks += 1
                    if actual != expected:
                        differences.append(
                            f"{path.name}: generation={generation}, profile={profile}, "
                            f"split_cjk={split_cjk}: Python={expected}, Go={actual}"
                        )
                    document_results[(profile, split_cjk, generation)] = actual

        if not quiet:
            print(
                f"{path.name}: bytes={entry['bytes']}, codepoints={len(text)}, "
                f"claude={document_results[('default', False, 'claude')]}, "
                f"o200k={document_results[('default', False, 'o200k')]}"
            )

    if differences:
        print(f"E2E FAILED: {len(differences)} differences across {checks} checks", file=sys.stderr)
        for difference in differences:
            print(difference, file=sys.stderr)
        return 1

    print(
        f"E2E parity OK: {len(documents)} documents, {total_bytes} bytes, "
        f"{checks} Python/Go values, 0 differences"
    )
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--go-binary", type=Path, help="use an already-built Go CLI")
    parser.add_argument("--quiet", action="store_true", help="only print the final summary")
    args = parser.parse_args()

    temporary = None
    binary = args.go_binary
    if binary is None:
        binary, temporary = build_go_binary()
    try:
        return compare(binary.resolve(), args.quiet)
    finally:
        if temporary is not None:
            temporary.cleanup()


if __name__ == "__main__":
    raise SystemExit(main())
