"""Rebuild docs/demo/index.html, the browser demo served by GitHub Pages.

The demo is the real interface (src/app/index.html) with a simulated backend
(docs/demo/src/*.js and docs/demo/demo-data.js, fictional data only) loaded
before the page's own script. Run it after interface changes:

    python scripts/build_demo.py          # rewrite docs/demo/index.html
    python scripts/build_demo.py --check  # fail when it is out of date
"""
from hashlib import sha256
from pathlib import Path
import re, sys

ROOT = Path(__file__).resolve().parents[1]
APP = ROOT / 'src' / 'app'
DEMO = ROOT / 'docs' / 'demo'


def asset(name):
    # Keep a cached backend or style from a previous visit from being used
    # with a new demo. Read as text so Windows and CI agree on line endings.
    content = (DEMO / name).read_text(encoding='utf-8')
    return name + '?v=' + sha256(content.encode('utf-8')).hexdigest()[:12]


def without_field_notes(page):
    # The Windows source has troubleshooting notes above these functions.
    # Leave those examples out of the public demo while preserving line numbers.
    notes = (r'(?m)^(?:[ \t]*//[^\n]*\n)+'
             r'(?=[ \t]*function[ \t]+(?:hbNameKey|ipMaskOf|hvuAlias|vmIpList|rpHostOf|fvIPv4Number)\()')
    return re.sub(notes, lambda m: '\n' * m[0].count('\n'), page)


def build():
    h = (APP / 'index.html').read_text(encoding='utf-8')
    version = re.search(r'appVersion\s*=\s*"([^"]+)"', (APP / 'main.go').read_text(encoding='utf-8')).group(1)
    h = h.replace('<html ', '<html data-demo-version="%s" ' % version, 1)
    h = h.replace('__TOKEN__', 'demo').replace('__APP_VERSION__', version).replace('__COLLECTOR_VERSION__', version)
    h = re.sub(r'href="/favicon\.ico\?v=\d+"', 'href="favicon.ico"', h)
    h = re.sub(r'(href|src)="/app-icon\.png\?v=\d+"', r'\1="app-icon.png"', h)
    h = re.sub(r'src="/app-icon\.svg\?v=\d+"', 'src="app-icon.svg"', h)
    old = re.search(r"function reportFrameUrl\(serial\)\{[^\n]*\}", h)
    if not old:
        raise SystemExit('reportFrameUrl not found in src/app/index.html')
    h = h.replace(old.group(0), "function reportFrameUrl(serial){ return 'report.html'; }")
    h = re.sub(r'<meta http-equiv="Content-Security-Policy"[^>]*>', '', h)
    scripts = ['demo-data.js'] + ['src/' + p.name for p in sorted((DEMO / 'src').glob('*.js'))]
    tags = ''.join('<script src="%s"></script>\n' % asset(s) for s in scripts)
    i = h.index('<script>\n')
    h = h[:i] + tags + h[i:]
    # Match the console's page handler. Install the frame after handling the
    # outer page's CSP and script tags so the inner policy stays intact and
    # the mock backend can never be loaded inside a practice session.
    practice = (APP / 'job_practice.html').read_text(encoding='utf-8')
    examples = (APP / 'job_practice_samples.js').read_text(encoding='utf-8')
    for marker, text in (
        ('<!--job-practice-page-->', practice),
        ('/*job-practice-examples*/', examples +
         '\n  window.__DEMO_INTERNAL__.bindPractice(practiceExamples, openJobPractice, renderJobPractice);'),
    ):
        if h.count(marker) != 1:
            raise SystemExit('Missing or duplicate practice marker in the console: ' + marker)
        h = h.replace(marker, text, 1)
    h = h.replace('<title>', '<title>Demo · ', 1)
    h = h.replace('</head>', '<link rel="stylesheet" href="%s">\n</head>' % asset('simulator.css'), 1)
    return without_field_notes(h)


def main():
    page = build()
    target = DEMO / 'index.html'
    if '--check' in sys.argv:
        if target.read_text(encoding='utf-8') != page:
            raise SystemExit('docs/demo/index.html is out of date: run python scripts/build_demo.py')
        print('Demo page matches src/app/index.html.')
        return
    target.write_bytes(page.encode('utf-8'))
    print('Wrote', target.relative_to(ROOT))


if __name__ == '__main__':
    main()
