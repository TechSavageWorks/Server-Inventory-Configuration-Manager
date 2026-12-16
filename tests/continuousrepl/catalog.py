"""SQLite subprocess for the portable synthetic catalog test. Run from Go."""

import hashlib
import os
from pathlib import Path
import shutil
import sqlite3
import struct
import subprocess
import sys
import tempfile

DB = "inventory.db"
WAL = DB + "-wal"


def rows(last, alternate=False):
    return [(i, 300 + 3 * i + int(alternate and i == 14)) for i in range(1, last + 1)]


def encode(entries):
    return b"".join(struct.pack(">II", *row) for row in entries)


def snapshot_events(directory, entries):
    log = encode(entries)
    for name, data in (("events", log), ("seal", hashlib.sha256(log).digest())):
        with (directory / name).open("xb") as stream:
            stream.write(data)
            stream.flush()
            os.fsync(stream.fileno())


def writer(alternate):
    con = sqlite3.connect(DB, isolation_level=None)
    assert con.execute("pragma journal_mode").fetchone() == ("wal",)
    con.execute("pragma synchronous=full")
    con.execute("pragma wal_autocheckpoint=0")
    con.execute("pragma cache_size=3")
    con.execute("pragma cache_spill=on")
    reader = sqlite3.connect(DB, isolation_level=None)
    reader.execute("begin")
    query = "select seq, units from inventory order by seq"
    assert reader.execute(query).fetchall() == rows(8)
    events = rows(24, alternate)
    for entry in events[8:]:
        con.execute("insert into inventory(seq,units) values(?,?)", entry)
    snapshot_events(Path.cwd(), events)
    con.execute("begin immediate")
    con.execute("insert into inventory values(25,0,?)", (b"u" * 49152,))
    assert con.execute("select count(*) from inventory").fetchone() == (25,)
    assert reader.execute(query).fetchall() == rows(8)
    os._exit(42)  # No rollback, close or checkpoint before process exit.


def prepare():
    seed = Path("seed")
    seed.mkdir()
    con = sqlite3.connect(seed / DB, isolation_level=None)
    con.execute("pragma page_size=4096")
    assert con.execute("pragma journal_mode=wal").fetchone() == ("wal",)
    con.execute("create table inventory(seq integer primary key, units integer not null, extra blob)")
    con.executemany("insert into inventory(seq,units) values(?,?)", rows(8))
    assert con.execute("pragma wal_checkpoint(truncate)").fetchone() == (0, 0, 0)
    con.close()
    (seed / WAL).touch()
    snapshot_events(seed, rows(8))
    for branch in ("a", "b"):
        directory = Path(branch)
        directory.mkdir()
        shutil.copyfile(seed / DB, directory / DB)
        result = subprocess.run([sys.executable, "-I", __file__, "write", branch],
                                cwd=directory, timeout=30)
        assert result.returncode == 42
        assert (directory / DB).read_bytes() == (seed / DB).read_bytes()
    print(sqlite3.sqlite_version)


def inspect(wal, advance=False):
    # SQLite may checkpoint and remove a WAL on close. Open private copies
    # without the writer's shared memory or any open writer handles.
    with tempfile.TemporaryDirectory() as name:
        directory = Path(name)
        shutil.copyfile(DB, directory / DB)
        if wal:
            (directory / WAL).write_bytes(wal)
        con = sqlite3.connect(directory / DB, isolation_level=None)
        assert con.execute("pragma integrity_check").fetchall() == [("ok",)]
        query = "select seq, units from inventory order by seq"
        entries = con.execute(query).fetchall()
        if advance:
            assert entries == rows(24)
            for entry in rows(32)[24:]:
                con.execute("insert into inventory(seq,units) values(?,?)", entry)
            try:
                con.execute("insert into inventory(seq,units) values(25,375)")
            except sqlite3.IntegrityError:
                pass
            else:
                raise AssertionError("duplicate transaction accepted")
            con.close()
            con = sqlite3.connect(directory / DB)
            assert con.execute("pragma integrity_check").fetchall() == [("ok",)]
            assert con.execute(query).fetchall() == rows(32)
        con.close()
        return entries


