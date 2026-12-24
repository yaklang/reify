## reify vX.Y.Z

One binary, AI-native binary reverse engineering. Native images go to yaklang
reify; Java bytecode goes to javajive. The CLI and MCP server return the same
JSON envelope.

### Highlights

- (one line per user-visible change)
- (include command or tool name)

### Artifacts

| Platform | Archive | Size | sha256 |
| --- | --- | --- | --- |
| linux/amd64 | `reify-linux-amd64.tar.gz` | ... | ... |
| linux/arm64 | `reify-linux-arm64.tar.gz` | ... | ... |
| darwin/amd64 | `reify-darwin-amd64.tar.gz` | ... | ... |
| darwin/arm64 | `reify-darwin-arm64.tar.gz` | ... | ... |
| windows/amd64 | `reify-windows-amd64.zip` | ... | ... |
| windows/arm64 | `reify-windows-arm64.zip` | ... | ... |

Verify with `sha256sum -c sha256sums.txt`.

### Install

Linux / macOS:

```bash
curl -fsSL https://github.com/yaklang/reify/releases/latest/download/install.sh | sh
reify --version
```

Windows (PowerShell):

```powershell
powershell -ExecutionPolicy Bypass -c "irm https://github.com/yaklang/reify/releases/latest/download/install.ps1 | iex"
reify.exe version
```

### Notes

- Build requires cgo at build time; released Linux binaries are static.
- `reify structs` on large binaries can take minutes; pass `--timeout`.
- Support matrix: `docs/SUPPORT.md`.
- Data index: `data/index.json` (schema `data/schema.json`).
