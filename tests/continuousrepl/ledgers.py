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


def prepare():
    seed, source, expected = Path("seed"), Path("source"), Path("committed")
    for directory in (seed, source, expected):
        directory.mkdir()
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
    con = connect(source)
    for number in range(1, 5):
        transfer(con, number)
        con.commit()
    verify(con, 4)
    con.close()
    for db in FILES:
        shutil.copyfile(source / db, expected / db)
    result = subprocess.run([sys.executable, "-I", __file__, "write"], cwd=source, timeout=30)
    assert result.returncode == 42
    for db in FILES:
        assert (source / db).read_bytes() != (expected / db).read_bytes()
        journal = (source / (db + "-journal")).read_bytes()
        assert journal.startswith(bytes.fromhex("d9d505f920a163d7"))
        (seed / (db + "-journal")).touch(exist_ok=False)


def rollback_digests(directory, order):
    for db in order:
        con = sqlite3.connect(directory / db)
        try:
            if con.execute("pragma integrity_check").fetchall() != [("ok",)]:
                raise sqlite3.DatabaseError("integrity check failed")
        finally:
            con.close()
    return b"".join(hashlib.sha256((directory / db).read_bytes()).digest() for db in FILES)


def recover():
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
            verify(con, 4)
            transfer(con, 5)
            con.commit()
            try:
                transfer(con, 5)
            except sqlite3.IntegrityError:
                con.rollback()
            else:
                raise AssertionError("duplicate transfer accepted")
            con.close()
            con = connect(directory)
            verify(con, 5)
            con.close()


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("fixture requires assertions")
    action = sys.argv[1]
    if action == "prepare":
        prepare()
    elif action == "write":
        connection = connect(Path.cwd())
        transfer(connection, 5)
        os._exit(42)
    elif action == "probe":
        sys.stdout.buffer.write(rollback_digests(Path.cwd(), FILES))
    elif action == "recover":
        recover()
    else:
        raise ValueError(action)
