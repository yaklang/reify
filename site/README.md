# reify site

Static landing page for `github.com/yaklang/reify`.

```sh
python3 -m http.server 8787 --bind 127.0.0.1 --directory site
```

Open <http://127.0.0.1:8787/>.

No build step and no external assets. The page uses `assets/img/logo.svg`
from the repository logo, the same color tokens as the CLI branding, and
vanilla JavaScript for theme, language and install tabs.

The `#platforms` section is a claim matrix, not a marketing table. Host build
status comes from `data/index.json`; target formats and architectures come
from `docs/SUPPORT.md` and the backend loader directories. A backend loader is
marked `loader`, not `verified`, until this entry layer has an end-to-end run.
