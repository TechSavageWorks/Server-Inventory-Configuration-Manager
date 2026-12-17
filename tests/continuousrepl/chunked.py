"""Measure a stopped SQLite inventory with bounded independent reads."""

import hashlib
import os
from pathlib import Path
import runpy
import struct
import subprocess
import sys


WRITER = Path(__file__).with_name("changing.py")
FIXTURE = runpy.run_path(str(WRITER))
BLOCK = 1024 * 1024


def stop(action):
    if action.startswith("init-"):
        FIXTURE["initialize"](int(action.split("-")[1]))
    elif action.startswith("write-") or action == "truncate":
        child = subprocess.run([sys.executable, "-I", str(WRITER), "worker", action], timeout=60)
        assert child.returncode == 42
    elif action in ("close", "compact"):
        con = FIXTURE["connection"]()
        FIXTURE["count"](con)
        if action == "compact":
            con.execute("update stock set marker=substr(marker,1,128)")
            con.execute("vacuum")
        con.close()
        assert not FIXTURE["WAL"].exists()
    else:
        raise ValueError(action)


def inventory(path):
    if not path.exists():
        return struct.pack(">q", -1)
    with path.open("rb") as f:
        size = os.fstat(f.fileno()).st_size
        assert 0 <= size <= 256 * BLOCK
        record = bytearray(struct.pack(">q", size))
        for offset in range(0, size, BLOCK):
            data = f.read(BLOCK)
            assert len(data) == min(size - offset, BLOCK)
            record.extend(hashlib.sha256(data).digest())
        assert not f.read(1)
        return record


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("fixture requires assertions")
    stop(sys.argv[1])
    # The Go observer opens and measures both files separately. Do not
    # reopen the original database through SQLite after the stopped read.
    for member in (FIXTURE["DB"], FIXTURE["WAL"]):
        sys.stdout.buffer.write(inventory(member))
