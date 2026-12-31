#!/usr/bin/env python3
"""Find copies that are already signed, so nothing is signed twice (rule 670).

scripts KEEP [--published EXE] [--more FOLDER ...]
    Fills KEEP with signed copies of today's embedded scripts that it lacks:
    first from other kept folders, then from a published application, which
    embeds every script exactly as it was signed.
program UNSIGNED KEPT OUT
    Copies KEPT to OUT when it is UNSIGNED plus a signature and nothing else.

It only finds copies. The release checks each signature before it uses one.
"""
import argparse
import hashlib
import re
import struct
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BLOCK = re.compile(
    rb"(\r\n)?# SIG # Begin signature block\r\n(# [A-Za-z0-9+/=]+\r\n)+# SIG # End signature block\r\n"
)


def script_names(root=ROOT):
    text = (root / "scripts/Restore-SignedScripts.ps1").read_text(encoding="utf-8")
    body = text.split("function Get-ReleaseScriptNames {", 1)[1].split("\n}", 1)[0]
    names = re.findall(r"'([^']+\.(?:ps1|psm1|psd1))'", body)
    if not names:
        raise SystemExit("No script names found in Restore-SignedScripts.ps1")
    return names


def signed_in(data, source):
    """The source with its signature block as embedded in data, or None."""
    at = data.find(source)
    while at >= 0:
        block = BLOCK.match(data, at + len(source))
        if block:
            return data[at : block.end()]
        at = data.find(source, at + 1)
    return None


def collect_scripts(keep, published=None, more=(), sources=ROOT / "src/app", names=None):
    keep = Path(keep)
    keep.mkdir(parents=True, exist_ok=True)
    data, found, missing = None, [], []
    for name in names or script_names():
        source = (Path(sources) / name).read_bytes()
        kept = f"{name}.{hashlib.sha256(source).hexdigest().upper()}"
        if (keep / kept).is_file():
            continue
        copy = None
        for folder in more:
            for path in Path(folder).rglob(kept):
                copy = signed_in(path.read_bytes(), source)
                if copy:
                    break
            if copy:
                break
        if not copy and published and Path(published).is_file():
            if data is None:
                data = Path(published).read_bytes()
            copy = signed_in(data, source)
        if copy:
            (keep / kept).write_bytes(copy)
            found.append(name)
        else:
            missing.append(name)
    return found, missing


def without_signature(data):
    """A program's bytes without its signature and checksum, and whether it had one."""
    if data[:2] != b"MZ":
        raise ValueError("not a program")
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    if data[pe : pe + 4] != b"PE\0\0":
        raise ValueError("not a program")
    optional = pe + 24
    directories = {0x10B: 96, 0x20B: 112}[struct.unpack_from("<H", data, optional)[0]]
    entry = optional + directories + 4 * 8
    offset, size = struct.unpack_from("<II", data, entry)
    body = bytearray(data)
    if offset:
        if offset + size != len(data):
            raise ValueError("something follows the signature")
        del body[offset:]
    body[optional + 64 : optional + 68] = bytes(4)
    body[entry : entry + 8] = bytes(8)
    return bytes(body), bool(offset)


def same_program(unsigned, signed):
    plain, had = without_signature(unsigned)
    body, has = without_signature(signed)
    if had or not has:
        return False
    # Signing fills the file up to a multiple of 8 bytes first.
    return body == plain + bytes(-len(plain) % 8)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    scripts = commands.add_parser("scripts")
    scripts.add_argument("keep")
    scripts.add_argument("--published")
    scripts.add_argument("--more", nargs="*", default=[])
    program = commands.add_parser("program")
    program.add_argument("unsigned")
    program.add_argument("kept")
    program.add_argument("out")
    args = parser.parse_args()
    if args.command == "scripts":
        found, missing = collect_scripts(args.keep, args.published, args.more)
        print(f"Signed copies found: {len(found)}. Still without one: {len(missing)} {', '.join(missing)}".rstrip())
        return 0
    kept = Path(args.kept)
    if not kept.is_file():
        print("No signed copy of this program is kept.")
        return 1
    data = kept.read_bytes()
    if not same_program(Path(args.unsigned).read_bytes(), data):
        print("The kept copy is another program.")
        return 1
    Path(args.out).write_bytes(data)
    return 0


if __name__ == "__main__":
    sys.exit(main())
