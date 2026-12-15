#!/usr/bin/env python3
"""Cross-architecture differential regression comparator and CI gate.

Standard library only (Python 3.8+).
Primary input: structured per-architecture result.json files emitted by
scripts/cross-arch-diff.sh.
Legacy migration inputs: 6-column CSV (--candidate) and 8-job GHA JSON (--jobs --run).

Complexity:
  - Indexing candidate results: O(input_bytes)
  - Sorted comparison/printing: O(n log n) over n = 32 (arch, function) keys
"""
from __future__ import annotations

import argparse
from collections import Counter
import csv
from datetime import date, datetime, timezone
import hashlib
import io
import json
from pathlib import Path
import re
import sys
import tempfile
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[1]
DEFAULT_BASELINE = REPO_ROOT / "testdata" / "crossarch" / "baseline.json"
LEGACY_HEADER = ["architecture", "function", "status", "detail", "job", "url"]
GITHUB_RUN_PREFIX = "https://github.com/yaklang/reify/actions/runs/"
VALID_CATEGORIES = frozenset(
    {
        "match",
        "diff",
        "compile_err",
        "timeout",
        "signal",
        "non_zero",
        "empty_output",
        "source_err",
        "tool_missing",
    }
)
FORBIDDEN_LEGACY_STATUSES = frozenset({"PASS", "PARTIAL", "SKIP", "NOTE", "OK"})
HEX32_RE = re.compile(r"^0x[0-9a-f]{8}$")
ISO_DATE_RE = re.compile(r"^\d{4}-\d{2}-\d{2}$")
XID_RE = re.compile(r"^X\d{2}$")
TEMP_DIR_RE = re.compile(r"/tmp/reify-xarch-diff\.[A-Za-z0-9]+/")


class InvalidEvidenceError(ValueError):
    """Raised when candidate evidence or baseline schema is malformed/incomplete (exit 2)."""


def require(cond: Any, why: str) -> None:
    if not cond:
        raise InvalidEvidenceError(why)


def normalize_fingerprint(detail: str) -> str:
    """Normalize only the random mktemp directory suffix, preserving all other diagnostics."""
    return TEMP_DIR_RE.sub("/tmp/RUN/", detail)


def parse_iso_date(value: str, label: str) -> date:
    require(isinstance(value, str) and bool(ISO_DATE_RE.fullmatch(value)), f"invalid ISO date for {label}: {value!r}")
    try:
        return date.fromisoformat(value)
    except ValueError as exc:
        raise InvalidEvidenceError(f"invalid ISO date for {label}: {value!r}") from exc


def load_baseline(path: Path, verify_snapshot_hash: bool = True) -> dict[str, Any]:
    raw = json.loads(path.read_text(encoding="utf-8"))
    require(isinstance(raw, dict) and raw.get("schema_version") == 1, "baseline schema_version must be 1")

    arches = raw.get("arches")
    functions = raw.get("functions")
    require(isinstance(arches, dict) and len(arches) == 8, "baseline must define exactly 8 arches")
    require(isinstance(functions, dict) and len(functions) == 4, "baseline must define exactly 4 functions")

    for a, spec in arches.items():
        require(isinstance(spec, dict), f"bad arch spec {a}")
        for f in ("bits", "byte_order", "elf_class", "elf_data", "elf_machine", "detect_aliases"):
            require(f in spec and spec[f], f"arch {a} missing {f}")
        require(spec["bits"] in (32, 64), f"arch {a} invalid bits")
        require(spec["byte_order"] in ("little", "big"), f"arch {a} invalid byte_order")
        require(isinstance(spec["detect_aliases"], list), f"arch {a} detect_aliases must be list")

    for fn, exp in functions.items():
        require(isinstance(exp, str) and bool(HEX32_RE.fullmatch(exp)), f"bad expected hex for {fn}: {exp!r}")

    expected_keys = {(a, fn) for a in arches for fn in functions}

    frozen_map: dict[tuple[str, str], dict[str, Any]] = {}
    for item in raw.get("frozen_matches") or []:
        key = (item["arch"], item["function"])
        require(key in expected_keys and key not in frozen_map, f"invalid/duplicate frozen_matches key {key}")
        require(item.get("expected") == functions[key[1]], f"frozen_matches expected mismatch {key}")
        frozen_map[key] = item

    known_map: dict[tuple[str, str], dict[str, Any]] = {}
    seen_ids: set[str] = set()
    for item in raw.get("known_failures") or []:
        key = (item["arch"], item["function"])
        require(key in expected_keys and key not in known_map, f"invalid/duplicate known_failures key {key}")
        require(key not in frozen_map, f"key {key} appears in both frozen_matches and known_failures")
        xid = item.get("id")
        require(isinstance(xid, str) and bool(XID_RE.fullmatch(xid)) and xid not in seen_ids, f"invalid/duplicate id {xid!r}")
        seen_ids.add(xid)
        require(item.get("category") in VALID_CATEGORIES and item.get("category") != "match", f"invalid known category {key}")
        require(isinstance(item.get("stage"), str) and bool(item["stage"]), f"missing stage {key}")
        require(isinstance(item.get("fingerprint"), str) and bool(item["fingerprint"]), f"missing fingerprint {key}")
        require(isinstance(item.get("owner"), str) and bool(item["owner"].strip()), f"missing owner {key}")
        require(isinstance(item.get("ticket"), str) and bool(item["ticket"].strip()), f"missing ticket {key}")
        require(isinstance(item.get("evidence_url"), str) and bool(item["evidence_url"].strip()), f"missing evidence_url {key}")
        parse_iso_date(item.get("review_date"), f"{xid}.review_date")
        known_map[key] = item

    require(set(frozen_map.keys()) | set(known_map.keys()) == expected_keys, "frozen_matches + known_failures must cover all 32 keys")

    if verify_snapshot_hash:
        snap = raw.get("snapshot") or {}
        csv_name = snap.get("csv_file")
        csv_sha = snap.get("csv_sha256")
        if csv_name and csv_sha:
            csv_path = path.parent / csv_name
            if csv_path.is_file():
                normalized = csv_path.read_text(encoding="utf-8")
                actual = hashlib.sha256(normalized.encode("utf-8")).hexdigest()
                require(actual == csv_sha, f"historical snapshot SHA-256 mismatch: {actual} != {csv_sha}")

    return {
        "raw": raw,
        "arches": arches,
        "functions": functions,
        "keys": expected_keys,
        "frozen_matches": frozen_map,
        "known_failures": known_map,
    }


