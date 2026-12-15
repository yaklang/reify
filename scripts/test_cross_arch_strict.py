#!/usr/bin/env python3
"""Unit and adversarial test suite for scripts/cross_arch_strict.py (CI-02)."""

import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import cross_arch_strict as strict


class CrossArchStrictTests(unittest.TestCase):
    def test_vector_coverage_requirements(self):
        sw = strict.generate_vectors("kernel_switch32")
        sw_ops = {v["args"][0] for v in sw}
        for op in list(range(32)) + [32, 33, 0xFFFFFFFF]:
            self.assertIn(op, sw_ops, f"missing switch32 op {op}")
        self.assertGreaterEqual(len([v for v in sw if v["case_id"].startswith("rand_")]), 256)

        for fn in ("kernel_crc32", "kernel_adler32"):
            vecs = strict.generate_vectors(fn)
            lens = {v["len"] for v in vecs}
            offs = {v["offset"] for v in vecs}
            for want_len in (0, 1, 2, 3, 7, 8, 31, 32, 63, 64, 65, 257):
                self.assertIn(want_len, lens, f"{fn} missing length {want_len}")
            for want_off in (0, 1, 3):
                self.assertIn(want_off, offs, f"{fn} missing offset {want_off}")
            if fn == "kernel_crc32":
                inits = {v["init"] for v in vecs}
                for want_init in (0, 0xFFFFFFFF, 0x12345678):
                    self.assertIn(want_init, inits, f"crc32 missing init {hex(want_init)}")
            self.assertGreaterEqual(len([v for v in vecs if v["case_id"].startswith("rand_")]), 256)

        ch = strict.generate_vectors("kernel_chacha_mix")
        cids = {v["case_id"] for v in ch}
        self.assertIn("all_zero", cids)
        self.assertIn("all_one", cids)
        self.assertIn("alt_55_aa", cids)
        for p in range(4):
            for b in range(32):
                self.assertIn(f"bit_p{p}_b{b:02d}", cids)
        self.assertGreaterEqual(len([v for v in ch if v["case_id"].startswith("rand_")]), 256)

    def test_abi_locked_checks_no_auto_pad_or_drop(self):
        good = "uint32_t kernel_crc32(const uint8_t *buf, uint32_t len, uint32_t init) { return 0; }"
        res = strict.check_locked_abi(good, "kernel_crc32", "amd64")
        self.assertTrue(res["ok"], res)

        extra = "uint32_t kernel_crc32(const uint8_t *buf, uint32_t len, uint32_t init, uint32_t x) { return 0; }"
        res_extra = strict.check_locked_abi(extra, "kernel_crc32", "amd64")
        self.assertFalse(res_extra["ok"])
        self.assertEqual(res_extra["category"], "abi_mismatch")

        missing = "uint32_t kernel_crc32(const uint8_t *buf, uint32_t len) { return 0; }"
        res_missing = strict.check_locked_abi(missing, "kernel_crc32", "amd64")
        self.assertFalse(res_missing["ok"])
        self.assertEqual(res_missing["category"], "abi_mismatch")

        void_ret = "void kernel_switch32(uint32_t op, uint32_t a, uint32_t b) {}"
        res_void = strict.check_locked_abi(void_ret, "kernel_switch32", "s390x")
        self.assertFalse(res_void["ok"])
        self.assertEqual(res_void["category"], "abi_mismatch")

        abi_unk = strict.check_locked_abi(good, "kernel_crc32", "amd64", abi_metadata={"abi_status": "ABI_UNKNOWN"})
        self.assertFalse(abi_unk["ok"])
        self.assertEqual(abi_unk["category"], "abi_unknown")

    def test_adversarial_xor_cancellation_caught(self):
        vecs = strict.generate_vectors("kernel_switch32")
        cand = [{"case_id": v["case_id"], "got": v["expected"], "exit_kind": "ok", "events": []} for v in vecs]
        # Flip the same bit in two switch branches so legacy XOR remains identical!
        cand[1]["got"] ^= 0x00800000
        cand[20]["got"] ^= 0x00800000
        legacy_ref = 0
        legacy_got = 0
        for i in range(32):
            legacy_ref ^= vecs[i]["expected"]
            legacy_got ^= cand[i]["got"]
        self.assertEqual(legacy_ref, legacy_got)

        res = strict.compare_case_records(
            arch="amd64", abi="sysv-amd64", fn="kernel_switch32", opt_level="-O2",
            ref_cases=vecs, cand_cases=cand,
        )
        self.assertEqual(res["status"], "FAIL")
        self.assertEqual(res["category"], "value_diff")
        self.assertEqual(res["failed_count"], 2)
        self.assertEqual([f["case_id"] for f in res["failed_cases"]], ["op_00000001_legacy", "op_00000014_legacy"])

    def test_adversarial_memory_write_trace_and_exception_controls(self):
        # 1. Buffer mutation
        ref = [{"case_id": "c0", "expected": 42, "buf_after_hex": "aabb", "exit_kind": "ok", "events": []}]
        cand_mut = [{"case_id": "c0", "got": 42, "buf_after_hex": "aabc", "exit_kind": "ok", "events": []}]
        r = strict.compare_case_records(arch="arm", abi="aapcs-hf", fn="kernel_crc32", opt_level="-O2", ref_cases=ref, cand_cases=cand_mut)
        self.assertEqual(r["category"], "memory_mutation")

        # 2. Write-then-restore (same final memory state, extra write events)
        cand_wtr = [{"case_id": "c0", "got": 42, "buf_after_hex": "aabb", "exit_kind": "ok", "events": [("write", "buf", 0, 1), ("write", "buf", 0, 0xAA)]}]
        r = strict.compare_case_records(arch="arm", abi="aapcs-hf", fn="kernel_crc32", opt_level="-O2", ref_cases=ref, cand_cases=cand_wtr)
        self.assertEqual(r["category"], "write_trace_mismatch")

        # 3. Reversed write order
        ref_ord = [{"case_id": "c0", "expected": 0, "exit_kind": "ok", "events": [("write", "dst", 0, 1), ("write", "dst", 1, 2)]}]
        cand_ord = [{"case_id": "c0", "got": 0, "exit_kind": "ok", "events": [("write", "dst", 1, 2), ("write", "dst", 0, 1)]}]
        r = strict.compare_case_records(arch="amd64", abi="sysv-amd64", fn="wb", opt_level="-O2", ref_cases=ref_ord, cand_cases=cand_ord)
        self.assertEqual(r["category"], "write_order_mismatch")

        # 4. Premature exception
        cand_exc = [{"case_id": "c0", "got": 0, "exit_kind": "signal", "exception": "SIGSEGV", "events": []}]
        r = strict.compare_case_records(arch="386", abi="sysv-i386-cdecl", fn="kernel_crc32", opt_level="-O2", ref_cases=ref, cand_cases=cand_exc)
        self.assertEqual(r["category"], "exception_mismatch")

        # 5. Partial / unsupported / observer missing
        cand_ok = [{"case_id": "c0", "got": 42, "buf_after_hex": "aabb", "exit_kind": "ok", "events": []}]
        for meta in ({"partial": True}, {"unsupported_ops": ["arm.ror"]}, {"observer_present": False}):
            r = strict.compare_case_records(arch="arm", abi="aapcs-hf", fn="kernel_crc32", opt_level="-O2", ref_cases=ref, cand_cases=cand_ok, cand_meta=meta)
            self.assertEqual(r["category"], "incomplete_output", meta)

        # 6. Reference oracle error never blames candidate
        r = strict.compare_case_records(arch="s390x", abi="sysv-s390x", fn="kernel_crc32", opt_level="-O2", ref_cases=ref, cand_cases=[], ref_meta={"oracle_error": True})
        self.assertEqual(r["category"], "oracle_error")
        self.assertFalse(r["candidate_blamed"])

    def test_builtin_selftest_including_live_c_harness(self):
        res = strict.run_selftest()
        self.assertTrue(res["ok"])
        self.assertGreaterEqual(len(res["checks"]), 12)


if __name__ == "__main__":
    unittest.main()
