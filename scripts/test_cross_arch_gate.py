#!/usr/bin/env python3
"""Adversarial and contract test suite for CI-01 cross-arch differential gate."""
from __future__ import annotations

import copy
import csv
from datetime import date
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

REPO_ROOT = Path(__file__).resolve().parents[1]
SCRIPTS_DIR = REPO_ROOT / "scripts"
sys.dont_write_bytecode = True
sys.path.insert(0, str(SCRIPTS_DIR))

import cross_arch_gate as gate  # noqa: E402

BASELINE_PATH = REPO_ROOT / "testdata" / "crossarch" / "baseline.json"
HIST_CSV = REPO_ROOT / "testdata" / "crossarch" / "historical_49478001407.csv"
HIST_JSON = REPO_ROOT / "testdata" / "crossarch" / "historical_49478001407.json"
WORKFLOW_PATH = REPO_ROOT / ".github" / "workflows" / "cross-arch-diff.yml"
SCRIPT_PATH = REPO_ROOT / "scripts" / "cross-arch-diff.sh"


def run_gate_cli(*args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [sys.executable, str(SCRIPTS_DIR / "cross_arch_gate.py"), *args],
        text=True,
        capture_output=True,
        encoding="utf-8",
    )


def write_structured_run(base_dir: Path, docs: dict[str, dict]) -> Path:
    base_dir.mkdir(parents=True, exist_ok=True)
    for arch, doc in docs.items():
        p = base_dir / arch / "result.json"
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(json.dumps(doc, indent=2), encoding="utf-8")
    return base_dir


def parse_workflow_on_block(yaml_text: str) -> dict[str, list[str] | None]:
    """Minimal deterministic parser for top-level `on:` trigger block in GitHub Actions YAML."""
    lines = yaml_text.splitlines()
    in_on = False
    triggers: dict[str, list[str] | None] = {}
    cur_trigger: str | None = None
    in_paths = False

    for raw in lines:
        stripped = raw.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        if indent == 0:
            if stripped == "on:":
                in_on = True
                continue
            elif in_on:
                break
            continue
        if not in_on:
            continue
        if indent == 2 and stripped.endswith(":"):
            cur_trigger = stripped[:-1].strip()
            triggers[cur_trigger] = None
            in_paths = False
        elif indent == 4 and cur_trigger:
            if stripped == "paths:":
                triggers[cur_trigger] = []
                in_paths = True
            else:
                in_paths = False
        elif indent >= 6 and in_paths and cur_trigger and stripped.startswith("- "):
            pat = stripped[2:].strip().strip('"').strip("'")
            assert isinstance(triggers[cur_trigger], list)
            triggers[cur_trigger].append(pat)
    return triggers


def workflow_matches_pr_files(triggers: dict[str, list[str] | None], changed_files: list[str]) -> bool:
    if "pull_request" not in triggers:
        return False
    paths = triggers["pull_request"]
    if paths is None:
        # No paths filter -> every pull_request event triggers the workflow.
        return True
    for f in changed_files:
        for pat in paths:
            regex = "^" + re.escape(pat).replace(r"\*\*", ".*").replace(r"\*", "[^/]*") + "$"
            if re.match(regex, f):
                return True
    return False


class CrossArchGateTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.baseline = gate.load_baseline(BASELINE_PATH, verify_snapshot_hash=True)
        cls.hist_csv_text = HIST_CSV.read_text(encoding="utf-8")
        cls.hist_rows = list(csv.reader(io.StringIO(cls.hist_csv_text)))[1:]

    def _mutate_csv(self, changes: dict[int, list[str] | None], extra: list[str] | None = None) -> str:
        buf = io.StringIO(newline="")
        w = csv.writer(buf)
        w.writerow(gate.LEGACY_HEADER)
        for idx, row in enumerate(self.hist_rows):
            if idx in changes and changes[idx] is None:
                continue
            w.writerow(changes.get(idx, row))
        if extra is not None:
            w.writerow(extra)
        return buf.getvalue()

    def _row_idx(self, arch: str, fn: str) -> int:
        return next(i for i, r in enumerate(self.hist_rows) if r[0] == arch and r[1] == fn)

    def test_01_selftest_no_args_exits_0(self) -> None:
        proc = run_gate_cli()
        self.assertEqual(proc.returncode, 0, proc.stderr + proc.stdout)
        self.assertIn("SELFTEST OK", proc.stdout)

    def test_02_historical_csv_default_strict_exits_1(self) -> None:
        proc = run_gate_cli("--candidate", str(HIST_CSV), "--as-of", "2026-12-15")
        self.assertEqual(proc.returncode, 1, proc.stderr + proc.stdout)
        self.assertIn("MATCH 12/32 (retained=12, new_match=0)", proc.stdout)
        self.assertIn("UNRESOLVED 20", proc.stdout)
        self.assertIn("CHANNEL no_new_regression=PASS | CHANNEL all_semantic_pass=FAIL", proc.stdout)
        self.assertIn("INCOMPLETE | unresolved failures", proc.stdout)
        # Verify all 20 CI-02 X01..X20 tickets are bound in output.
        for i in range(1, 21):
            self.assertIn(f"ticket=CI-02#X{i:02d}", proc.stdout)

    def test_03_historical_csv_allow_known_reports_incomplete_12_retained_20_unresolved(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            rep_path = Path(td) / "report.json"
            proc = run_gate_cli(
                "--candidate", str(HIST_CSV),
                "--allow-known",
                "--as-of", "2026-12-15",
                "--report-json", str(rep_path),
            )
            self.assertEqual(proc.returncode, 0, proc.stderr + proc.stdout)
            self.assertIn("INCOMPLETE | unresolved failures | non-regression only", proc.stdout)
            rep = json.loads(rep_path.read_text(encoding="utf-8"))
            self.assertEqual(rep["counts"]["retained"], 12)
            self.assertEqual(rep["counts"]["known_failure"], 20)
            # Unresolved items MUST NOT be counted into MATCH count.
            self.assertEqual(rep["counts"]["match"], 12)
            self.assertTrue(rep["channels"]["no_new_regression"])
            self.assertFalse(rep["channels"]["all_semantic_pass"])

    def test_04_historical_jobs_json_migration_and_export(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            out_csv = Path(td) / "exported.csv"
            proc = run_gate_cli(
                "--jobs", str(HIST_JSON),
                "--run", "49478001407",
                "--export", str(out_csv),
                "--allow-known",
                "--as-of", "2026-12-15",
            )
            self.assertEqual(proc.returncode, 0, proc.stderr + proc.stdout)
            self.assertTrue(out_csv.is_file())
            # Second export to existing path must fail (no overwrite).
            proc2 = run_gate_cli(
                "--jobs", str(HIST_JSON),
                "--run", "49478001407",
                "--export", str(out_csv),
                "--allow-known",
            )
            self.assertEqual(proc2.returncode, 2)

    def test_05_swap_amd64_and_arm_crc32_keeping_12_matches_must_fail(self) -> None:
        # Legacy CSV
        i_amd = self._row_idx("amd64", "kernel_crc32")
        i_arm = self._row_idx("arm", "kernel_crc32")
        r_amd, r_arm = self.hist_rows[i_amd], self.hist_rows[i_arm]
        swapped = self._mutate_csv({
            i_amd: r_amd[:2] + r_arm[2:4] + r_amd[4:],
            i_arm: r_arm[:2] + r_amd[2:4] + r_arm[4:],
        })
        parsed = gate.parse_legacy_csv(swapped, self.baseline)
        rep = gate.evaluate(self.baseline, parsed, allow_known=True, as_of=date(2026, 12, 15))
        self.assertEqual(rep["counts"]["match"], 12)
        self.assertEqual(rep["counts"]["retained"], 11)
        self.assertEqual(rep["counts"]["new_match"], 1)
        self.assertEqual(rep["counts"]["regression_or_changed"], 1)
        self.assertEqual(rep["exit_code"], 1)
        self.assertFalse(rep["channels"]["no_new_regression"])

        # Structured JSON
        with tempfile.TemporaryDirectory() as td:
            docs = gate.build_synthetic_structured_run(self.baseline)
            amd_k = next(k for k in docs["amd64"]["kernels"] if k["function"] == "kernel_crc32")
            arm_k = next(k for k in docs["arm"]["kernels"] if k["function"] == "kernel_crc32")
            amd_k_copy, arm_k_copy = copy.deepcopy(amd_k), copy.deepcopy(arm_k)
            amd_k.update({k: arm_k_copy[k] for k in ("category", "stage", "got", "raw_rc", "detail", "legacy_status")})
            arm_k.update({k: amd_k_copy[k] for k in ("category", "stage", "got", "raw_rc", "detail", "legacy_status")})
            rdir = write_structured_run(Path(td), docs)
            proc = run_gate_cli("--results-dir", str(rdir), "--allow-known", "--as-of", "2026-12-15")
            self.assertEqual(proc.returncode, 1)
            self.assertIn("REGRESSION_OR_CHANGED amd64 kernel_crc32", proc.stdout)

    def test_06_diff_to_crash_changed_value_and_timeout_must_fail(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            # DIFF -> crash (rc=139)
            docs_crash = gate.build_synthetic_structured_run(self.baseline)
            k = next(x for x in docs_crash["arm"]["kernels"] if x["function"] == "kernel_crc32")
            k.update({
                "category": "signal",
                "stage": "host_run",
                "got": "",
                "raw_rc": 139,
                "signal": 11,
                "rc_139_recorded": True,
                "detail": "RUN_ERR(rc=139):terminated by signal SIGSEGV",
                "legacy_status": "RUN_ERR(rc=139)",
            })
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "crash", docs_crash)), "--allow-known", "--as-of", "2026-12-15")
            self.assertEqual(proc.returncode, 1)
            self.assertIn("REGRESSION_OR_CHANGED arm kernel_crc32", proc.stdout)

            # DIFF -> changed diff value
            docs_val = gate.build_synthetic_structured_run(self.baseline)
            k = next(x for x in docs_val["arm"]["kernels"] if x["function"] == "kernel_crc32")
            k.update({
                "got": "0x12345678",
                "detail": "DIFF:oracle=0x2d414dba got=0x12345678",
            })
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "val", docs_val)), "--allow-known", "--as-of", "2026-12-15")
            self.assertEqual(proc.returncode, 1)
            self.assertIn("REGRESSION_OR_CHANGED arm kernel_crc32", proc.stdout)

            # DIFF -> timeout
            docs_to = gate.build_synthetic_structured_run(self.baseline)
            k = next(x for x in docs_to["arm"]["kernels"] if x["function"] == "kernel_crc32")
            k.update({
                "category": "timeout",
                "stage": "host_run",
                "got": "",
                "raw_rc": 124,
                "timed_out": True,
                "detail": "RUN_TIMEOUT(>5000ms)",
                "legacy_status": "RUN_TIMEOUT(>5s)",
            })
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "to", docs_to)), "--allow-known", "--as-of", "2026-12-15")
            self.assertEqual(proc.returncode, 1)
            self.assertIn("REGRESSION_OR_CHANGED arm kernel_crc32", proc.stdout)

    def test_07_duplicate_key_replacing_missing_and_mixed_runs_must_fail(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            # Duplicate key replacing missing key (still 4 kernels in amd64, 32 total)
            docs_dup = gate.build_synthetic_structured_run(self.baseline)
            docs_dup["amd64"]["kernels"][1] = copy.deepcopy(docs_dup["amd64"]["kernels"][0])
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "dup", docs_dup)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("duplicate kernel key", proc.stderr)

            # Mixed run IDs
            docs_mix = gate.build_synthetic_structured_run(self.baseline)
            docs_mix["s390x"]["run_id"] = "99999999999"
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "mix", docs_mix)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("mixed run IDs", proc.stderr)

            # Reused job URL across arches
            docs_job = gate.build_synthetic_structured_run(self.baseline)
            docs_job["s390x"]["job_url"] = docs_job["amd64"]["job_url"]
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "job", docs_job)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("reused job", proc.stderr)

    def test_08_wrong_endianness_and_detect_alias_must_fail(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            # s390x wrongly reported as little-endian
            docs_be = gate.build_synthetic_structured_run(self.baseline)
            docs_be["s390x"]["elf"]["reify_detect"]["byte_order"] = "little"
            docs_be["s390x"]["elf"]["reify_detect"]["elf_data"] = "ELFDATA2LSB"
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "s390_le", docs_be)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("byte_order", proc.stderr)

            # mips64el wrongly reported as big-endian
            docs_le = gate.build_synthetic_structured_run(self.baseline)
            docs_le["mips64el"]["elf"]["reify_detect"]["byte_order"] = "big"
            docs_le["mips64el"]["elf"]["reify_detect"]["elf_data"] = "ELFDATA2MSB"
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "mips_be", docs_le)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("byte_order", proc.stderr)

            # Wrong detect canonical alias (arm64 claiming amd64)
            docs_alias = gate.build_synthetic_structured_run(self.baseline)
            docs_alias["arm64"]["elf"]["reify_detect"]["arch"] = "amd64"
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "alias", docs_alias)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("canonical aliases", proc.stderr)

            # Canonical alias mips64 + little-endian IS accepted
            docs_ok = gate.build_synthetic_structured_run(self.baseline)
            docs_ok["mips64el"]["elf"]["reify_detect"]["arch"] = "mips64"
            docs_ok["ppc64le"]["elf"]["reify_detect"]["arch"] = "ppc64"
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "alias_ok", docs_ok)), "--allow-known", "--as-of", "2026-12-15")
            self.assertEqual(proc.returncode, 0, proc.stderr + proc.stdout)

    def test_09_fabricated_pass_partial_and_unclassified_rc139_must_fail(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            # Fabricated PASS in summary
            docs_p1 = gate.build_synthetic_structured_run(self.baseline)
            docs_p1["arm"]["summary"]["status"] = "PASS"
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "p1", docs_p1)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("PASS", proc.stderr)

            # Fabricated PASS in kernel category
            docs_p2 = gate.build_synthetic_structured_run(self.baseline)
            docs_p2["arm"]["kernels"][0]["category"] = "PASS"
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "p2", docs_p2)), "--allow-known")
            self.assertEqual(proc.returncode, 2)

            # Partial=true pretending to be match
            docs_part = gate.build_synthetic_structured_run(self.baseline)
            docs_part["amd64"]["kernels"][0]["partial"] = True
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "part", docs_part)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("partial=true", proc.stderr)

            # raw_rc=139 without rc_139_recorded=true
            docs_139 = gate.build_synthetic_structured_run(self.baseline)
            k386 = next(x for x in docs_139["386"]["kernels"] if x["function"] == "kernel_crc32")
            k386["rc_139_recorded"] = False
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "rc139", docs_139)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("rc_139_recorded", proc.stderr)

    def test_10_missing_arch_and_simulated_matrix_cancellation_must_fail(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            # One matrix leg cancelled (ppc64le missing)
            docs_miss = gate.build_synthetic_structured_run(self.baseline)
            del docs_miss["ppc64le"]
            proc = run_gate_cli(
                "--results-dir", str(write_structured_run(Path(td) / "cancel_one", docs_miss)),
                "--allow-known",
                "--matrix-outcome", "cancelled",
            )
            self.assertEqual(proc.returncode, 2)
            self.assertIn("missing architectures", proc.stderr)
            self.assertIn("ppc64le", proc.stderr)

            # Empty directory (all 8 cancelled)
            empty_dir = Path(td) / "cancel_all"
            empty_dir.mkdir()
            proc_all = run_gate_cli("--results-dir", str(empty_dir), "--allow-known", "--matrix-outcome", "cancelled")
            self.assertEqual(proc_all.returncode, 2)
            for arch in self.baseline["arches"]:
                self.assertIn(arch, proc_all.stderr)

            # Even if all 8 files exist, --matrix-outcome cancelled MUST block
            docs_full = gate.build_synthetic_structured_run(self.baseline)
            proc_c = run_gate_cli(
                "--results-dir", str(write_structured_run(Path(td) / "cancel_flag", docs_full)),
                "--allow-known",
                "--as-of", "2026-12-15",
                "--matrix-outcome", "cancelled",
            )
            self.assertEqual(proc_c.returncode, 1)
            self.assertIn("STRUCTURAL_ERROR matrix job outcome is 'cancelled'", proc_c.stdout)

    def test_11_expired_exemption_and_post_fix_regression_replay_must_fail(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            # 1) Expired exemption via --as-of past review_date
            proc_exp = run_gate_cli(
                "--candidate", str(HIST_CSV),
                "--allow-known",
                "--as-of", "2027-07-01",
            )
            self.assertEqual(proc_exp.returncode, 1)
            self.assertIn("EXPIRED_EXEMPTION", proc_exp.stdout)

            # 2) Single expired item in baseline
            exp_raw = copy.deepcopy(self.baseline["raw"])
            exp_raw["known_failures"][0]["review_date"] = "2026-01-01"
            exp_bp = Path(td) / "expired_one.json"
            exp_bp.write_text(json.dumps(exp_raw), encoding="utf-8")
            proc_exp1 = run_gate_cli(
                "--baseline", str(exp_bp),
                "--candidate", str(HIST_CSV),
                "--allow-known",
                "--as-of", "2026-12-15",
            )
            self.assertEqual(proc_exp1.returncode, 1)
            self.assertIn("EXPIRED_EXEMPTION riscv64 kernel_switch32 ticket=CI-02#X01", proc_exp1.stdout)

            # 3) Simulated fix of X08 (arm/kernel_crc32): remove exemption & promote to frozen_matches.
            fixed_raw = copy.deepcopy(self.baseline["raw"])
            fixed_raw["known_failures"] = [x for x in fixed_raw["known_failures"] if x["id"] != "X08"]
            fixed_raw["frozen_matches"].append({
                "arch": "arm",
                "function": "kernel_crc32",
                "expected": "0x2d414dba",
                "evidence_url": "simulated-fix-commit",
            })
            fixed_bp = Path(td) / "fixed_x08_baseline.json"
            fixed_bp.write_text(json.dumps(fixed_raw), encoding="utf-8")

            # Baseline policy allows monotonic tightening (removing X08 exemption)
            proc_pol_ok = run_gate_cli("--check-baseline-policy", str(BASELINE_PATH), str(fixed_bp))
            self.assertEqual(proc_pol_ok.returncode, 0, proc_pol_ok.stderr)

            # Fixed candidate with arm/kernel_crc32=MATCH passes --allow-known with 13 retained, 19 unresolved
            docs_fixed = gate.build_synthetic_structured_run(self.baseline)
            k_arm = next(x for x in docs_fixed["arm"]["kernels"] if x["function"] == "kernel_crc32")
            k_arm.update({
                "category": "match",
                "stage": "diff_compare",
                "got": "0x2d414dba",
                "raw_rc": 0,
                "detail": "MATCH:0x2d414dba",
                "legacy_status": "MATCH",
            })
            proc_fixed_ok = run_gate_cli(
                "--baseline", str(fixed_bp),
                "--results-dir", str(write_structured_run(Path(td) / "fixed_run", docs_fixed)),
                "--allow-known",
                "--as-of", "2026-12-15",
            )
            self.assertEqual(proc_fixed_ok.returncode, 0, proc_fixed_ok.stderr + proc_fixed_ok.stdout)
            self.assertIn("MATCH 13/32 (retained=13, new_match=0) | UNRESOLVED 19", proc_fixed_ok.stdout)

            # Replaying old historical failure after X08 fix MUST BE REJECTED!
            proc_regress = run_gate_cli(
                "--baseline", str(fixed_bp),
                "--candidate", str(HIST_CSV),
                "--allow-known",
                "--as-of", "2026-12-15",
            )
            self.assertEqual(proc_regress.returncode, 1)
            self.assertIn("REGRESSION_OR_CHANGED arm kernel_crc32", proc_regress.stdout)

    def test_12_baseline_policy_rejects_same_pr_relaxation(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            # Relaxing amd64/kernel_crc32 from frozen_matches to known_failures
            bad_raw = copy.deepcopy(self.baseline["raw"])
            bad_raw["frozen_matches"] = [
                x for x in bad_raw["frozen_matches"] if not (x["arch"] == "amd64" and x["function"] == "kernel_crc32")
            ]
            bad_raw["known_failures"].append({
                "id": "X99",
                "ticket": "CI-02#X99",
                "arch": "amd64",
                "function": "kernel_crc32",
                "category": "diff",
                "stage": "diff_compare",
                "legacy_status": "DIFF",
                "raw_rc": 0,
                "expected": "0x2d414dba",
                "got": "0x00000000",
                "fingerprint": "DIFF:oracle=0x2d414dba got=0x00000000",
                "owner": "pr-author",
                "review_date": "2027-06-30",
                "evidence_url": "https://example.invalid/job/1",
                "allow_known_jt_missing": False,
            })
            bad_bp = Path(td) / "relaxed.json"
            bad_bp.write_text(json.dumps(bad_raw), encoding="utf-8")
            proc = run_gate_cli("--check-baseline-policy", str(BASELINE_PATH), str(bad_bp))
            self.assertEqual(proc.returncode, 1)
            self.assertIn("POLICY_VIOLATION", proc.stderr)

            # Extending review_date in same PR must be rejected
            ext_raw = copy.deepcopy(self.baseline["raw"])
            ext_raw["known_failures"][0]["review_date"] = "2028-12-31"
            ext_bp = Path(td) / "extended.json"
            ext_bp.write_text(json.dumps(ext_raw), encoding="utf-8")
            proc2 = run_gate_cli("--check-baseline-policy", str(BASELINE_PATH), str(ext_bp))
            self.assertEqual(proc2.returncode, 1)
            self.assertIn("extended review_date", proc2.stderr)

    def test_13_symbols_uniqueness_and_jump_table_fixtures(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            # Non-unique symbol (count=2)
            docs_sym = gate.build_synthetic_structured_run(self.baseline)
            docs_sym["amd64"]["symbols"]["resolved"]["kernel_crc32"]["count"] = 2
            proc = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "sym", docs_sym)), "--allow-known")
            self.assertEqual(proc.returncode, 2)
            self.assertIn("non-unique", proc.stderr)

            # False positive jump table in without_jumptable_fixture
            docs_nojt = gate.build_synthetic_structured_run(self.baseline)
            docs_nojt["amd64"]["jump_tables"]["without_jumptable_fixture"]["jump_table_count"] = 1
            proc2 = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "nojt", docs_nojt)), "--allow-known", "--as-of", "2026-12-15")
            self.assertEqual(proc2.returncode, 1)
            self.assertIn("without_jumptable_fixture", proc2.stdout)

            # Missing jump table on amd64 when indirect branch present
            docs_jt = gate.build_synthetic_structured_run(self.baseline)
            docs_jt["amd64"]["jump_tables"]["with_jumptable_fixture"]["jump_table_count"] = 0
            proc3 = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "jt", docs_jt)), "--allow-known", "--as-of", "2026-12-15")
            self.assertEqual(proc3.returncode, 1)
            self.assertIn("requires jump table", proc3.stdout)

            # Out-of-bounds target validation failure on with_jumptable_fixture
            docs_oob = gate.build_synthetic_structured_run(self.baseline)
            docs_oob["arm"]["jump_tables"]["with_jumptable_fixture"]["targets_valid"] = False
            proc4 = run_gate_cli("--results-dir", str(write_structured_run(Path(td) / "oob", docs_oob)), "--allow-known", "--as-of", "2026-12-15")
            self.assertEqual(proc4.returncode, 1)
            self.assertIn("target/default validation", proc4.stdout)

    def test_14_workflow_triggers_and_aggregation_structure(self) -> None:
        wf_text = WORKFLOW_PATH.read_text(encoding="utf-8")
        triggers = parse_workflow_on_block(wf_text)

        self.assertIn("schedule", triggers)
        self.assertIn("workflow_dispatch", triggers)
        self.assertIn("pull_request", triggers)

        # Must trigger on go.mod-only, go.sum-only, core Go-only, generator/table/fixture/script/baseline/workflow PRs!
        required_events = [
            ["go.mod"],
            ["go.sum"],
            ["reify.go"],
            ["cmd/reify/main.go"],
            ["internal/service/service.go"],
            ["schema/schema.go"],
            ["internal/backend/native/native.go"],
            ["testdata/crossarch/baseline.json"],
            ["scripts/cross-arch-diff.sh"],
            ["scripts/cross_arch_gate.py"],
            [".github/workflows/cross-arch-diff.yml"],
        ]
        for files in required_events:
            self.assertTrue(
                workflow_matches_pr_files(triggers, files),
                f"workflow failed to trigger on PR changing only {files}",
            )

        # Structural guarantees in workflow YAML
        self.assertIn("fail-fast: false", wf_text)
        self.assertIn("if: always()", wf_text)
        self.assertIn("actions/upload-artifact@v4", wf_text)
        self.assertIn("actions/download-artifact@v4", wf_text)
        self.assertIn("aggregate-non-regression:", wf_text)
        self.assertIn("aggregate-all-semantic:", wf_text)
        self.assertIn("ref: ${{ github.base_ref }}", wf_text)
        self.assertIn("--check-baseline-policy", wf_text)
        self.assertIn("--allow-known", wf_text)
        self.assertIn("--matrix-outcome", wf_text)

    def test_15_shell_script_hardening_and_tool_missing_behavior(self) -> None:
        text = SCRIPT_PATH.read_text(encoding="utf-8")
        self.assertNotIn("\r", text, "cross-arch-diff.sh must use LF line endings")
        self.assertIn('STRICT_DIFF="${STRICT_DIFF:-1}"', text)
        self.assertIn('ALLOW_MISSING_TOOLS="${ALLOW_MISSING_TOOLS:-0}"', text)
        code_lines = "\n".join(l for l in text.splitlines() if not l.lstrip().startswith("#"))
        self.assertNotIn("[NOTE]", code_lines, "silent [NOTE] fallback must be removed")
        self.assertNotIn("[PASS]", code_lines, "legacy [PASS] output must be removed")
        self.assertNotIn("[SKIP]", code_lines, "silent [SKIP] output must be removed")
        self.assertIn("kernels_no_jt.c", text)
        self.assertIn("-fno-jump-tables", text)
        self.assertIn("rc_139_recorded", text)

        bash_bin = shutil.which("bash") or (r"C:\Program Files\Git\bin\bash.exe" if Path(r"C:\Program Files\Git\bin\bash.exe").is_file() else None)
        if bash_bin:
            syntax = subprocess.run([bash_bin, "-n", str(SCRIPT_PATH)], capture_output=True, text=True)
            self.assertEqual(syntax.returncode, 0, syntax.stderr)

            # Behavioral test: running with missing cross-compiler MUST NOT skip/pass;
            # it MUST fail non-zero and emit structured result.json with category="tool_missing".
            with tempfile.TemporaryDirectory() as td:
                fake_reify = Path(td) / "fake-reify.sh"
                fake_reify.write_text("#!/usr/bin/env bash\nexit 0\n", encoding="utf-8")
                os.chmod(fake_reify, 0o755)
                art_dir = Path(td) / "artifacts"
                env = dict(os.environ)
                env["PYTHON_BIN"] = sys.executable
                env["ARTIFACT_DIR"] = str(art_dir)
                env["HOST_CC"] = "nonexistent-host-cc-ci01-test"
                env["RUN_ID"] = "12345"
                res = subprocess.run(
                    [bash_bin, str(SCRIPT_PATH), str(fake_reify), "s390x"],
                    env=env,
                    capture_output=True,
                    text=True,
                    cwd=str(REPO_ROOT),
                )
                self.assertNotEqual(res.returncode, 0, "missing tool must fail in default strict mode")
                self.assertIn("[TOOL_MISSING]", res.stdout)
                rjson = art_dir / "s390x" / "result.json"
                self.assertTrue(rjson.is_file(), f"missing structured result.json: stdout={res.stdout} stderr={res.stderr}")
                doc = json.loads(rjson.read_text(encoding="utf-8"))
                self.assertEqual(doc["summary"]["status"], "FAIL")
                self.assertEqual(len(doc["kernels"]), 4)
                for k in doc["kernels"]:
                    self.assertEqual(k["category"], "tool_missing")
                    self.assertEqual(k["stage"], "toolchain")

    def test_16_all_failure_categories_and_run_bounded_execution(self) -> None:
        # 1) Verify every non-match failure category in the 9-category taxonomy blocks the gate.
        with tempfile.TemporaryDirectory() as td:
            category_cases = [
                ("tool_missing", "toolchain", 127, False, "TOOL_MISSING:gcc missing", "TOOL_MISSING"),
                ("timeout", "host_run", 124, True, "RUN_TIMEOUT(>5000ms)", "RUN_TIMEOUT(>5s)"),
                ("signal", "host_run", 139, False, "RUN_ERR(rc=139):terminated by signal SIGSEGV", "RUN_ERR(rc=139)"),
                ("non_zero", "host_run", 42, False, "RUN_ERR(rc=42):nonzero", "RUN_ERR(rc=42)"),
                ("empty_output", "host_run", 0, False, "EMPTY_OUTPUT:empty stdout", "EMPTY_OUTPUT"),
                ("source_err", "source", 1, False, "SOURCE_ERR(rc=1):lift failed", "SOURCE_ERR(rc=1)"),
                ("compile_err", "host_compile", 1, False, "COMPILE_ERR:syntax error", "COMPILE_ERR"),
                ("diff", "diff_compare", 0, False, "DIFF:oracle=0x2d414dba got=0xdeadbeef", "DIFF"),
            ]
            for cat, stage, raw_rc, timed_out, detail, legacy in category_cases:
                docs = gate.build_synthetic_structured_run(self.baseline)
                k = next(x for x in docs["amd64"]["kernels"] if x["function"] == "kernel_crc32")
                k.update({
                    "category": cat,
                    "stage": stage,
                    "got": "0xdeadbeef" if cat == "diff" else "",
                    "raw_rc": raw_rc,
                    "signal": 11 if cat == "signal" else None,
                    "rc_139_recorded": raw_rc == 139,
                    "timed_out": timed_out,
                    "detail": detail,
                    "legacy_status": legacy,
                })
                rdir = write_structured_run(Path(td) / f"cat_{cat}", docs)
                proc = run_gate_cli("--results-dir", str(rdir), "--allow-known", "--as-of", "2026-12-15")
                self.assertEqual(proc.returncode, 1, f"category {cat} must block gate: {proc.stdout} {proc.stderr}")
                self.assertIn(f"cat={cat}", proc.stdout)

        # 2) Extract run_bounded.py from cross-arch-diff.sh and exercise timeout, non-zero, and missing binary.
        script_text = SCRIPT_PATH.read_text(encoding="utf-8")
        m = re.search(r"cat > \"\$WORKDIR/run_bounded\.py\" <<'PY'\n(.*?)\nPY\b", script_text, flags=re.S)
        self.assertIsNotNone(m, "run_bounded.py heredoc missing")
        with tempfile.TemporaryDirectory() as td:
            rb = Path(td) / "run_bounded.py"
            rb.write_text(m.group(1), encoding="utf-8")

            # Timeout test
            meta_to = Path(td) / "to.meta.json"
            p_to = subprocess.run(
                [sys.executable, str(rb), "0.3", str(Path(td) / "to.out"), str(Path(td) / "to.err"), str(meta_to),
                 "--", sys.executable, "-c", "import time; time.sleep(30)"],
                capture_output=True, text=True, timeout=10,
            )
            self.assertEqual(p_to.returncode, 124)
            m_to = json.loads(meta_to.read_text(encoding="utf-8"))
            self.assertTrue(m_to["timed_out"])
            self.assertEqual(m_to["raw_rc"], 124)

            # Non-zero exit test
            meta_nz = Path(td) / "nz.meta.json"
            err_nz = Path(td) / "nz.err"
            p_nz = subprocess.run(
                [sys.executable, str(rb), "5", str(Path(td) / "nz.out"), str(err_nz), str(meta_nz),
                 "--", sys.executable, "-c", "import sys; sys.stderr.write('boom\\n'); sys.exit(7)"],
                capture_output=True, text=True, timeout=10,
            )
            self.assertEqual(p_nz.returncode, 7)
            m_nz = json.loads(meta_nz.read_text(encoding="utf-8"))
            self.assertFalse(m_nz["timed_out"])
            self.assertEqual(m_nz["raw_rc"], 7)
            self.assertIn("boom", err_nz.read_text(encoding="utf-8"))

            # Tool-missing test
            meta_tm = Path(td) / "tm.meta.json"
            p_tm = subprocess.run(
                [sys.executable, str(rb), "5", str(Path(td) / "tm.out"), str(Path(td) / "tm.err"), str(meta_tm),
                 "--", "nonexistent-binary-ci01-test-xyz"],
                capture_output=True, text=True, timeout=10,
            )
            self.assertEqual(p_tm.returncode, 127)
            m_tm = json.loads(meta_tm.read_text(encoding="utf-8"))
            self.assertTrue(m_tm["tool_missing"])

    def test_17_xarch_helper_elf_symbols_and_jumptable_checks(self) -> None:
        import struct

        script_text = SCRIPT_PATH.read_text(encoding="utf-8")
        m = re.search(r"cat > \"\$WORKDIR/xarch_helper\.py\" <<'PY'\n(.*?)\nPY\b", script_text, flags=re.S)
        self.assertIsNotNone(m, "xarch_helper.py heredoc missing")
        with tempfile.TemporaryDirectory() as td:
            tdir = Path(td)
            helper = tdir / "xarch_helper.py"
            helper.write_text(m.group(1), encoding="utf-8")

            def make_elf(path: Path, ei_class: int, ei_data: int, e_machine: int) -> None:
                hdr = bytearray(64)
                hdr[0:4] = b"\x7fELF"
                hdr[4] = ei_class
                hdr[5] = ei_data
                hdr[6] = 1
                endian = "<" if ei_data == 1 else ">"
                struct.pack_into(endian + "HH", hdr, 16, 2, e_machine)
                path.write_bytes(bytes(hdr))

            # s390x big-endian valid vs wrong little-endian
            s390_elf = tdir / "s390x.elf"
            make_elf(s390_elf, 2, 2, 22)
            det_ok = tdir / "s390x_det_ok.json"
            det_ok.write_text(json.dumps({
                "ok": True, "format": "elf", "arch": "s390x", "bits": 64, "byte_order": "big",
                "elf_header": {"class": "ELFCLASS64", "data": "ELFDATA2MSB", "machine": "EM_S390"},
            }), encoding="utf-8")
            out_ok = tdir / "elf_ok.json"
            r1 = subprocess.run([sys.executable, str(helper), "verify-elf", "s390x", str(s390_elf), str(det_ok), str(out_ok)])
            self.assertEqual(r1.returncode, 0)

            det_bad = tdir / "s390x_det_bad.json"
            det_bad.write_text(json.dumps({
                "ok": True, "format": "elf", "arch": "s390x", "bits": 64, "byte_order": "little",
                "elf_header": {"class": "ELFCLASS64", "data": "ELFDATA2LSB", "machine": "EM_S390"},
            }), encoding="utf-8")
            out_bad = tdir / "elf_bad.json"
            r2 = subprocess.run([sys.executable, str(helper), "verify-elf", "s390x", str(s390_elf), str(det_bad), str(out_bad)])
            self.assertEqual(r2.returncode, 1)

            # Unique symbols vs duplicate symbol
            fn_ok = tdir / "fns_ok.json"
            fn_ok.write_text(json.dumps({
                "ok": True,
                "functions": [
                    {"name": "kernel_crc32", "address": 0x401000, "size": 0x80},
                    {"name": "kernel_adler32", "address": 0x401100, "size": 0x80},
                    {"name": "kernel_switch32", "address": 0x401200, "size": 0x200},
                    {"name": "kernel_chacha_mix", "address": 0x401500, "size": 0x80},
                ],
            }), encoding="utf-8")
            r_sym_ok = subprocess.run([
                sys.executable, str(helper), "verify-symbols", str(fn_ok), str(tdir / "sym_ok.json"),
                "kernel_crc32", "kernel_adler32", "kernel_switch32", "kernel_chacha_mix",
            ])
            self.assertEqual(r_sym_ok.returncode, 0)

            fn_dup = tdir / "fns_dup.json"
            fn_dup.write_text(json.dumps({
                "ok": True,
                "functions": [
                    {"name": "kernel_crc32", "address": 0x401000, "size": 0x80},
                    {"name": "kernel_crc32", "address": 0x401080, "size": 0x80},
                    {"name": "kernel_adler32", "address": 0x401100, "size": 0x80},
                    {"name": "kernel_switch32", "address": 0x401200, "size": 0x200},
                    {"name": "kernel_chacha_mix", "address": 0x401500, "size": 0x80},
                ],
            }), encoding="utf-8")
            r_sym_dup = subprocess.run([
                sys.executable, str(helper), "verify-symbols", str(fn_dup), str(tdir / "sym_dup.json"),
                "kernel_crc32", "kernel_adler32", "kernel_switch32", "kernel_chacha_mix",
            ])
            self.assertEqual(r_sym_dup.returncode, 1)

            # With-jumptable valid vs missing JT vs without-jumptable false positive
            dis_jt = tdir / "dis_jt.json"
            dis_jt.write_text(json.dumps({
                "ok": True,
                "instructions": [
                    {"address": 0x401200, "text": "cmp edi, 0x1f"},
                    {"address": 0x401203, "text": "ja 0x401380"},
                    {"address": 0x401209, "text": "jmp qword ptr [rax*8 + 0x404000]"},
                    {"address": 0x401380, "text": "xor eax, eax"},
                    {"address": 0x401382, "text": "ret"},
                ],
                "jump_tables": [
                    {"site": 0x401209, "table_address": 0x404000, "entry_size": 8, "count": 2,
                     "targets": [0x401220, 0x401250], "resolved": True}
                ],
            }), encoding="utf-8")
            r_jt_ok = subprocess.run([
                sys.executable, str(helper), "verify-jt", "amd64", str(dis_jt),
                "kernel_switch32", str(0x401200), str(0x200), "0", "1", str(tdir / "jt_ok.json"),
            ])
            self.assertEqual(r_jt_ok.returncode, 0)

            # Without-jumptable fixture with false-positive jump table -> MUST FAIL
            dis_nojt_fp = tdir / "dis_nojt_fp.json"
            dis_nojt_fp.write_text(json.dumps({
                "ok": True,
                "instructions": [
                    {"address": 0x401200, "text": "cmp edi, 0x10"},
                    {"address": 0x401203, "text": "ja 0x401380"},
                    {"address": 0x401382, "text": "ret"},
                ],
                "jump_tables": [
                    {"site": 0x401203, "table_address": 0x404000, "entry_size": 8, "count": 1,
                     "targets": [0x401220], "resolved": True}
                ],
            }), encoding="utf-8")
            r_nojt_fp = subprocess.run([
                sys.executable, str(helper), "verify-jt", "amd64", str(dis_nojt_fp),
                "kernel_switch32_no_jt", str(0x401200), str(0x200), "1", "1", str(tdir / "nojt_fp.json"),
            ])
            self.assertEqual(r_nojt_fp.returncode, 1)

            # Without-jumptable fixture clean -> PASSES
            dis_nojt_ok = tdir / "dis_nojt_ok.json"
            dis_nojt_ok.write_text(json.dumps({
                "ok": True,
                "instructions": [
                    {"address": 0x401200, "text": "cmp edi, 0x10"},
                    {"address": 0x401203, "text": "ja 0x401380"},
                    {"address": 0x401382, "text": "ret"},
                ],
                "jump_tables": [],
            }), encoding="utf-8")
            r_nojt_ok = subprocess.run([
                sys.executable, str(helper), "verify-jt", "amd64", str(dis_nojt_ok),
                "kernel_switch32_no_jt", str(0x401200), str(0x200), "1", "1", str(tdir / "nojt_ok.json"),
            ])
            self.assertEqual(r_nojt_ok.returncode, 0)


if __name__ == "__main__":
    unittest.main(verbosity=2)
