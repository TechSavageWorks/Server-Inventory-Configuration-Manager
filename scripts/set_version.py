"""Stamp a version into the source for a rehearsal build (native-switch.yml, release.yml signed_preview).

Changes appVersion, collectorVersion and the collector's $scriptVersion (rule 2), and gives the
version release notes when it has none. Never commit the result: releases change these by hand.
"""
import pathlib,re,sys

root=pathlib.Path(__file__).resolve().parents[1]

def stamp(version):
    if not re.fullmatch(r'\d+\.\d+\.\d+',version):raise SystemExit('version must be X.Y.Z')
    main=root/'src/app/main.go';text=main.read_bytes()
    old=re.search(rb'appVersion\s*=\s*"([^"]+)"',text).group(1).decode()
    for path,names in ((main,(rb'(\bappVersion\s*=\s*")[^"]+(")',rb'(\bcollectorVersion\s*=\s*")[^"]+(")')),
                       (root/'src/app/Export-ServerInventory.ps1',(rb"(\$scriptVersion\s*=\s*')[^']+(')",))):
        data=path.read_bytes()
        for name in names:
            data,count=re.subn(name,rb'\g<1>'+version.encode()+rb'\g<2>',data,count=1)
            if count!=1:raise SystemExit(f'{path.name}: the version was not found')
        path.write_bytes(data)
    notes=root/'docs/release-notes'
    if not (notes/f'{version}.md').exists():(notes/f'{version}.md').write_bytes((notes/f'{old}.md').read_bytes())
    print(f'Source stamped {version} (was {old}).')

if __name__=='__main__':stamp(sys.argv[1])