def check_baseline_policy(protected_path: Path, candidate_path: Path) -> list[str]:
    """Enforce monotonic tightening: same-PR relaxation of baseline.json is forbidden."""
    prot = load_baseline(protected_path, verify_snapshot_hash=False)
    cand = load_baseline(candidate_path, verify_snapshot_hash=False)
    violations: list[str] = []

    if prot["arches"] != cand["arches"]:
        violations.append("arch specification table modified in PR")
    if prot["functions"] != cand["functions"]:
        violations.append("expected oracle function values modified in PR")

    for key in sorted(prot["frozen_matches"]):
        if key not in cand["frozen_matches"]:
            violations.append(f"frozen match {key} was relaxed/removed from frozen_matches")

    for key, cand_kf in sorted(cand["known_failures"].items()):
        if key not in prot["known_failures"]:
            violations.append(f"new known_failure exemption added for {key} ({cand_kf['id']})")
            continue
        prot_kf = prot["known_failures"][key]
        for field in ("id", "category", "stage", "fingerprint", "got", "raw_rc", "allow_known_jt_missing"):
            if cand_kf.get(field) != prot_kf.get(field):
                violations.append(
                    f"known_failure {key} ({prot_kf['id']}) modified protected field {field}: "
                    f"{prot_kf.get(field)!r} -> {cand_kf.get(field)!r}"
                )
        if parse_iso_date(cand_kf["review_date"], "cand") > parse_iso_date(prot_kf["review_date"], "prot"):
            violations.append(
                f"known_failure {key} ({prot_kf['id']}) extended review_date from "
                f"{prot_kf['review_date']} to {cand_kf['review_date']}"
            )
    return violations


def parse_legacy_csv(data: str, baseline: dict[str, Any], expected_run_id: str | None = None) -> dict[str, Any]:
    """Parse and strictly validate legacy 6-column CSV evidence (O(bytes) single pass)."""
    rows = csv.reader(io.StringIO(data, newline=""), strict=True)
    require(next(rows, []) == LEGACY_HEADER, "wrong CSV header")
    arches = baseline["arches"]
    functions = baseline["functions"]
    keys = baseline["keys"]

    records: dict[tuple[str, str], dict[str, Any]] = {}
    urls_by_arch: dict[str, str] = {}
    runs: set[str] = set()

    for row in rows:
        require(len(row) == 6, "malformed CSV row")
        arch, fn, status, detail, job, url = row
        key = (arch, fn)
        require(key in keys, f"unknown key {key}")
        require(key not in records, f"duplicate key {key}")
        m_url = re.fullmatch(re.escape(GITHUB_RUN_PREFIX) + r"([1-9]\d*)/job/([1-9]\d*)", url)
        require(m_url and job == "success", f"invalid job conclusion or URL for {key}")
        runs.add(m_url.group(1))
        require(urls_by_arch.setdefault(arch, url) == url, f"mixed job URLs for {arch}")
        require(status not in FORBIDDEN_LEGACY_STATUSES, f"fabricated/forbidden status {status!r} for {key}")
        require(status == detail.partition(":")[0], f"status/detail disagree for {key}")

        expected_val = functions[fn]
        got_val = ""
        raw_rc: int | None = 0
        sig_num: int | None = None
        rc_139 = False
        timed_out = False

        if status == "MATCH":
            require(detail == "MATCH:" + expected_val, f"wrong MATCH value for {key}: {detail}")
            category = "match"
            stage = "diff_compare"
            got_val = expected_val
        elif status == "DIFF":
            m_diff = re.fullmatch(r"DIFF:oracle=(0x[0-9a-f]{8}) got=(0x[0-9a-f]{8})", detail)
            require(m_diff and m_diff.group(1) == expected_val and m_diff.group(2) != expected_val, f"bad DIFF for {key}: {detail}")
            category = "diff"
            stage = "diff_compare"
            got_val = m_diff.group(2)
        elif status == "COMPILE_ERR":
            require(bool(re.fullmatch(r"COMPILE_ERR:[^\n\r]+", detail)), f"bad COMPILE_ERR for {key}")
            category = "compile_err"
            stage = "host_compile"
            raw_rc = 1
        else:
            m_run = re.fullmatch(r"RUN_ERR\(rc=([1-9][0-9]*)\):[^\n\r]+", detail)
            require(bool(m_run), f"unknown or incomplete status {status!r} for {key}")
            raw_rc = int(m_run.group(1))
            if raw_rc > 128:
                category = "signal"
                sig_num = raw_rc - 128
                rc_139 = (raw_rc == 139)
            else:
                category = "non_zero"
            stage = "host_run"

        records[key] = {
            "arch": arch,
            "function": fn,
            "category": category,
            "stage": stage,
            "expected": expected_val,
            "got": got_val,
            "raw_rc": raw_rc,
            "signal": sig_num,
            "rc_139_recorded": rc_139,
            "timed_out": timed_out,
            "partial": False,
            "detail": detail,
            "legacy_status": status,
            "evidence_url": url,
            "source_mode": "legacy_csv",
        }

    missing_keys = sorted(keys - records.keys())
    require(not missing_keys, f"missing keys: {missing_keys}")
    require(len(runs) == 1, f"mixed run IDs across rows: {sorted(runs)}")
    run_id = next(iter(runs))
    if expected_run_id is not None:
        require(run_id == expected_run_id, f"run_id {run_id!r} != expected {expected_run_id!r}")
    require(len(set(urls_by_arch.values())) == len(arches), "reused job URL across architectures")

    return {
        "mode": "legacy_csv",
        "run_id": run_id,
        "records": records,
        "structural_errors": [],
        "jt_known_missing_keys": set(),
    }


