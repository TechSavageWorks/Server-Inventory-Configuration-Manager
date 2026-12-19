"""Interrupt an attached SQLite transaction. Use only Go-owned fixtures."""

import hashlib
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile

FILES = ("debit.db", "credit.db")
SIDES = (("main", -1), ("peer", 1))
ACCOUNTS = 32


def connect(directory):
    con = sqlite3.connect(directory / FILES[0], isolation_level=None)
    con.execute("attach ? as peer", (str(directory / FILES[1]),))
    for side, _ in SIDES:
        con.execute(f"pragma {side}.page_size=4096")
        assert con.execute(f"pragma {side}.journal_mode=delete").fetchone() == ("delete",)
        con.execute(f"pragma {side}.synchronous=full")
        con.execute(f"pragma {side}.cache_size=3")
        con.execute(f"pragma {side}.cache_spill=on")
    return con


def transfer(con, number):
    con.execute("begin immediate")
    for side, sign in SIDES:
        delta = sign * number
        con.execute(f"update {side}.accounts set balance=balance+?, marker=?",
                    (delta, bytes([number]) * 1800))
        con.execute(f"insert into {side}.events values(?,?)", (number, delta))


def verify(con, last):
    for side, sign in SIDES:
        assert con.execute(f"pragma {side}.integrity_check").fetchall() == [("ok",)]
        balances = con.execute(f"select * from {side}.accounts order by id").fetchall()
        delta = sign * last * (last + 1) // 2
        assert balances == [(i, 1000 + i + delta, bytes([last]) * 1800) for i in range(ACCOUNTS)]
        events = con.execute(f"select * from {side}.events order by id").fetchall()
        assert events == [(i, sign * i) for i in range(1, last + 1)]


def initialize():
    seed, source = Path("seed"), Path("source")
    seed.mkdir()
    source.mkdir()
    con = connect(source)
    for side, _ in SIDES:
        con.execute(f"create table {side}.accounts(id integer primary key, balance int, marker blob)")
        con.execute(f"create table {side}.events(id integer primary key, delta int)")
        con.execute("begin")
        con.executemany(f"insert into {side}.accounts values(?,?,?)",
                        ((i, 1000 + i, bytes(1800)) for i in range(ACCOUNTS)))
        con.commit()
    verify(con, 0)
    con.close()
    for db in FILES:
        shutil.copyfile(source / db, seed / db)
        (seed / (db + "-journal")).touch(exist_ok=False)
    return source


def commit_transfers(source, previous, last):
    con = connect(source)
    verify(con, previous)
    for number in range(previous + 1, last + 1):
        transfer(con, number)
        con.commit()
    verify(con, last)
    con.close()


def interrupt(source, last):
    # Hold the expected bytes independently before the interrupted write.
    before = [(source / db).read_bytes() for db in FILES]
    result = subprocess.run([sys.executable, "-I", __file__, f"write-{last + 1}"],
                            cwd=source, timeout=30)
    assert result.returncode == 42
    for db, original in zip(FILES, before):
        assert (source / db).read_bytes() != original
        journal = (source / (db + "-journal")).read_bytes()
        assert journal.startswith(bytes.fromhex("d9d505f920a163d7"))
    return b"".join(hashlib.sha256(data).digest() for data in before)


def prepare():
    source = initialize()
    commit_transfers(source, 0, 4)
    expected = Path("committed")
    expected.mkdir()
    for db in FILES:
        shutil.copyfile(source / db, expected / db)
    interrupt(source, 4)


def advance(last):
    # One writer step per reservation. Leave both journals hot until the
    # caller has read the stopped files. The next step first recovers and
    # verifies the original databases in commit_transfers.
    assert 2 <= last <= 248 and last % 2 == 0
    source = initialize() if last == 2 else Path("source")
    commit_transfers(source, last - 2, last)
    sys.stdout.buffer.write(interrupt(source, last))


def series(end):
    # Reuse both databases after each real writer exit. Only copy stopped
    # files. Recover the originals before continuing the next eight transfers.
    assert 8 <= end <= 248 and end % 8 == 0
    source = initialize()
    for last in range(8, end + 1, 8):
        commit_transfers(source, last - 8, last)
        expected = interrupt(source, last)
        stopped = Path(str(last))
        stopped.mkdir()
        for db in FILES:
            for name in (db, db + "-journal"):
                shutil.copyfile(source / name, stopped / name)
        order = FILES if last % 16 else FILES[::-1]
        assert rollback_digests(source, order) == expected
        sys.stdout.buffer.write(expected)


def rollback_digests(directory, order):
    for db in order:
        con = sqlite3.connect(directory / db)
        try:
            if con.execute("pragma integrity_check").fetchall() != [("ok",)]:
                raise sqlite3.DatabaseError("integrity check failed")
        finally:
            con.close()
    return b"".join(hashlib.sha256((directory / db).read_bytes()).digest() for db in FILES)


def recover(last):
    for order in (FILES, FILES[::-1]):
        with tempfile.TemporaryDirectory() as name:
            directory = Path(name)
            for db in FILES:
                for item in (db, db + "-journal"):
                    shutil.copyfile(item, directory / item)
            # Go compares these digests with independent pre-crash files.
            sys.stdout.buffer.write(rollback_digests(directory, order))
            for db in FILES:
                assert not (directory / (db + "-journal")).exists()
            con = connect(directory)
            verify(con, last)
            transfer(con, last + 1)
            con.commit()
            try:
                transfer(con, last + 1)
            except sqlite3.IntegrityError:
                con.rollback()
            else:
                raise AssertionError("duplicate transfer accepted")
            con.close()
            con = connect(directory)
            verify(con, last + 1)
            con.close()


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("fixture requires assertions")
    action, _, value = sys.argv[1].partition("-")
    if action == "prepare":
        prepare()
    elif action == "series":
        series(int(value))
    elif action == "advance":
        advance(int(value))
    elif action == "write":
        connection = connect(Path.cwd())
        transfer(connection, int(value or 5))
        os._exit(42)
    elif action == "probe":
        sys.stdout.buffer.write(rollback_digests(Path.cwd(), FILES))
    elif action == "recover":
        recover(int(value or 4))
    else:
        raise ValueError(action)
