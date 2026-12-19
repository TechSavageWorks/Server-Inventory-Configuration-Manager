"""Stopped SQLite writer and recovery copies. Run only from the Go fixture."""

from concurrent.futures import ThreadPoolExecutor
import hashlib
import os
from pathlib import Path
import sqlite3
import struct
import subprocess
import sys
import threading


DB = Path("stock.db")
WAL = Path("stock.db-wal")
PAGE_SIZE = 4096


def connection():
    con = sqlite3.connect(DB, timeout=10, isolation_level=None)
    con.execute("pragma foreign_keys=on")
    con.execute("pragma synchronous=full")
    con.execute("pragma wal_autocheckpoint=0")
    return con


def initialize(size):
    assert not DB.exists()
    con = connection()
    con.execute(f"pragma page_size={PAGE_SIZE}")
    assert con.execute("pragma journal_mode=wal").fetchone() == ("wal",)
    con.execute("create table stock(id integer primary key, units integer check(units>=0), marker blob)")
    con.execute("create table movements(seq integer primary key, src integer references stock, "
                "dst integer references stock, amount integer)")
    con.execute("begin")
    con.executemany("insert into stock values(?,?,?)",
                    ((i, 100000 + i, struct.pack(">I", i) * 128) for i in range(size)))
    con.commit()
    con.close()
    assert not WAL.exists()


def move(con, size, seq):
    src = seq * 197 % size
    dst = (src + size // 2) % size
    amount = seq % 19 + 1
    con.execute("update stock set units=units-? where id=?", (amount, src))
    con.execute("update stock set units=units+? where id=?", (amount, dst))
    con.execute("insert into movements values(?,?,?,?)", (seq, src, dst, amount))


def count(con):
    return con.execute("select count(*) from movements").fetchone()[0]


def interrupt(previous, last):
    reader = connection()
    reader.execute("begin")
    assert count(reader) == previous
    size = reader.execute("select count(*) from stock").fetchone()[0]
    ready = threading.Barrier(2, timeout=10)
    held, contended = threading.Event(), threading.Event()

    def write(lane):
        con = connection()
        ready.wait()
        if lane == 0:
            con.execute("begin immediate")
            held.set()
            assert contended.wait(10)
        else:
            assert held.wait(10)
            con.execute("pragma busy_timeout=0")
            try:
                con.execute("begin immediate")
            except sqlite3.OperationalError as err:
                assert "locked" in str(err)
            else:
                raise AssertionError("second concurrent writer acquired the lock")
            finally:
                contended.set()
            con.execute("pragma busy_timeout=10000")
        for seq in range(previous + 1 + lane, last + 1, 2):
            if not con.in_transaction:
                con.execute("begin immediate")
            move(con, size, seq)
            con.commit()
        con.close()

    with ThreadPoolExecutor(max_workers=2) as pool:
        writers = [pool.submit(write, i) for i in range(2)]
        for future in writers:
            future.result(timeout=30)
    pending = connection()
    assert count(pending) == last and count(reader) == previous
    pending.execute("pragma cache_size=3")
    pending.execute("pragma cache_spill=on")
    pending.execute("begin immediate")
    move(pending, size, last + 1)
    pending.execute("update stock set marker=zeroblob(65536) where id=0")
    assert count(pending) == last + 1 and count(reader) == previous
    os._exit(42)  # No close, rollback or checkpoint of the uncommitted move.


def digest(con):
    assert con.execute("pragma integrity_check").fetchall() == [("ok",)]
    assert con.execute("pragma foreign_key_check").fetchall() == []
    h = hashlib.sha256()
    for number, units, marker in con.execute("select * from stock order by id"):
        h.update(struct.pack(">III", number, units, len(marker)))
        h.update(marker)
    for event in con.execute("select * from movements order by seq"):
        h.update(struct.pack(">IIII", *event))
    return h.digest()


def recover():
    # Operates only on copies without shared memory. Go independently
    # calculates both digests, including every balance, marker and event.
    con = connection()
    first = digest(con)
    size = con.execute("select count(*) from stock").fetchone()[0]
    seq = count(con) + 1
    con.execute("begin immediate")
    move(con, size, seq)
    con.commit()
    con.execute("begin immediate")
    try:
        move(con, size, seq)
    except sqlite3.IntegrityError:
        con.rollback()
    else:
        raise AssertionError("accepted a duplicate continuation")
    con.close()
    con = connection()
    second = digest(con)
    con.close()
    sys.stdout.buffer.write(first + second)


def capture(action):
    if action.startswith("init-"):
        initialize(int(action.split("-")[1]))
    elif action.startswith("write-") or action == "truncate":
        child = subprocess.run([sys.executable, "-I", __file__, "worker", action], timeout=60)
        assert child.returncode == 42
    elif action in ("close", "compact"):
        con = connection()
        count(con)
        if action == "compact":
            con.execute("update stock set marker=substr(marker,1,128)")
            con.execute("vacuum")
        con.close()
        assert not WAL.exists()
    else:
        raise ValueError(action)
    # One complete read by the stopped writer. The Go test takes another
    # independent reading before it signs the proposed replacement.
    main = DB.read_bytes()
    wal = WAL.read_bytes() if WAL.exists() else None
    sys.stdout.buffer.write(struct.pack(">Ii", len(main), -1 if wal is None else len(wal)))
    sys.stdout.buffer.write(main)
    if wal is not None:
        sys.stdout.buffer.write(wal)


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("fixture requires assertions")
    action = sys.argv[1]
    if action == "worker":
        if sys.argv[2] == "truncate":
            db = connection()
            assert db.execute("pragma wal_checkpoint(truncate)").fetchone() == (0, 0, 0)
            os._exit(42)
        _, before, after = sys.argv[2].split("-")
        interrupt(int(before), int(after))
    elif action == "recover":
        recover()
    else:
        capture(action)
