"""Build the local-only Windows Drive Extender using SIMM's reviewed drive code."""
import argparse
import base64
import os
from pathlib import Path
import re
import shutil
import subprocess

from build_resources import build

ROOT = Path(__file__).resolve().parents[1]
APP = ROOT / 'src' / 'app'
OUT = ROOT / 'build'
NAME = 'Extend-Windows-Drive'


def drive_page(version):
    """Use explicit shared regions so a change to the wizard reaches both apps."""
    lines = (APP / 'index.html').read_text(encoding='utf-8').splitlines()
    page = (APP / 'drive_extender.html').read_text(encoding='utf-8')
    for part in ('styles', 'dialog', 'icons', 'wizard'):
        tag = 'drive-extender:' + part
        slot = '__DRIVE_' + part.upper() + '__'
        bounds = [i for i, line in enumerate(lines) if tag in line]
        if (len(bounds) != 2 or '/' + tag not in lines[bounds[1]]
                or page.count(slot) != 1):
            raise ValueError('Missing or ambiguous shared region: ' + part)
        page = page.replace(slot, '\n'.join(lines[bounds[0] + 1:bounds[1]]))
    svg = (APP / 'assets/icons/drive-extender.svg').read_bytes()
    icon = 'data:image/svg+xml;base64,' + base64.b64encode(svg).decode('ascii')
    return page.replace('__DRIVE_VERSION__', version).replace('__DRIVE_ICON__', icon)


def main():
    args = argparse.ArgumentParser()
    args.add_argument('--page-only', action='store_true', help='prepare the browser fixture')
    args.add_argument('--tests', action='store_true', help='also build the native Windows checks')
    opts = args.parse_args()
    version = re.search(r'appVersion\s*=\s*"([^"]+)"', (APP / 'main.go').read_text(encoding='utf-8'))[1]
    OUT.mkdir(exist_ok=True)
    page = drive_page(version).encode('utf-8')
    (OUT / 'drive_page.html').write_bytes(page)
    if opts.page_only:
        return

    # Windows links every .syso in a package. Stage separate resources so a
    # parallel console build always retains its original icon and identity.
    # Copy the actual build inputs, including the already signed PS1 in release.
    # The folder has a fixed name: it is part of the linked bytes, and the same
    # source must give the same bytes so that nothing is signed twice (rule 670).
    temp = OUT / '_drive_build'
    shutil.rmtree(temp, ignore_errors=True)
    temp.mkdir()
    try:
        package = temp / 'app'
        shutil.copytree(APP, package, ignore=shutil.ignore_patterns('*.syso', '*_test.go'))
        (package / 'drive_page.html').write_bytes(page)
        icon = package / 'drive-extender.ico'
        subprocess.run(['node', ROOT / 'scripts/windows_icon.cjs',
                        APP / 'assets/icons/drive-extender.svg', icon], check=True)
        (package / 'drive_windows_amd64.syso').write_bytes(build(
            icon, version, manifest=APP / 'drive_extender.manifest', internal=NAME,
            description='Drive Extender', product='Drive Extender'))
        env = dict(os.environ, GOOS='windows', GOARCH='amd64', CGO_ENABLED='0')
        exe = OUT / (NAME + '.exe')
        subprocess.run(['go', 'build', '-buildvcs=false', '-tags=driveextender', '-trimpath',
                        '-ldflags=-s -w -H=windowsgui', '-o', exe, '.'], cwd=package, env=env, check=True)

        if opts.tests:
            shutil.copyfile(APP / 'drive_entry_windows_test.go', package / 'drive_entry_windows_test.go')
            subprocess.run(['go', 'test', '-c', '-tags=driveextender', '-trimpath',
                            '-o', OUT / 'drive.test.exe', '.'], cwd=package, env=env, check=True)

        # Validate the actual linked bytes. A renamed manager, accidental
        # console dependency or unsigned substitution of the script must fail.
        data = exe.read_bytes()
        if page not in data or (APP / 'Expand-WindowsDrive.ps1').read_bytes() not in data:
            raise ValueError('Drive Extender is missing the expected page or Windows engine')
        for marker in (b'__OPEN_DRIVE__', b'SICM_BINARY_ID|Server-Inventory-Configuration-Manager|',
                       b'update-manifest.json', b'Export-ServerInventory.ps1', b'/api/wizard-drafts',
                       b'--agent-install', b'--update-helper'):
            if marker in data:
                raise ValueError('Unexpected console content in Drive Extender: ' + marker.decode())
        print(f'Built {exe.name} {version} ({len(data):,} bytes)')
    finally:
        shutil.rmtree(temp, ignore_errors=True)


if __name__ == '__main__':
    main()
