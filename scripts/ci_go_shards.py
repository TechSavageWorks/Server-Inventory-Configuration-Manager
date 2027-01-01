"""Split the Windows Go tests across CI machines (AGENTS.md rule 85).

  ci_go_shards.py pick --list tests.txt --shard 2/4
      prints the -test.run pattern for shard 2 of 4. tests.txt is the output of
      `<package>.test.exe -test.list .`. Every test lands in exactly one shard:
      the shards are filled longest first from scripts/ci-go-test-times.json,
      and a test missing from that file counts as one second.
  ci_go_shards.py times go-test-results.txt
      rewrites scripts/ci-go-test-times.json from a `go test -v` log (UTF-8 or
      the UTF-16 that PowerShell's Tee-Object writes).
"""
import argparse
import json
import os
import re
import sys
from pathlib import Path

TIMES = Path(__file__).with_name('ci-go-test-times.json')
DEFAULT_SECONDS = 1.0


def read_text(path):
    data = Path(path).read_bytes()
    if data[:2] in (b'\xff\xfe', b'\xfe\xff'):
        return data.decode('utf-16')
    return data.decode('utf-8-sig', 'replace')


def test_names(text):
    names = [line.strip().lstrip('\ufeff') for line in text.splitlines()]
    return sorted({n for n in names if re.fullmatch(r'(Test|Example|Fuzz)\w*', n)})


def shards(names, count, times):
    bins = [[0.0, i, []] for i in range(count)]
    for name in sorted(names, key=lambda n: (-times.get(n, DEFAULT_SECONDS), n)):
        target = min(bins, key=lambda b: (b[0], b[1]))
        target[0] += times.get(name, DEFAULT_SECONDS)
        target[2].append(name)
    return [sorted(b[2]) for b in bins]


def grouped(names):
    # Shared beginnings are written once: Windows takes at most 32,767
    # characters in one command line, and a shard's names add up to more.
    parts = []
    names = sorted(names)
    while names:
        first = names[0]
        if first == '':
            parts.append('')
            names = names[1:]
            continue
        group = [n for n in names if n[:1] == first[0]]
        names = names[len(group):]
        prefix = os.path.commonprefix(group)
        rest = [n[len(prefix):] for n in group]
        parts.append(prefix + (grouped(rest) if len(rest) > 1 else rest[0]))
    return '(' + '|'.join(parts) + ')'


def beginnings(names, others):
    # As much of each name as no test of another shard begins with; a name that
    # another shard's test continues is written whole, with its end.
    taken = {n[:i] for n in others for i in range(1, len(n) + 1)}
    return {next((n[:i] for i in range(1, len(n) + 1) if n[:i] not in taken), n + '$') for n in names}


def pattern(names, every=()):
    # every is the whole list that names is a part of.
    # An empty shard matches nothing rather than everything.
    if not names:
        return '^$'
    return '^' + grouped(beginnings(names, set(every) - set(names)) if every else {n + '$' for n in names})


def main():
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest='command', required=True)
    pick = sub.add_parser('pick')
    pick.add_argument('--list', required=True)
    pick.add_argument('--shard', required=True)
    pick.add_argument('--show', action='store_true', help='print the shard sizes to stderr')
    update = sub.add_parser('times')
    update.add_argument('log')
    args = parser.parse_args()
    if args.command == 'times':
        found = {}
        for match in re.finditer(r'^--- (?:PASS|FAIL|SKIP): (\w+) \(([0-9.]+)s\)', read_text(args.log), re.M):
            found[match.group(1)] = round(float(match.group(2)), 2)
        if not found:
            raise SystemExit('No top-level test times in ' + args.log)
        TIMES.write_text(json.dumps(dict(sorted(found.items())), indent=0) + '\n', encoding='utf-8')
        print(f'{len(found)} test times written to {TIMES}')
        return
    match = re.fullmatch(r'(\d+)/(\d+)', args.shard)
    if not match or not 1 <= int(match.group(1)) <= int(match.group(2)):
        raise SystemExit('--shard must be i/n with 1 <= i <= n')
    index, count = int(match.group(1)), int(match.group(2))
    names = test_names(read_text(args.list))
    if not names:
        raise SystemExit('No tests listed in ' + args.list)
    times = json.loads(TIMES.read_text(encoding='utf-8')) if TIMES.exists() else {}
    split = shards(names, count, times)
    assert sorted(n for s in split for n in s) == names, 'every test must land in exactly one shard'
    if args.show:
        for i, s in enumerate(split, 1):
            print(f'shard {i}: {len(s)} tests, about {sum(times.get(n, DEFAULT_SECONDS) for n in s):.0f}s', file=sys.stderr)
    print(pattern(split[index - 1], names))


if __name__ == '__main__':
    main()
