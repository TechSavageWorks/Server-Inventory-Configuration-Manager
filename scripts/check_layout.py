"""Check repository layout and lab isolation in checkouts and source archives."""
from pathlib import Path, PurePosixPath
import subprocess

ROOT = Path(__file__).resolve().parents[1]
FILES = {'.gitattributes', '.gitignore', 'README.md', 'AGENTS.md', 'CLAUDE.md', 'DEVELOPMENT_HANDOFF.md', 'go.mod', 'go.sum'}
DIRECTORIES = {'.github', 'src', 'scripts', 'tests', 'docs', 'baseline', 'legacy', 'release', 'reporting'}
GENERATED = {'.git', 'build', 'dist'}
VOLUME_LAB = 'tests/volumelab'
VOLUME_PAIR = 'src/app/continuousrepl_volume'

def pair_source(path):
    return path.startswith(VOLUME_PAIR) and path.endswith('.go')

def allowed(path):
    if path.startswith('internal/'):
        return Path(path).parent == Path('internal/continuousrepl') and path.endswith('.go')
    if path.lower().startswith(VOLUME_LAB + '/'):
        # Never ship a compiled driver, scratch identity, certificate or VM
        # image in the lab sources. Keep generated WDK output outside Git.
        p = PurePosixPath(path)
        if p.parent == PurePosixPath(VOLUME_LAB):
            return p.name.endswith(('_windows.go', '_windows_test.go'))
        if p.parent == PurePosixPath(VOLUME_LAB, 'driver'):
            return p.name in {'WDK.csproj', 'packages.lock.json', 'build.ps1', 'guest.ps1', 'joint.ps1',
                              'capture.c', 'control.c', 'filter.c', 'lab.h'}
        return path == VOLUME_LAB + '/writer/Writer.cs'
    return path.split('/')[0] in DIRECTORIES or path in FILES

def violations(paths):
    return sorted(p for p in paths if not allowed(p)
                  or '__pycache__' in Path(p).parts or p.endswith('.pyc'))

def lab_header_violations(root, paths):
    # Read only the opt-in build lines. Never build or invoke the guest tests.
    bad = []
    for path in paths:
        if pair_source(path):
            expected = b'//go:build windows && amd64 && simm_repl_lab && simm_volume_lab'
        elif path.startswith(VOLUME_LAB + '/') and path.endswith('.go') and allowed(path):
            expected = b'//go:build windows && amd64 && simm_volume_lab'
        else:
            continue
        source = root / path
        if source.is_symlink() or not source.is_file():
            bad.append(path)
            continue
        with source.open('rb') as f:
            if f.readline(256).rstrip(b'\r\n') != expected:
                bad.append(path)
    return sorted(bad)

def main():
    # Tracked generated files are rejected too; ignored local build output is allowed.
    if (ROOT / '.git').exists():
        paths = subprocess.check_output(['git', 'ls-files', '-z'], cwd=ROOT).decode().split('\0')
        paths = [p for p in paths if p]
    else:
        paths = [f.relative_to(ROOT).as_posix() for f in (ROOT / VOLUME_LAB).rglob('*') if f.is_file()]
        paths.extend(f.relative_to(ROOT).as_posix() for f in ROOT.glob(VOLUME_PAIR + '*.go'))
    bad = violations(paths)
    headers = lab_header_violations(ROOT, paths)
    if headers:
        raise SystemExit('Unexpected volume lab build constraints: ' + ', '.join(headers))
    for p in ROOT.iterdir():
        if p.name in GENERATED:
            continue
        if p.name == 'internal' and p.is_dir():
            bad.extend(violations(f.relative_to(ROOT).as_posix() for f in p.rglob('*') if f.is_file()))
            continue
        if p.is_file() and p.name not in FILES or p.is_dir() and p.name not in DIRECTORIES:
            bad.append(p.name)
    if bad:
        raise SystemExit('Unexpected repository entries: ' + ', '.join(sorted(set(bad))))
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
    print('Two additional entries are allowed for CLAUDE.md and the isolated internal/continuousrepl package.')

if __name__ == '__main__':
    main()
