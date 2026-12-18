"""Reject repository-root clutter in checkouts and extracted source archives."""
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]
FILES = {'.gitattributes', '.gitignore', 'README.md', 'AGENTS.md', 'CLAUDE.md', 'DEVELOPMENT_HANDOFF.md', 'go.mod', 'go.sum'}
DIRECTORIES = {'.github', 'src', 'scripts', 'tests', 'docs', 'baseline', 'legacy', 'release', 'reporting'}
GENERATED = {'.git', 'build', 'dist'}

def violations(paths):
    return sorted(p for p in paths if (p.split('/')[0] not in DIRECTORIES and p not in FILES)
                  or '__pycache__' in Path(p).parts or p.endswith('.pyc'))

def main():
    # Tracked generated files are rejected too; ignored local build output is allowed.
    if (ROOT / '.git').exists():
        paths = subprocess.check_output(['git', 'ls-files', '-z'], cwd=ROOT).decode().split('\0')
        bad = violations([p for p in paths if p])
    else:
        bad = []
    for p in ROOT.iterdir():
        if p.name in GENERATED:
            continue
        if p.is_file() and p.name not in FILES or p.is_dir() and p.name not in DIRECTORIES:
            bad.append(p.name)
    if bad:
        raise SystemExit('Unexpected root entries: ' + ', '.join(sorted(set(bad))))
    required = ['src/app/main.go', 'src/app/index.html', 'src/app/Export-ServerInventory.ps1',
                'src/app/assets/icons/server-inventory.svg', 'docs/VALIDATION.md',
                'docs/verification/baseline-verification.json', 'release/VERSION']
    missing = [p for p in required if not (ROOT / p).is_file()]
    if missing:
        raise SystemExit('Missing layout inputs: ' + ', '.join(missing))
    # AGENTS.md stays short enough for every agent to load whole; detailed
    # rules go in docs/agents/rules/ (docs/REPOSITORY_STANDARDS.md section 5).
    size = len((ROOT / 'AGENTS.md').read_text(encoding='utf-8'))
    if size > 16000:
        raise SystemExit(f'AGENTS.md has {size:,} characters (limit 16,000): move detailed rules to docs/agents/rules/ '
                         'and add a line to docs/agents/README.md')
    claude = len((ROOT / 'CLAUDE.md').read_text(encoding='utf-8'))
    if claude > 2000:
        raise SystemExit(f'CLAUDE.md has {claude:,} characters (limit 2,000): keep it a short import of AGENTS.md')
    print('Repository layout verified: 16 intentional root entries; application inputs stay together.')

if __name__ == '__main__':
    main()