def convert_legacy_jobs_json_to_csv(jobs: Any, run_id: str, baseline: dict[str, Any]) -> str:
    """Convert historical 8-job GitHub Actions JSON array into validated 6-column CSV."""
    require(isinstance(run_id, str) and bool(re.fullmatch(r"[1-9]\d*", run_id)), f"invalid numeric run_id: {run_id!r}")
    arches = baseline["arches"]
    require(isinstance(jobs, list) and len(jobs) == len(arches), f"need exactly {len(arches)} jobs")

    out = io.StringIO(newline="")
    writer = csv.writer(out)
    writer.writerow(LEGACY_HEADER)
    seen_arches: set[str] = set()
    for job in jobs:
        require(isinstance(job, dict), "job entry must be object")
        m_job = re.fullmatch(r"qemu-user differential regression \((\w+)\)", str(job.get("job") or ""))
        require(m_job and m_job.group(1) in arches, f"unknown job name: {job.get('job')!r}")
        arch = m_job.group(1)
        require(arch not in seen_arches, f"duplicate job for arch {arch}")
        seen_arches.add(arch)
        lines = job.get("lines")
        require(isinstance(lines, list) and len(lines) == 5, f"bad log length for {arch}")
        match_count = 0
        for line in lines[:4]:
            m_line = re.fullmatch(r"\s*\[(MATCH|NOTE)\]\s+(\w+)/(kernel_\w+) \((.*)\)", str(line))
            require(m_line and m_line.group(2) == arch, f"unexpected kernel log line for {arch}: {line!r}")
            status = m_line.group(4).partition(":")[0]
            require((m_line.group(1) == "MATCH") == (status == "MATCH"), f"mismatched tag/status for {arch}")
            match_count += int(status == "MATCH")
            writer.writerow(
                [
                    arch,
                    m_line.group(3),
                    status,
                    m_line.group(4),
                    job.get("conclusion"),
                    f"{GITHUB_RUN_PREFIX}{run_id}/job/{job.get('id')}",
                ]
            )
        detected = {"mips64el": "mips64", "ppc64le": "ppc64"}.get(arch, arch)
        summary = f"[PASS] {arch} (detected={detected}): funcs=4/4 source=4/4 diff={match_count}/4 jump_tables(switch32)="
        require(bool(re.fullmatch(re.escape(summary) + r"[0-9]+", str(lines[4]))), f"bad summary line for {arch}: {lines[4]!r}")
    return out.getvalue()


def _validate_elf_and_detect(arch: str, spec: dict[str, Any], elf_obj: Any) -> None:
    require(isinstance(elf_obj, dict), f"{arch}: missing elf metadata")
    require(elf_obj.get("arch_verified") is True, f"{arch}: elf.arch_verified is not true: {elf_obj.get('verification_errors')}")

    file_hdr = elf_obj.get("header_parsed_from_file")
    require(isinstance(file_hdr, dict) and file_hdr.get("valid") is True, f"{arch}: invalid raw ELF header")
    for field in ("bits", "byte_order", "elf_class", "elf_data", "elf_machine"):
        require(
            file_hdr.get(field) == spec[field],
            f"{arch}: ELF file {field}={file_hdr.get(field)!r} != expected {spec[field]!r}",
        )

    det = elf_obj.get("reify_detect")
    require(isinstance(det, dict) and det.get("ok") is True, f"{arch}: reify_detect missing or ok!=true")
    require(
        det.get("arch") in spec["detect_aliases"],
        f"{arch}: reify_detect arch={det.get('arch')!r} not in canonical aliases {spec['detect_aliases']}",
    )
    for field in ("bits", "byte_order", "elf_class", "elf_data", "elf_machine"):
        require(
            det.get(field) == spec[field],
            f"{arch}: reify_detect {field}={det.get(field)!r} != expected {spec[field]!r}",
        )


def _validate_symbols(arch: str, functions: dict[str, str], sym_obj: Any) -> None:
    require(isinstance(sym_obj, dict), f"{arch}: missing symbols metadata")
    require(sym_obj.get("unique_verified") is True, f"{arch}: symbols.unique_verified is not true: {sym_obj.get('errors')}")
    resolved = sym_obj.get("resolved")
    require(isinstance(resolved, dict), f"{arch}: symbols.resolved must be object")
    seen_addrs: dict[int, str] = {}
    for fn in functions:
        rec = resolved.get(fn)
        require(isinstance(rec, dict), f"{arch}: missing symbol entry for {fn}")
        require(rec.get("count") == 1, f"{arch}: symbol {fn} count={rec.get('count')} != 1 (non-unique)")
        addr = rec.get("address")
        require(isinstance(addr, int) and addr > 0, f"{arch}: symbol {fn} invalid address={addr!r}")
        require(addr not in seen_addrs, f"{arch}: symbol {fn} duplicates address 0x{addr:x} of {seen_addrs.get(addr)}")
        seen_addrs[addr] = fn


def _validate_jump_tables(
    arch: str,
    jt_obj: Any,
    baseline: dict[str, Any],
    structural_errors: list[str],
    jt_known_missing_keys: set[tuple[str, str]],
) -> None:
    require(isinstance(jt_obj, dict), f"{arch}: missing jump_tables metadata")
    without_jt = jt_obj.get("without_jumptable_fixture")
    require(isinstance(without_jt, dict), f"{arch}: missing without_jumptable_fixture")
    if (
        without_jt.get("verified") is not True
        or without_jt.get("has_indirect_jump_in_disasm") is not False
        or without_jt.get("jump_table_count") != 0
        or without_jt.get("oracle_matches_with_jt") is not True
    ):
        structural_errors.append(
            f"{arch}: without_jumptable_fixture failed verification: "
            f"verified={without_jt.get('verified')}, count={without_jt.get('jump_table_count')}, "
            f"indirect={without_jt.get('has_indirect_jump_in_disasm')}, errors={without_jt.get('errors')}"
        )

    with_jt = jt_obj.get("with_jumptable_fixture")
    require(isinstance(with_jt, dict), f"{arch}: missing with_jumptable_fixture")
    jt_count = int(with_jt.get("jump_table_count") or 0)
    jt_required = bool(with_jt.get("jump_table_required"))

    if jt_count > 0:
        if (
            int(with_jt.get("resolved_count") or 0) < 1
            or with_jt.get("targets_valid") is not True
            or int(with_jt.get("targets_unique_count") or 0) < 1
            or with_jt.get("default_branch_present") is not True
        ):
            structural_errors.append(
                f"{arch}: with_jumptable_fixture recovered table(s) failed target/default validation: {with_jt.get('errors')}"
            )
    elif jt_required:
        key = (arch, "kernel_switch32")
        kf = baseline["known_failures"].get(key)
        if kf and kf.get("allow_known_jt_missing") is True:
            jt_known_missing_keys.add(key)
        else:
            structural_errors.append(
                f"{arch}: with_jumptable_fixture requires jump table (indirect branch present) but jump_table_count=0"
            )
    elif with_jt.get("verified") is not True:
        structural_errors.append(
            f"{arch}: with_jumptable_fixture failed verification: {with_jt.get('errors')}"
        )


