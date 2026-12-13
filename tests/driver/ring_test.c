/*
 * Runs simmcap.sys's ring code (src/driver/simmcap/simmcap_ring.h) on the
 * build machine against a simple model: random record sizes, partial reads,
 * acknowledgments and reader reopens, including wraps that leave a PAD record
 * or a tail shorter than a header. Built and run by tests/test_driver_ring.py.
 */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef uint8_t UCHAR, *PUCHAR;
typedef uint16_t USHORT;
typedef uint32_t ULONG;
typedef uint64_t ULONGLONG;
typedef size_t SIZE_T;
typedef void VOID;
#define RtlZeroMemory(p, n) memset((p), 0, (n))
#define RtlCopyMemory(d, s, n) memcpy((d), (s), (n))
#define CTL_CODE(t, f, m, a) (((t) << 16) | ((a) << 14) | ((f) << 2) | (m))
#define METHOD_BUFFERED 0
#define METHOD_OUT_DIRECT 2
#define FILE_READ_ACCESS 1
#define FILE_WRITE_ACCESS 2
#define SIMMCAP_RING_LOCK int
#include "simmcap_abi.h"
#include "simmcap_ring.h"

#define FAIL(...) do { fprintf(stderr, __VA_ARGS__); fputc('\n', stderr); exit(1); } while (0)

static ULONGLONG next_seq;

/* RingAppend without the locks and the volume bookkeeping. */
static ULONGLONG append(SIMMCAP_RING *r, ULONG bytes)
{
    SIMMCAP_RECORD *rec = RingReserve(r, SIMMCAP_ALIGN8(SIMMCAP_HEADER + bytes));
    if (!rec) return 0;
    ULONGLONG seq = ++r->NextSequence;
    next_seq = seq;
    FillHeader(rec, SIMMCAP_RECORD_WRITE, 1, bytes, seq, seq * 4096, bytes, 0);
    for (ULONG i = 0; i < bytes; i++) ((PUCHAR)(rec + 1))[i] = (UCHAR)(seq * 31 + i);
    return seq;
}

/* Checks a READ result and returns the last sequence in it. */
static ULONGLONG check(PUCHAR buf, SIZE_T used, ULONGLONG expect)
{
    SIZE_T at = 0;
    while (at < used) {
        SIMMCAP_RECORD *rec = (SIMMCAP_RECORD *)(buf + at);
        if (rec->Magic != SIMMCAP_RECORD_MAGIC) FAIL("bad magic at %zu", at);
        if (rec->Type != SIMMCAP_RECORD_WRITE) FAIL("delivered type %u", rec->Type);
        if (rec->Sequence != expect) FAIL("sequence %llu, want %llu", (unsigned long long)rec->Sequence, (unsigned long long)expect);
        for (ULONG i = 0; i < rec->DataBytes; i++)
            if (((PUCHAR)(rec + 1))[i] != (UCHAR)(rec->Sequence * 31 + i)) FAIL("data of %llu", (unsigned long long)expect);
        at += SIMMCAP_ALIGN8(SIMMCAP_HEADER + rec->DataBytes);
        expect++;
    }
    if (at != used) FAIL("record crossed the end of the read");
    return expect - 1;
}

static void invariants(const SIMMCAP_RING *r)
{
    if (!(r->Free <= r->Read && r->Read <= r->Head)) FAIL("positions out of order");
    if (r->Head - r->Free > r->Size) FAIL("ring over capacity");
}

int main(void)
{
    static UCHAR out[1 << 16];
    for (int round = 0; round < 200; round++) {
        srand(909 + round);
        SIMMCAP_RING r;
        memset(&r, 0, sizeof(r));
        r.Size = 8 * (512 + (ULONGLONG)(rand() % 4096)); /* 4 KB to 36 KB, not a power of two */
        r.Buffer = malloc((size_t)r.Size);
        next_seq = 0;
        ULONGLONG acked = 0, delivered = 0, full = 0;
        for (int step = 0; step < 20000; step++) {
            int op = rand() % 10;
            if (op < 6) {
                ULONG bytes = (ULONG)(rand() % 3 == 0 ? rand() % 9 : rand() % 2048);
                ULONGLONG before = r.Head - r.Free;
                if (append(&r, bytes) == 0) {
                    full++;
                    if (before + SIMMCAP_ALIGN8(SIMMCAP_HEADER + bytes) <= r.Size - RingTail(&r, r.Head) && RingTail(&r, r.Head) >= SIMMCAP_ALIGN8(SIMMCAP_HEADER + bytes))
                        FAIL("refused a record that fit");
                }
            } else if (op < 8) {
                SIZE_T room = (SIZE_T)(64 + rand() % 8192);
                SIZE_T used = RingCopyOut(&r, out, room);
                if (used > room) FAIL("read past the buffer");
                if (used) delivered = check(out, used, delivered + 1);
            } else if (op < 9) {
                if (delivered > acked) {
                    acked += 1 + (ULONGLONG)rand() % (delivered - acked);
                    RingAcknowledge(&r, acked);
                    if (r.AckedSequence != acked) FAIL("acked %llu", (unsigned long long)r.AckedSequence);
                }
            } else {
                r.Read = r.Free; /* the agent reopened the control device */
                delivered = acked;
            }
            invariants(&r);
        }
        /* Drain: everything appended arrives once, in order, after the last ack. */
        SIZE_T used;
        while ((used = RingCopyOut(&r, out, sizeof(out))) != 0) delivered = check(out, used, delivered + 1);
        if (delivered != next_seq) FAIL("delivered %llu of %llu", (unsigned long long)delivered, (unsigned long long)next_seq);
        RingAcknowledge(&r, delivered);
        if (r.Free != r.Head) FAIL("ring not empty after the final ack");
        if (full == 0) FAIL("round %d never filled the ring", round);
        free(r.Buffer);
    }
    puts("ring ok: 200 rounds");
    return 0;
}