def advance(phase):
    # Only operate on the cooperative test writer. Stop without closing
    # to preserve each WAL state until Go reads the stopped files.
    con = sqlite3.connect(DB, isolation_level=None)
    assert con.execute("pragma journal_mode").fetchone() == ("wal",)
    con.execute("pragma wal_autocheckpoint=0")
    con.execute("pragma journal_size_limit=-1")
    con.execute("pragma synchronous=full")
    query = "select seq, units from inventory order by seq"
    assert con.execute(query).fetchall() == rows(24 if phase == "reuse" else 26)
    if phase == "reuse":
        rc, frames, copied = con.execute("pragma wal_checkpoint(restart)").fetchone()
        assert rc == 0 and frames == copied and frames > 0
        con.executemany("insert into inventory(seq,units) values(?,?)", rows(26)[24:])
    elif phase == "truncate":
        assert con.execute("pragma wal_checkpoint(truncate)").fetchone() == (0, 0, 0)
    elif phase == "absent":
        con.close()
        return
    elif phase == "recreate":
        con.execute("insert into inventory(seq,units) values(?,?)", rows(27)[-1])
    else:
        raise ValueError(phase)
    os._exit(42)


def recover(last):
    # Private copies only. A normal close can checkpoint and remove the WAL.
    con = sqlite3.connect(DB, isolation_level=None)
    assert con.execute("pragma integrity_check").fetchall() == [("ok",)]
    query = "select seq, units from inventory order by seq"
    assert con.execute(query).fetchall() == rows(last)
    entry = rows(last + 1)[-1]
    con.execute("insert into inventory(seq,units) values(?,?)", entry)
    try:
        con.execute("insert into inventory(seq,units) values(?,?)", entry)
    except sqlite3.IntegrityError:
        pass
    else:
        raise AssertionError("duplicate continuation")
    con.close()
    con = sqlite3.connect(DB)
    assert con.execute(query).fetchall() == rows(last + 1)
    assert con.execute("pragma integrity_check").fetchall() == [("ok",)]
    con.close()


def boundaries(wal):
    # Read commit markers from the replayed WAL. Test each prefix with
    # SQLite itself, including the cut one byte before every complete frame.
    page_size = int.from_bytes(wal[8:12], "big")
    frame = 24 + page_size
    assert page_size == 4096 and (len(wal) - 32) % frame == 0
    commits = [i + frame for i in range(32, len(wal), frame)
               if int.from_bytes(wal[i + 4:i + 8], "big")]
    assert len(commits) == 16 and commits[-1] < len(wal)
    assert inspect(b"") == rows(8)
    for seq, end in enumerate(commits, 9):
        assert inspect(wal[:end]) == rows(seq)
        assert inspect(wal[:end - 1]) == rows(seq - 1)
    assert inspect(wal[:-1]) == rows(24)
    inspect(wal, advance=True)
    print(len(commits), "commits,", (len(wal) - commits[-1]) // frame, "uncommitted frames")


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("fixture requires assertions")
    action = sys.argv[1]
    if action == "prepare":
        prepare()
    elif action.startswith("advance-"):
        phase = action.split("-", 1)[1]
        result = subprocess.run([sys.executable, "-I", __file__, "checkpoint", phase], timeout=30)
        assert result.returncode == (0 if phase == "absent" else 42)
    elif action == "checkpoint":
        advance(sys.argv[2])
    elif action.startswith("recover-"):
        recover(int(action.split("-", 1)[1]))
    elif action == "write":
        writer(sys.argv[2] == "b")
    elif action == "read":
        sys.stdout.buffer.write(encode(inspect(Path(WAL).read_bytes())))
    elif action == "boundaries":
        boundaries(Path(WAL).read_bytes())
    else:
        raise ValueError(action)
