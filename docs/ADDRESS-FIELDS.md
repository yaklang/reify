# Address and value fields

Every report names locations with the same three keys. Read them with one jq
expression across commands.

| Key | Meaning |
| --- | --- |
| `address` | image virtual address |
| `file_offset` | offset in the file; `0` when the address has no file-backed bytes |
| `section_offset` | offset from the start of the owning section |

`--hex` prints `address`, `file_offset`, `section_offset`, `vaddr`, `offset`
and the other pointer fields below as `0x…` strings. Sizes, lengths, counts and
flags stay JSON numbers. The default is a JSON number; `--jq 'hex(.address)'`
and `--jq '.address | hex'` format one value inside the query.

Commands that already used another spelling keep it as an alias. Both keys
carry the same value, so either expression works.

| Command | Location fields | Value fields |
| --- | --- | --- |
| `reify detect` | `entry_point`, `elf_header.e_entry`, `elf_header.e_phoff`, `elf_header.e_shoff`, `program_headers[].offset`, `program_headers[].vaddr`, `program_headers[].paddr`, `fdes[].pc_begin`, `sections[].vaddr` = `sections[].address`, `sections[].offset` = `sections[].file_offset`, `symbols[].address`, `functions[].address` | — |
| `reify entry` | `entry_report.entry.address`, `entry_report.entry.file_offset`, `entry_report.start_main_call.address`, `entry_report.start_main_call.call_target`, `entry_report.main.address` | — |
| `reify calls` | `calls[].caller`, `calls[].callee`, `calls[].site`, `calls[].site_offset`, `calls[].slot` | — |
| `reify verify` | `verification.address` | — |
| `reify table` | `table.address`, `table.terminator.address`, `table.fields[].offset` | `table.rows[].<field>` for a field whose `type` is `ptr` |
| `reify structs` | — | — |
| `reify lift` | `instructions[].address`, `instructions[].file_offset`, `instructions[].target_address`, `instructions[].function` | — |
| `reify disasm` | `instructions[].address`, `instructions[].file_offset`, `instructions[].target_address`, `instructions[].function` | — |
| `reify functions` | `functions[].address`, `boundary_issues[].address`, `boundary_issues[].conflicts_with` | — |
| `reify symbols` | `symbols[].address` | — |
| `reify sections` | `sections[].vaddr` = `sections[].address`, `sections[].offset` = `sections[].file_offset`, `sections[].size` = `sections[].memory_size` | — |
| `reify xref` | `xrefs[].from` = `xrefs[].from_address`, `xrefs[].to`, `xrefs[].function`, `xrefs[].container.address` | — |
| `reify explain` | `function.address`, `section.address`, `symbols[].address`, `xrefs[].from`, `instructions[].address` | — |
| `reify extract` | `extracts[].address`, `extracts[].file_offset`, `extracts[].section_offset`, `extracts[].pointer_value`, `extracts[].resolved_address` | `extracts[].value` mirrors `string_value`, `uint_value`, `int_value`, `float_value` or `pointer_value`; `extracts[].size` is the decoded width |
| `reify search` | `constants[].address`, `constants[].file_offset`, `constants[].section_offset`, `constants[].refs[].from` | `constants[].value` mirrors `constants[].preview`; `constants[].size` is the match width |
| `reify constants` | `constants[].address`, `constants[].file_offset`, `constants[].section_offset`, `constants[].refs[].from` | legacy name of `reify search`; same fields; `constants[].value` mirrors `constants[].preview` |
| `reify strings` | `strings[].address`, `strings[].file_offset`, `strings[].section_offset`, `strings[].used_by[].from` | `strings[].value` is the run; `strings[].size` mirrors `strings[].length` |
| `reify relocs` | `relocations[].address`, `relocations[].file_offset`, `relocations[].value` | — |
| `reify dynamic` | `dynamic.symbols[].address`, `reachability[].address`, `reachability[].plt`, `reachability[].caller`, `reachability[].site`, `reachability[].slot` | — |
| `reify dump` | `dump.address`, `dump.file_offset`, `dump.lines[].address` | — |
| `reify debuglink` | — | — |
| `reify imports` | `imports[].address`, `imports[].plt`, `imports[].got` | `imports[].module` aliases `imports[].library` |
| `reify addr2line` | `line.address` | — |
| `reify source` | `function.address`, `instructions[].address`, `sourcemap.function.address`, `sourcemap.lines[].instructions[].address`, `sourcemap.lines[].instructions[].file_offset` | — |
| `reify trace` | `trace.address`, `trace.file_offset`, `trace.function.address`, `trace.section.address`, `trace.section.file_offset`, `trace.instructions[].address`, `trace.instructions[].file_offset` | `trace.bytes` and `trace.instructions[].bytes` are the raw encoding as space-separated lowercase hex; `trace.instructions[].id` is the engine ordinal on a line trace, and `trace.instruction_id` is `insn_0x<address>` on an address trace |
| `reify java` | — | — |
| `reify project` | `project.binary.entry_address` on create and stats-by-id; `project.function.address` on analyze/read; `project list` rows carry `source_path` and cache sizes, no address | `project.function` carries the resolved boundary |
| `reify batch` | `results[].report` uses the fields of the request command | — |
| `reify mcp` | — | — |
| `reify version` | — | — |
| `reify help` | — | — |

Two report-level rules complete the contract:

- `dump --format text` is a hex listing, not an envelope. `--json` with
  `--format text` is a usage error; use `--format json` to read `dump.lines`.
- `--fields` projects the fields you name and drops the rest. Read `extracts`,
  `constants` or `strings` before projecting if you need the alias keys.
