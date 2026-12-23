"""Build Drive Toolkit (rule 440), a small separate program from SIMM's drive code."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
from datetime import datetime, timezone

from build_resources import build

ROOT = Path(__file__).resolve().parents[1]
APP = ROOT / 'src' / 'app'
OUT = ROOT / 'build'
NAME = 'Drive-Toolkit'
RELEASES = 'https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/'


def release_files(version, exe):
    """Write the release's files to dist/drive-toolkit, from the signed program."""
    out = ROOT / 'dist' / 'drive-toolkit'
    shutil.rmtree(out, ignore_errors=True)
    out.mkdir(parents=True)
    name, data, tag = NAME + '.exe', Path(exe).read_bytes(), 'drive-toolkit-v' + version
    notes = [re.sub(r'^- +', '', line).strip() for line in
             (ROOT / f'docs/drive-toolkit/{version}.md').read_text(encoding='utf-8').splitlines() if line.startswith('- ')]
    # The update window shows them as plain text.
    if not 1 <= len(notes) <= 8 or any(re.search(r'\*\*|`|\]\(', note) for note in notes):
        raise ValueError('The release notes need one to eight plain bullets')
    digest = hashlib.sha256(data).hexdigest()
    (out / name).write_bytes(data)
    (out / (name + '.sha256.txt')).write_text(f'{digest}  {name}\n', encoding='ascii')
    (out / 'update-manifest.json').write_text(json.dumps({
        'schema_version': 1, 'app_id': NAME, 'version': version,
        'published_at': datetime.now(timezone.utc).isoformat(timespec='seconds').replace('+00:00', 'Z'),
        'release_url': RELEASES + 'tag/' + tag, 'notes': notes, 'details': [], 'read_more': False,
        'asset': {'name': name, 'url': f'{RELEASES}download/{tag}/{name}', 'sha256': digest, 'size': len(data)},
    }, indent=2), encoding='utf-8')
    print(f'Release files for {tag}: SHA-256 {digest}')


def main():
    args = argparse.ArgumentParser()
    args.add_argument('--tests', action='store_true', help='also build the native Windows checks')
    args.add_argument('--version', default=(ROOT / 'release/DRIVE_TOOLKIT').read_text(encoding='utf-8').strip(),
                      help='build another version, to test an update from it')
    args.add_argument('--output', default=OUT / (NAME + '.exe'), type=Path)
    args.add_argument('--release', type=Path, metavar='EXE', help='only write the release files for this signed program')
    opts = args.parse_args()
    version = opts.version
    if not re.fullmatch(r'\d+\.\d+\.\d+', version):
        raise ValueError('Not a version: ' + version)
    if opts.release:
        return release_files(version, opts.release)
    OUT.mkdir(exist_ok=True)
    env = dict(os.environ, GOOS='windows', GOARCH='amd64', CGO_ENABLED='0')
    # Windows links every .syso in a package, so this program gets a package
    # folder of its own. The native toolkit stays where it is.
    with tempfile.TemporaryDirectory(dir=OUT, prefix='_toolkit_') as temp:
        package = Path(temp) / 'app'
        shutil.copytree(APP, package, ignore=lambda folder, names: [
            n for n in names if n.endswith('.syso') or (Path(folder) == APP and n in ('nativeui', 'testdata'))
            or (n.endswith('_test.go') and not n.startswith('drive_move'))])
        # The program has its own version, apart from the main application's.
        main_go = (package / 'main.go').read_text(encoding='utf-8')
        main_go, found = re.subn(r'(appVersion\s*=\s*")[^"]+"', rf'\g<1>{version}"', main_go)
        if found != 1:
            raise ValueError('appVersion was not found in main.go')
        (package / 'main.go').write_text(main_go, encoding='utf-8')
        icon = package / 'drive-toolkit.ico'
        subprocess.run(['node', ROOT / 'scripts/windows_icon.cjs', APP / 'assets/icons/drive-toolkit.svg', icon], check=True)
        (package / 'toolkit_windows_amd64.syso').write_bytes(build(
            icon, version, manifest=APP / 'drive_toolkit.manifest', internal=NAME,
            description='Drive Toolkit', product='Drive Toolkit'))
        exe = opts.output.resolve()
        subprocess.run(['go', 'build', '-tags=drivetoolkit', '-trimpath', '-ldflags=-s -w -H=windowsgui', '-o', exe, '.'],
                       cwd=package, env=env, check=True)
        if opts.tests:
            subprocess.run(['go', 'test', '-c', '-tags=drivetoolkit', '-trimpath', '-o', OUT / 'drive-toolkit.test.exe', '.'],
                           cwd=package, env=env, check=True)
    data = exe.read_bytes()
    for script in ('Move-WindowsDrive.ps1', 'Expand-WindowsDrive.ps1'):
        if (APP / script).read_bytes() not in data:
            raise ValueError('Drive Toolkit is missing ' + script)
    if b'Export-ServerInventory.ps1' in data:
        raise ValueError('Unexpected console content in Drive Toolkit')
    if f'SICM_BINARY_ID|{NAME}|{version}|'.encode() not in data:
        raise ValueError('Drive Toolkit is missing its identity')
    print(f'Built {exe.name} {version} ({len(data):,} bytes)')


if __name__ == '__main__':
    main()
