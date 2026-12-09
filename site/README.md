# reify site

Static landing page for `github.com/yaklang/reify`.

```sh
python3 -m http.server 8787 --bind 127.0.0.1 --directory site
```

Open <http://127.0.0.1:8787/> (append `?lang=en` to open in English directly).

No build step and no external assets. The page reuses `assets/img/logo.svg`
from the repository logo and vanilla HTML/CSS/JavaScript for light/dark themes,
full Chinese/English switching, copy-ready CLI/MCP/Skill quickstart tabs, the
interactive decompilation workbench, and the support matrix.

## Sections and data sources

- `#top` / `#quickstart`: Fast install and setup for CLI (`scripts/install.sh`
  and source build), MCP (`npx add-mcp "reify mcp" --name reify -g`, native
  client commands, standard `mcpServers` JSON, and `scripts/mcp-smoke.py`),
  and Agent Skill (`npx skills add yaklang/reify` using `skills/reify/SKILL.md`;
  the binary is a separate release install).
- `#focus`: Architectural boundary between backends (`yaklang/reify`,
  `yaklang/javajive`) and this entry layer (`docs/ARCHITECTURE.md`).
- `#decompile`: Real verbatim outputs from `./bin/reify` across `asm`, `lowir`,
  `ssair`, `source` (pseudo-C), `structs` (`data/reports/ls-structs.json`), and
  `java` (`data/reports/jd-gui-source.json`), with timings and limits from
  `docs/VERIFICATION.md` and `data/index.json`.
- `#support`: Separate claims for host builds, 13 target architecture decoders,
  containers, language depth (`docs/SUPPORT.md`), and live vs v0.2 contract
  commands (`docs/AI-RE-DESIGN.md`).
- `#workflow`: Four-step bounded usage workflow, MCP JSON call shapes, exit
  codes, and links to repository documentation.