def parse_structured_results(
    paths: list[Path],
    baseline: dict[str, Any],
    expected_run_id: str | None = None,
    matrix_outcome: str | None = None,
) -> dict[str, Any]:
    """Load and strictly validate structured per-architecture result.json files (O(bytes))."""
    arches = baseline["arches"]
    functions = baseline["functions"]
    keys = baseline["keys"]

    structural_errors: list[str] = []
    if matrix_outcome is not None and matrix_outcome != "success":
        structural_errors.append(f"matrix job outcome is {matrix_outcome!r} (expected 'success')")

    seen_arches: set[str] = set()
    records: dict[tuple[str, str], dict[str, Any]] = {}
    runs: set[str] = set()
    job_tokens: dict[str, str] = {}
    jt_known_missing_keys: set[tuple[str, str]] = set()

    for path in paths:
        doc = json.loads(path.read_text(encoding="utf-8"))
        require(isinstance(doc, dict) and doc.get("schema_version") == 1, f"{path}: schema_version must be 1")
        arch = doc.get("arch")
        require(isinstance(arch, str) and arch in arches, f"{path}: unknown arch {arch!r}")
        require(arch not in seen_arches, f"duplicate result file for arch {arch}")
        seen_arches.add(arch)

        run_id = str(doc.get("run_id") or "")
        require(bool(run_id), f"{arch}: missing run_id")
        runs.add(run_id)

        job_conclusion = str(doc.get("job_conclusion") or "")
        if job_conclusion in ("cancelled", "timed_out"):
            structural_errors.append(f"{arch}: job_conclusion={job_conclusion!r}")

        job_url = str(doc.get("job_url") or "")
        job_id = str(doc.get("job_id") or "")
        token = job_url or job_id
        if token:
            require(token not in job_tokens.values(), f"{arch}: reused job identifier {token!r}")
            job_tokens[arch] = token

        # Reject legacy PASS masquerading in summary when not all 4 matched.
        summary = doc.get("summary") or {}
        if summary.get("status") == "PASS":
            raise InvalidEvidenceError(f"{arch}: fabricated legacy summary status 'PASS' is forbidden")

        _validate_elf_and_detect(arch, arches[arch], doc.get("elf"))
        _validate_symbols(arch, functions, doc.get("symbols"))
        _validate_jump_tables(arch, doc.get("jump_tables"), baseline, structural_errors, jt_known_missing_keys)

        oracle = doc.get("oracle")
        require(isinstance(oracle, dict), f"{arch}: missing oracle metadata")
        if oracle.get("status") != "ok" or oracle.get("raw_rc") != 0:
            structural_errors.append(f"{arch}: oracle failed status={oracle.get('status')!r} rc={oracle.get('raw_rc')!r}")
        else:
            ovals = oracle.get("values") or {}
            for fn, exp in functions.items():
                require(ovals.get(fn) == exp, f"{arch}: oracle {fn}={ovals.get(fn)!r} != expected {exp!r}")
            def_vals = oracle.get("default_branch_values") or {}
            for dk, dv in def_vals.items():
                require(dv == "0x00000000", f"{arch}: oracle default branch {dk}={dv!r} != 0x00000000")

        kernels = doc.get("kernels")
        require(isinstance(kernels, list), f"{arch}: kernels must be a list")
        for k in kernels:
            require(isinstance(k, dict), f"{arch}: kernel entry must be object")
            k_arch = k.get("arch")
            fn = k.get("function")
            require(k_arch == arch, f"{arch}: kernel arch {k_arch!r} disagrees with file arch {arch!r}")
            key = (arch, fn)
            require(key in keys, f"unknown kernel key {key}")
            require(key not in records, f"duplicate kernel key {key}")

            cat = k.get("category")
            require(isinstance(cat, str) and cat in VALID_CATEGORIES, f"{key}: invalid/fabricated category {cat!r}")
            legacy_st = str(k.get("legacy_status") or "")
            require(legacy_st not in FORBIDDEN_LEGACY_STATUSES, f"{key}: forbidden legacy_status {legacy_st!r}")

            partial = bool(k.get("partial"))
            if partial and cat == "match":
                raise InvalidEvidenceError(f"{key}: partial=true cannot be classified as match")

            expected_val = functions[fn]
            got_val = str(k.get("got") or "")
            detail = str(k.get("detail") or "")
            raw_rc = k.get("raw_rc")
            timed_out = bool(k.get("timed_out"))

            if cat == "match":
                require(k.get("expected") == expected_val, f"{key}: match expected mismatch")
                require(got_val == expected_val, f"{key}: match got={got_val!r} != {expected_val!r}")
                require(detail == f"MATCH:{expected_val}", f"{key}: bad match detail {detail!r}")
                require(raw_rc == 0 and not timed_out, f"{key}: match must have raw_rc=0 and timed_out=false")
            elif cat == "diff":
                require(k.get("expected") == expected_val, f"{key}: diff expected mismatch")
                require(bool(HEX32_RE.fullmatch(got_val)) and got_val != expected_val, f"{key}: invalid diff got={got_val!r}")
                require(detail == f"DIFF:oracle={expected_val} got={got_val}", f"{key}: bad diff detail {detail!r}")
            elif cat == "signal":
                require(isinstance(raw_rc, int) and raw_rc > 128, f"{key}: signal category requires raw_rc > 128, got {raw_rc!r}")
                if raw_rc == 139:
                    require(k.get("rc_139_recorded") is True, f"{key}: raw_rc=139 must set rc_139_recorded=true")
            elif cat == "timeout":
                require(timed_out or raw_rc == 124, f"{key}: timeout category requires timed_out=true or raw_rc=124")
            elif cat == "compile_err":
                require(bool(detail), f"{key}: compile_err requires non-empty detail")

            records[key] = {
                "arch": arch,
                "function": fn,
                "category": cat,
                "stage": str(k.get("stage") or ""),
                "expected": expected_val,
                "got": got_val,
                "raw_rc": raw_rc,
                "signal": k.get("signal"),
                "rc_139_recorded": bool(k.get("rc_139_recorded")),
                "timed_out": timed_out,
                "partial": partial,
                "detail": detail,
                "legacy_status": legacy_st,
                "evidence_url": job_url or str(path),
                "source_mode": "structured_json",
            }

    missing_arches = sorted(set(arches.keys()) - seen_arches)
    require(not missing_arches, f"missing architectures (possible matrix cancellation): {missing_arches}")
    missing_keys = sorted(keys - records.keys())
    require(not missing_keys, f"missing (arch, function) keys: {missing_keys}")
    require(len(runs) == 1, f"mixed run IDs across architectures: {sorted(runs)}")
    run_id = next(iter(runs))
    if expected_run_id is not None:
        require(run_id == expected_run_id, f"run_id {run_id!r} != expected {expected_run_id!r}")

    return {
        "mode": "structured_json",
        "run_id": run_id,
        "records": records,
        "structural_errors": structural_errors,
        "jt_known_missing_keys": jt_known_missing_keys,
    }


