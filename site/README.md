# reify site

Static landing page for `github.com/yaklang/reify`.

```sh
python3 -m http.server 8787 --bind 127.0.0.1 --directory site
```

Open <http://127.0.0.1:8787/>.

No build step and no external assets. The page uses `assets/img/logo.svg`
from the repository logo, the same color tokens as the CLI branding, and
vanilla JavaScript for theme, language and install tabs.
