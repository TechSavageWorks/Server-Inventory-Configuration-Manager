"""Build Drive Toolkit (rule 440), a small separate program from SIMM's drive code."""
import argparse
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

from build_resources import build

ROOT = Path(__file__).resolve().parents[1]
APP = ROOT / 'src' / 'app'
OUT = ROOT / 'build'
NAME = 'Drive-Toolkit'


def main():
    args = argparse.ArgumentParser()
    args.add_argument('--tests', action='store_true', help='also build the native Windows checks')
    opts = args.parse_args()
    version = re.search(r'appVersion\s*=\s*"([^"]+)"', (APP / 'main.go').read_text(encoding='utf-8'))[1]
    OUT.mkdir(exist_ok=True)
    env = dict(os.environ, GOOS='windows', GOARCH='amd64', CGO_ENABLED='0')
    # Windows links every .syso in a package, so this program gets a package
    # folder of its own. The native toolkit stays where it is.
    with tempfile.TemporaryDirectory(dir=OUT, prefix='_toolkit_') as temp:
        package = Path(temp) / 'app'
        shutil.copytree(APP, package, ignore=lambda folder, names: [
            n for n in names if n.endswith('.syso') or (Path(folder) == APP and n in ('nativeui', 'testdata'))
            or (n.endswith('_test.go') and not n.startswith('drive_move'))])
        icon = package / 'drive-toolkit.ico'
        subprocess.run(['node', ROOT / 'scripts/windows_icon.cjs', APP / 'assets/icons/drive-toolkit.svg', icon], check=True)
        (package / 'toolkit_windows_amd64.syso').write_bytes(build(
            icon, version, manifest=APP / 'drive_toolkit.manifest', internal=NAME,
            description='Drive Toolkit', product='Drive Toolkit'))
        exe = OUT / (NAME + '.exe')
        subprocess.run(['go', 'build', '-tags=drivetoolkit', '-trimpath', '-ldflags=-s -w -H=windowsgui', '-o', exe, '.'],
                       cwd=package, env=env, check=True)
        if opts.tests:
            subprocess.run(['go', 'test', '-c', '-tags=drivetoolkit', '-trimpath', '-o', OUT / 'drive-toolkit.test.exe', '.'],
                           cwd=package, env=env, check=True)
    data = exe.read_bytes()
    for script in ('Move-WindowsDrive.ps1', 'Expand-WindowsDrive.ps1'):
        if (APP / script).read_bytes() not in data:
            raise ValueError('Drive Toolkit is missing ' + script)
    for marker in (b'update-manifest.json', b'Export-ServerInventory.ps1', b'--update-helper'):
        if marker in data:
            raise ValueError('Unexpected console content in Drive Toolkit: ' + marker.decode())
    print(f'Built {exe.name} {version} ({len(data):,} bytes)')


if __name__ == '__main__':
    main()
