# Write and modify interface: assessment

Status: assessment only. Nothing in this document is implemented.

## Conclusion

Do not add write capability to the current read-only commands. The next useful
step is stronger read-only verification, not patching. If a concrete user needs
file modification, add one separate, opt-in command later; never turn `extract`,
`xref`, `disasm`, `dump`, or their MCP counterparts into writers.

Reasons:

- The common reverse-engineering loop is read-only: locate data, verify a
  reference, recover a layout, and write a report. Patching is a different job
  with a different failure mode.
- An accidental write through an agent interface can destroy the only sample.
- A patch changes every later address. A single in-place edit invalidates the
  input SHA-256 and every saved report that names that hash.
- Signature, checksum, relocation and loader metadata interactions need their
  own validation; a byte replace is not a correct binary edit.

## Scenarios that would justify it

| Scenario | Why read-only is insufficient | Fit |
| --- | --- | --- |
| CTF or authorized lab challenge | Change one branch or constant, then run the copy | Separate file-copy command |
| Reproduce a documented patch | Apply known offsets and expected bytes, then compare hashes | Separate file-copy command |
| Fix a broken relocation or GOT slot | Loader metadata must be updated, not only bytes | Expert-only, later phase |
| Inject a string or a new section | Section headers, alignment and loader tables change | Out of scope |
| Binary diff and hot patch | Needs a diff model, not a byte editor | Out of scope |
| Memory/process patch | Needs ptrace or process permissions | Explicitly out of scope |

The first two are the only near-term candidates. They are still not part of the
reverse-engineering read path.

## Risks

- **Destructive input.** An in-place edit can remove the only copy of a sample.
- **Wrong address space.** A virtual address, a section offset and a file offset
  are different numbers. A write API must name the address space and reject
  ambiguity.
- **Stale expectations.** A patch written against an older build can land in a
  different instruction. The caller must supply expected bytes or a hash.
- **Structural damage.** Changing code size, section size or a relocation can
  make the loader reject the image even when the edited bytes look correct.
- **Trust and provenance.** A modified sample must not silently reuse the
  original SHA-256, symbols, xrefs or evidence records.
- **Agent safety.** An LLM must not infer a write from "fix this" or "try it".
  A write must be an explicit command with a visible output path.
- **Legal and policy.** Only authorized samples; a patch tool must not become a
  license or signature bypass helper.

## Minimal interface, if approved later

One separate command, for example `reify patch`, with these rules:

1. **Read-only by default.** No existing command gets a write flag. `extract`,
   `dump`, `disasm`, `xref`, `constants` and `strings` stay read-only.
2. **Never in place.** Require `--output PATH`; refuse when input and output
   resolve to the same file. Copy first, then edit the copy.
3. **Explicit address space.** Require one of `--file-offset`, `--vaddr` or
   `--section NAME --section-offset N`. Do not guess from a bare number.
4. **Expected bytes.** Require `--expect HEX` by default. A mismatch aborts and
   reports the actual bytes. `--force` is a separate, visible decision.
5. **Dry run.** `--dry-run` prints old bytes, new bytes, offsets and the output
   SHA-256 without writing.
6. **Atomic result.** Write to a temporary file, fsync, then rename. Keep the
   input untouched. Return the input hash, output hash, byte ranges and a
   machine-readable manifest.
7. **No structural edits.** The first version changes only bytes whose length
   does not change. Section growth, relocation repair and code injection need a
   separate design.
8. **Separate MCP tool.** If MCP needs it, expose one tool named
   `reify_patch_copy` with a read-write annotation. It must not be enabled by
   default in a read-only deployment.

Proposed request shape:

```json
{
  "input": "/samples/app",
  "output": "/samples/app.patched",
  "edits": [
    {
      "space": "file_offset",
      "offset": "0x1234",
      "expect": "740e",
      "bytes": "eb0e"
    }
  ],
  "dry_run": true
}
```

This is a sketch for review, not a schema commitment.

## Boundary with the read-only surface

- Read-only commands may compute a patch plan but must not apply it.
- A patch plan is data: input hash, address space, offset, expected bytes, new
  bytes and the evidence that selected the location.
- Applying a plan is a separate operation with its own exit codes and audit
  record.
- Do not add a generic "write bytes" flag to `extract` or `dump`. That would
  make every read call capable of destruction and break the current read-only
  MCP annotations.

## Recommendation

Keep the current read-only contract. Invest the next round in:

1. `extract` context and batch reads (already added).
2. xref coverage and confidence (already added).
3. Stable provenance fields and sampling checks.
4. A dry-run-only patch planner if users ask for patch guidance.

Implement a writer only after a named user supplies an authorized sample, the
expected edit, and an acceptance test that proves the output still loads.