def _known_failure_matches(kf: dict[str, Any], rec: dict[str, Any]) -> bool:
    if rec["category"] != kf["category"]:
        return False
    if rec["stage"] and kf["stage"] and rec["stage"] != kf["stage"]:
        return False
    if kf["category"] == "diff":
        return (
            rec["got"] == kf["got"]
            and normalize_fingerprint(rec["detail"]) == kf["fingerprint"]
        )
    if kf["category"] == "signal":
        if rec["raw_rc"] != kf["raw_rc"]:
            return False
        if kf["raw_rc"] == 139 and not rec["rc_139_recorded"]:
            return False
        norm_det = normalize_fingerprint(rec["detail"])
        if norm_det == kf["fingerprint"]:
            return True
        # Structured run_bounded.py emits canonical SIGSEGV text instead of GNU timeout text.
        if (
            rec["source_mode"] == "structured_json"
            and kf["raw_rc"] == 139
            and norm_det == "RUN_ERR(rc=139):terminated by signal SIGSEGV"
        ):
            return True
        return False
    if kf["category"] == "compile_err":
        return normalize_fingerprint(rec["detail"]) == kf["fingerprint"]
    return False


def evaluate(
    baseline: dict[str, Any],
    parsed: dict[str, Any],
    allow_known: bool = False,
    as_of: date | None = None,
) -> dict[str, Any]:
    """Compare all 32 keys against frozen baseline. O(n log n) sorted output."""
    today = as_of or datetime.now(timezone.utc).date()
    records = parsed["records"]
    frozen = baseline["frozen_matches"]
    known = baseline["known_failures"]
    structural_errors = list(parsed["structural_errors"])
    jt_known_missing = parsed["jt_known_missing_keys"]

    if not allow_known and jt_known_missing:
        for key in sorted(jt_known_missing):
            structural_errors.append(
                f"{key[0]}: with_jumptable_fixture missing required jump table (known under {known[key]['id']} only with --allow-known)"
            )

    items: list[dict[str, Any]] = []
    counts: Counter[str] = Counter()

    for key in sorted(baseline["keys"]):
        arch, fn = key
        rec = records[key]
        if key in frozen:
            ticket = "-"
            owner = "-"
            review_date = "-"
            if rec["category"] == "match":
                state = "RETAINED"
            else:
                state = "REGRESSION_OR_CHANGED"
        else:
            kf = known[key]
            ticket = kf["ticket"]
            owner = kf["owner"]
            review_date = kf["review_date"]
            expiry = parse_iso_date(review_date, f"{kf['id']}.review_date")
            if rec["category"] == "match":
                state = "NEW_MATCH"
            elif today > expiry:
                state = "EXPIRED_EXEMPTION"
            elif _known_failure_matches(kf, rec):
                state = "KNOWN_FAILURE"
            else:
                state = "REGRESSION_OR_CHANGED"

        counts[state] += 1
        items.append(
            {
                "arch": arch,
                "function": fn,
                "state": state,
                "category": rec["category"],
                "stage": rec["stage"],
                "ticket": ticket,
                "owner": owner,
                "review_date": review_date,
                "evidence_url": rec["evidence_url"],
                "raw_rc": rec["raw_rc"],
                "rc_139_recorded": rec["rc_139_recorded"],
                "detail": rec["detail"],
            }
        )

    match_total = counts["RETAINED"] + counts["NEW_MATCH"]
    unresolved_total = counts["KNOWN_FAILURE"]
    regressions = counts["REGRESSION_OR_CHANGED"]
    expired = counts["EXPIRED_EXEMPTION"]

    no_new_regression = (regressions == 0 and expired == 0 and len(structural_errors) == 0)
    all_semantic_pass = (no_new_regression and unresolved_total == 0 and match_total == len(baseline["keys"]))

    if not no_new_regression:
        exit_code = 1
    elif unresolved_total > 0:
        exit_code = 0 if allow_known else 1
    else:
        exit_code = 0

    return {
        "schema_version": 1,
        "mode": parsed["mode"],
        "run_id": parsed["run_id"],
        "as_of": today.isoformat(),
        "allow_known": allow_known,
        "channels": {
            "no_new_regression": no_new_regression,
            "all_semantic_pass": all_semantic_pass,
        },
        "counts": {
            "total": len(baseline["keys"]),
            "match": match_total,
            "retained": counts["RETAINED"],
            "new_match": counts["NEW_MATCH"],
            "known_failure": unresolved_total,
            "regression_or_changed": regressions,
            "expired_exemption": expired,
        },
        "structural_errors": structural_errors,
        "items": items,
        "exit_code": exit_code,
    }


def render_report(report: dict[str, Any]) -> str:
    lines: list[str] = []
    for err in report["structural_errors"]:
        lines.append(f"STRUCTURAL_ERROR {err}")
    for item in report["items"]:
        if item["state"] != "RETAINED":
            rc139 = " rc139=unclassified" if item["rc_139_recorded"] else ""
            lines.append(
                f"{item['state']} {item['arch']} {item['function']} "
                f"ticket={item['ticket']} stage={item['stage']} cat={item['category']}{rc139} "
                f"evidence={item['evidence_url']} detail={item['detail']}"
            )
    c = report["counts"]
    ch = report["channels"]
    lines.append(
        f"32 rows | MATCH {c['match']}/32 (retained={c['retained']}, new_match={c['new_match']}) | "
        f"UNRESOLVED {c['known_failure']} | REGRESSION_OR_CHANGED {c['regression_or_changed']} | "
        f"EXPIRED_EXEMPTION {c['expired_exemption']}"
    )
    lines.append(
        f"CHANNEL no_new_regression={'PASS' if ch['no_new_regression'] else 'FAIL'} | "
        f"CHANNEL all_semantic_pass={'PASS' if ch['all_semantic_pass'] else 'FAIL'}"
    )
    if c["regression_or_changed"] or c["expired_exemption"] or report["structural_errors"]:
        lines.append("BLOCKED | regression, drift, expired exemption, or structural violation")
    elif c["known_failure"]:
        if report["allow_known"]:
            lines.append("INCOMPLETE | unresolved failures | non-regression only")
        else:
            lines.append("INCOMPLETE | unresolved failures")
    else:
        lines.append("32/32 legacy vector matches only (see CI-02 for full ABI/multi-input verification)")
    return "\n".join(lines)


def discover_result_files(results_dir: Path) -> list[Path]:
    require(results_dir.is_dir(), f"results directory does not exist: {results_dir}")
    found = sorted(results_dir.rglob("result.json"))
    if not found:
        found = sorted(p for p in results_dir.glob("*.json") if p.is_file())
    return found


def build_synthetic_structured_run(
    baseline: dict[str, Any],
    run_id: str = "49478001407",
    all_match: bool = False,
) -> dict[str, dict[str, Any]]:
    """Build valid structured per-arch result dicts matching baseline (or all 32/32 match)."""
    arches = baseline["arches"]
    functions = baseline["functions"]
    known = baseline["known_failures"]
    out: dict[str, dict[str, Any]] = {}
    job_base = 152314220600

    for idx, (arch, spec) in enumerate(sorted(arches.items()), start=1):
        job_id = str(job_base + idx)
        job_url = f"{GITHUB_RUN_PREFIX}{run_id}/job/{job_id}"
        kernels = []
        match_cnt = 0
        for fn, exp in functions.items():
            key = (arch, fn)
            if all_match or key not in known:
                match_cnt += 1
                kernels.append(
                    {
                        "arch": arch,
                        "function": fn,
                        "category": "match",
                        "stage": "diff_compare",
                        "expected": exp,
                        "got": exp,
                        "raw_rc": 0,
                        "signal": None,
                        "signal_name": "",
                        "rc_139_recorded": False,
                        "timed_out": False,
                        "partial": False,
                        "stderr": "",
                        "detail": f"MATCH:{exp}",
                        "legacy_status": "MATCH",
                        "elapsed_ms": 12,
                    }
                )
            else:
                kf = known[key]
                cat = kf["category"]
                got = kf["got"] or ""
                raw_rc = kf["raw_rc"]
                sig = 11 if cat == "signal" and raw_rc == 139 else None
                detail = kf["fingerprint"]
                kernels.append(
                    {
                        "arch": arch,
                        "function": fn,
                        "category": cat,
                        "stage": kf["stage"],
                        "expected": exp,
                        "got": got,
                        "raw_rc": raw_rc,
                        "signal": sig,
                        "signal_name": "SIGSEGV" if sig == 11 else "",
                        "rc_139_recorded": (raw_rc == 139),
                        "timed_out": False,
                        "partial": False,
                        "stderr": "",
                        "detail": detail,
                        "legacy_status": kf["legacy_status"],
                        "elapsed_ms": 15,
                    }
                )

        kf_sw = known.get((arch, "kernel_switch32"))
        jt_missing = bool(not all_match and kf_sw and kf_sw.get("allow_known_jt_missing"))
        with_jt = {
            "function": "kernel_switch32",
            "has_indirect_jump_in_disasm": True,
            "jump_table_required": True,
            "jump_table_count": 0 if jt_missing else 1,
            "resolved_count": 0 if jt_missing else 1,
            "targets_unique_count": 0 if jt_missing else 32,
            "targets_valid": True,
            "default_branch_present": True,
            "verified": not jt_missing,
            "errors": [] if not jt_missing else ["known missing jump table"],
        }
        without_jt = {
            "function": "kernel_switch32_no_jt",
            "has_indirect_jump_in_disasm": False,
            "jump_table_required": False,
            "jump_table_count": 0,
            "resolved_count": 0,
            "targets_unique_count": 0,
            "targets_valid": True,
            "default_branch_present": True,
            "oracle_matches_with_jt": True,
            "verified": True,
            "errors": [],
        }
        out[arch] = {
            "schema_version": 1,
            "run_id": run_id,
            "job_id": job_id,
            "job_name": f"qemu-user differential collect ({arch})",
            "job_url": job_url,
            "job_conclusion": "success",
            "arch": arch,
            "git_commit": "0000000000000000000000000000000000000000",
            "go_version": "go1.25.0",
            "yaklang_version": "v0.0.0-test",
            "elf": {
                "path": f"kernels_{arch}.elf",
                "size": 16384,
                "sha256": "0" * 64,
                "header_parsed_from_file": {
                    "valid": True,
                    "bits": spec["bits"],
                    "byte_order": spec["byte_order"],
                    "elf_class": spec["elf_class"],
                    "elf_data": spec["elf_data"],
                    "elf_machine": spec["elf_machine"],
                },
                "reify_detect": {
                    "ok": True,
                    "arch": spec["detect_aliases"][0],
                    "bits": spec["bits"],
                    "byte_order": spec["byte_order"],
                    "elf_class": spec["elf_class"],
                    "elf_data": spec["elf_data"],
                    "elf_machine": spec["elf_machine"],
                    "format": "elf",
                },
                "arch_verified": True,
                "verification_errors": [],
            },
            "symbols": {
                "unique_verified": True,
                "resolved": {
                    "kernel_crc32": {"count": 1, "address": 0x401000, "size": 0x100, "source": "symbol"},
                    "kernel_adler32": {"count": 1, "address": 0x401200, "size": 0x100, "source": "symbol"},
                    "kernel_switch32": {"count": 1, "address": 0x401400, "size": 0x400, "source": "symbol"},
                    "kernel_chacha_mix": {"count": 1, "address": 0x401900, "size": 0x100, "source": "symbol"},
                },
                "errors": [],
            },
            "jump_tables": {
                "with_jumptable_fixture": with_jt,
                "without_jumptable_fixture": without_jt,
            },
            "oracle": {
                "status": "ok",
                "raw_rc": 0,
                "signal": None,
                "values": dict(functions),
                "default_branch_values": {
                    "default_op_32": "0x00000000",
                    "default_op_33": "0x00000000",
                    "default_op_ffffffff": "0x00000000",
                },
            },
            "kernels": kernels,
            "summary": {
                "total": 4,
                "match": match_cnt,
                "structural_ok": True,
                "all_match": match_cnt == 4 and not jt_missing,
                "status": "MATCH_ALL" if (match_cnt == 4 and not jt_missing) else "INCOMPLETE",
            },
        }
    return out


def selftest(baseline_path: Path) -> None:
    """Run built-in positive and adversarial negative tests across CSV, JSON, and structured modes."""
    baseline = load_baseline(baseline_path, verify_snapshot_hash=True)
    snap = baseline["raw"]["snapshot"]
    csv_path = baseline_path.parent / snap["csv_file"]
    json_path = baseline_path.parent / snap["json_file"]
    csv_raw = csv_path.read_text(encoding="utf-8")
    jobs_raw = json.loads(json_path.read_text(encoding="utf-8"))

    # 1. Historical JSON -> CSV parity & historical replay modes.
    converted_csv = convert_legacy_jobs_json_to_csv(jobs_raw, snap["run_id"], baseline)
    parsed_csv = parse_legacy_csv(csv_raw, baseline)
    parsed_json = parse_legacy_csv(converted_csv, baseline)
    require(
        {k: v["detail"] for k, v in parsed_csv["records"].items()}
        == {k: v["detail"] for k, v in parsed_json["records"].items()},
        "historical JSON and CSV disagree",
    )

    rep_strict = evaluate(baseline, parsed_csv, allow_known=False, as_of=date(2026, 12, 15))
    require(rep_strict["exit_code"] == 1 and rep_strict["counts"]["retained"] == 12 and rep_strict["counts"]["known_failure"] == 20, "strict historical replay mismatch")
    require(not rep_strict["channels"]["all_semantic_pass"] and rep_strict["channels"]["no_new_regression"], "channel split wrong")

    rep_allow = evaluate(baseline, parsed_csv, allow_known=True, as_of=date(2026, 12, 15))
    require(rep_allow["exit_code"] == 0 and "INCOMPLETE" in render_report(rep_allow), "allow-known historical replay mismatch")

    rows = list(csv.reader(io.StringIO(csv_raw)))[1:]

    def eval_csv_mut(changes: dict[int, list[str] | None], extra: list[str] | None = None, allow: bool = True):
        buf = io.StringIO(newline="")
        w = csv.writer(buf)
        w.writerow(LEGACY_HEADER)
        for i, row in enumerate(rows):
            if i in changes and changes[i] is None:
                continue
            w.writerow(changes.get(i, row))
        if extra is not None:
            w.writerow(extra)
        p = parse_legacy_csv(buf.getvalue(), baseline)
        return evaluate(baseline, p, allow_known=allow, as_of=date(2026, 12, 15))

    i_amd = next(k for k, r in enumerate(rows) if r[:2] == ["amd64", "kernel_crc32"])
    i_arm = next(k for k, r in enumerate(rows) if r[:2] == ["arm", "kernel_crc32"])
    r_amd, r_arm = rows[i_amd], rows[i_arm]

    # 2. Swap amd64/kernel_crc32 & arm/kernel_crc32 keeping 12 matches -> MUST FAIL.
    rep_swap = eval_csv_mut({
        i_amd: r_amd[:2] + r_arm[2:4] + r_amd[4:],
        i_arm: r_arm[:2] + r_amd[2:4] + r_arm[4:],
    })
    require(rep_swap["exit_code"] == 1 and rep_swap["counts"]["match"] == 12 and rep_swap["counts"]["regression_or_changed"] == 1, "swap must fail")

    # 3. DIFF -> crash (rc=139), changed diff value, timeout, duplicate replacing missing, mixed runs, fabricated PASS.
    rep_crash = eval_csv_mut({i_arm: r_arm[:2] + ["RUN_ERR(rc=139)", "RUN_ERR(rc=139):crash"] + r_arm[4:]})
    require(rep_crash["exit_code"] == 1 and rep_crash["counts"]["regression_or_changed"] == 1, "DIFF->crash must fail")

    rep_val = eval_csv_mut({i_arm: r_arm[:2] + ["DIFF", "DIFF:oracle=0x2d414dba got=0x11111111"] + r_arm[4:]})
    require(rep_val["exit_code"] == 1 and rep_val["counts"]["regression_or_changed"] == 1, "DIFF value drift must fail")

    for bad_changes, bad_extra, label in [
        ({i_arm: r_arm[:2] + ["RUN_TIMEOUT(>5s)", "RUN_TIMEOUT(>5s)"] + r_arm[4:]}, None, "timeout"),
        ({i_amd: None}, r_arm, "duplicate replacing missing"),
        ({i_amd: r_amd[:5] + [GITHUB_RUN_PREFIX + "99999999999/job/152314220655"]}, None, "mixed run IDs"),
        ({i_amd: r_amd[:2] + ["PASS", "PASS"] + r_amd[4:]}, None, "fabricated PASS"),
        ({i_amd: r_amd[:2] + ["PARTIAL", "PARTIAL"] + r_amd[4:]}, None, "PARTIAL"),
        ({i_amd: r_amd[:2] + ["MATCH", "MATCH:0x00000000"] + r_amd[4:]}, None, "wrong MATCH hex"),
        ({i_amd: r_amd[:4] + ["failure", r_amd[5]]}, None, "failed job"),
    ]:
        try:
            eval_csv_mut(bad_changes, bad_extra)
        except InvalidEvidenceError:
            pass
        else:
            raise AssertionError(f"expected InvalidEvidenceError for {label}")

    # 4. Structured JSON adversarial tests (wrong endianness, missing arch, timeout, expired exemption, simulated fix+regression).
    with tempfile.TemporaryDirectory() as td:
        tdir = Path(td)

        def write_run(docs: dict[str, dict[str, Any]], sub: str) -> list[Path]:
            d = tdir / sub
            d.mkdir(parents=True, exist_ok=True)
            paths = []
            for a, doc in docs.items():
                p = d / a / "result.json"
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_text(json.dumps(doc), encoding="utf-8")
                paths.append(p)
            return paths

        # Baseline structured run passes --allow-known, fails strict.
        base_docs = build_synthetic_structured_run(baseline, all_match=False)
        p_base = parse_structured_results(write_run(base_docs, "base"), baseline, expected_run_id="49478001407")
        require(evaluate(baseline, p_base, allow_known=True, as_of=date(2026, 12, 15))["exit_code"] == 0, "structured baseline allow-known must pass")
        require(evaluate(baseline, p_base, allow_known=False, as_of=date(2026, 12, 15))["exit_code"] == 1, "structured baseline strict must fail")

        # All 32/32 structured match passes BOTH channels.
        all_docs = build_synthetic_structured_run(baseline, all_match=True)
        p_all = parse_structured_results(write_run(all_docs, "all"), baseline, expected_run_id="49478001407")
        r_all = evaluate(baseline, p_all, allow_known=False, as_of=date(2026, 12, 15))
        require(r_all["exit_code"] == 0 and r_all["channels"]["all_semantic_pass"], "32/32 match must pass strict")

        # Wrong endianness detect (s390x as little-endian) -> MUST FAIL.
        bad_end = build_synthetic_structured_run(baseline)
        bad_end["s390x"]["elf"]["reify_detect"]["byte_order"] = "little"
        bad_end["s390x"]["elf"]["reify_detect"]["elf_data"] = "ELFDATA2LSB"
        try:
            parse_structured_results(write_run(bad_end, "bad_end"), baseline)
        except InvalidEvidenceError:
            pass
        else:
            raise AssertionError("wrong endianness must fail")

        # Missing entire arch (simulated matrix cancellation) -> MUST FAIL naming missing arch.
        miss_arch = build_synthetic_structured_run(baseline)
        del miss_arch["s390x"]
        try:
            parse_structured_results(write_run(miss_arch, "miss_arch"), baseline)
        except InvalidEvidenceError as exc:
            require("s390x" in str(exc), f"missing arch error must name s390x: {exc}")
        else:
            raise AssertionError("missing arch must fail")

        # Expired exemption -> MUST FAIL even under --allow-known.
        r_exp = evaluate(baseline, p_base, allow_known=True, as_of=date(2027, 7, 1))
        require(r_exp["exit_code"] == 1 and r_exp["counts"]["expired_exemption"] == 20, "expired exemption must fail")

        # Simulated fix of X08 (arm/kernel_crc32) + removal of exemption, then replay old failure -> MUST FAIL.
        fixed_raw = json.loads(json.dumps(baseline["raw"]))
        fixed_raw["known_failures"] = [x for x in fixed_raw["known_failures"] if x["id"] != "X08"]
        fixed_raw["frozen_matches"].append({"arch": "arm", "function": "kernel_crc32", "expected": "0x2d414dba"})
        fixed_bp = tdir / "fixed_baseline.json"
        fixed_bp.write_text(json.dumps(fixed_raw), encoding="utf-8")
        fixed_bl = load_baseline(fixed_bp, verify_snapshot_hash=False)
        r_replay = evaluate(fixed_bl, p_base, allow_known=True, as_of=date(2026, 12, 15))
        require(r_replay["exit_code"] == 1 and r_replay["counts"]["regression_or_changed"] == 1, "replaying old failure after fix must fail")

    print(
        "SELFTEST OK | 32 keys | 12 frozen MATCH, 20 X01..X20 known | "
        "CSV + JSON + structured negative controls passed"
    )


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--baseline", type=Path, default=DEFAULT_BASELINE, help="path to frozen baseline.json")
    ap.add_argument("--as-of", help="override UTC evaluation date (YYYY-MM-DD) for review_date expiry checks")
    ap.add_argument("--allow-known", action="store_true", help="non-regression transition mode (blocks new regressions/drift/expiry)")
    ap.add_argument("--expected-run-id", help="require every architecture to carry this exact run_id")
    ap.add_argument("--matrix-outcome", help="upstream matrix job result (e.g. needs.collect-matrix.result)")
    ap.add_argument("--report-json", type=Path, help="write full structured gate report JSON")
    ap.add_argument("--check-baseline-policy", nargs=2, metavar=("PROTECTED_JSON", "CANDIDATE_JSON"), help="reject same-PR baseline relaxation")

    src = ap.add_mutually_exclusive_group()
    src.add_argument("--results-dir", type=Path, help="directory containing per-arch result.json files")
    src.add_argument("--results", nargs="+", type=Path, help="explicit list of per-arch result.json files")
    src.add_argument("--candidate", type=Path, help="legacy 6-column CSV candidate")
    src.add_argument("--jobs", type=Path, help="legacy 8-job GitHub Actions JSON (requires --run)")

    ap.add_argument("--run", help="numeric GitHub Actions run ID (paired with --jobs)")
    ap.add_argument("--export", type=Path, help="export validated --jobs CSV to a new file (must not exist)")
    args = ap.parse_args(argv)

    if args.check_baseline_policy:
        violations = check_baseline_policy(Path(args.check_baseline_policy[0]), Path(args.check_baseline_policy[1]))
        if violations:
            for v in violations:
                print(f"POLICY_VIOLATION: {v}", file=sys.stderr)
            return 1
        print("BASELINE_POLICY OK | monotonic (no relaxation detected)")
        return 0

    if bool(args.jobs) != bool(args.run) or (args.export and not args.jobs):
        ap.error("--jobs and --run must be paired, and --export requires --jobs")

    as_of = parse_iso_date(args.as_of, "--as-of") if args.as_of else None

    if not args.results_dir and not args.results and not args.candidate and not args.jobs:
        selftest(args.baseline)
        return 0

    baseline = load_baseline(args.baseline, verify_snapshot_hash=True)

    if args.results_dir or args.results:
        paths = discover_result_files(args.results_dir) if args.results_dir else args.results
        parsed = parse_structured_results(
            paths,
            baseline,
            expected_run_id=args.expected_run_id,
            matrix_outcome=args.matrix_outcome,
        )
    elif args.candidate:
        parsed = parse_legacy_csv(
            args.candidate.read_text(encoding="utf-8"),
            baseline,
            expected_run_id=args.expected_run_id,
        )
    else:
        csv_text = convert_legacy_jobs_json_to_csv(
            json.loads(args.jobs.read_text(encoding="utf-8")),
            args.run,
            baseline,
        )
        parsed = parse_legacy_csv(csv_text, baseline, expected_run_id=args.expected_run_id or args.run)
        if args.export:
            with args.export.open("x", encoding="utf-8", newline="") as out_f:
                out_f.write(csv_text)

    report = evaluate(baseline, parsed, allow_known=args.allow_known, as_of=as_of)
    if args.report_json:
        args.report_json.parent.mkdir(parents=True, exist_ok=True)
        args.report_json.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    print(render_report(report))
    return int(report["exit_code"])


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (InvalidEvidenceError, ValueError, KeyError, TypeError, OSError, csv.Error, json.JSONDecodeError) as exc:
        print(f"INVALID: {exc}", file=sys.stderr)
        sys.exit(2)
