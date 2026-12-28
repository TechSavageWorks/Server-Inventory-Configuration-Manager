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

/*
 * A write larger than one record arrives as consecutive WRITE records with
 * its own data, all or none (RingAppendWrite): a write that does not fit
 * leaves the ring exactly as it was, even when it would have wrapped.
 */
static void split_writes(void)
{
    const ULONGLONG max = SIMMCAP_MAX_RECORD_DATA;
    SIMMCAP_RING r;
    memset(&r, 0, sizeof(r));
    r.Size = SIMMCAP_ALIGN8(3 * (SIMMCAP_HEADER + max) + 4096);
    r.Buffer = malloc((size_t)r.Size);
    SIZE_T room = (SIZE_T)(SIMMCAP_HEADER + max) * 3;
    PUCHAR out = malloc(room);
    PUCHAR data = malloc((size_t)(3 * max));
    for (ULONGLONG i = 0; i < 3 * max; i++) data[i] = (UCHAR)(i * 7 + 3);
    if (!r.Buffer || !out || !data) FAIL("no memory");

    /* 2.5 records' worth: three pieces with consecutive sequences and offsets. */
    ULONGLONG length = 2 * max + max / 2, offset = 1ull << 30;
    /* The data comes as an MDL chain of uneven pieces, one boundary inside a record. */
    SIMMCAP_SEGMENT segs[3] = {{data, 1000003}, {data + 1000003, max * 2 - 1000003 + 17}, {data + max * 2 + 17, length}};
    segs[2].Bytes = length - segs[0].Bytes - segs[1].Bytes;
    ULONGLONG first = RingAppendWrite(&r, 7, offset, segs, 3, length);
    if (first != 1 || r.NextSequence != 3) FAIL("split write took sequences %llu..%llu", (unsigned long long)first, (unsigned long long)r.NextSequence);
    SIZE_T used = RingCopyOut(&r, out, room), at = 0;
    ULONGLONG done = 0, seq = first;
    while (at < used) {
        SIMMCAP_RECORD *rec = (SIMMCAP_RECORD *)(out + at);
        if (rec->Type != SIMMCAP_RECORD_WRITE || rec->VolumeId != 7) FAIL("piece type %u volume %u", rec->Type, rec->VolumeId);
        if (rec->Sequence != seq++) FAIL("piece sequence %llu", (unsigned long long)rec->Sequence);
        if (rec->Offset != offset + done || rec->Length != rec->DataBytes || rec->DataBytes > max) FAIL("piece at %llu", (unsigned long long)rec->Offset);
        if (memcmp(rec + 1, data + done, rec->DataBytes) != 0) FAIL("piece data at %llu", (unsigned long long)done);
        done += rec->DataBytes;
        at += SIMMCAP_ALIGN8(SIMMCAP_HEADER + rec->DataBytes);
    }
    if (done != length || seq != 4) FAIL("delivered %llu of %llu bytes", (unsigned long long)done, (unsigned long long)length);
    RingAcknowledge(&r, 3);

    /* Head now sits past the start of the buffer, so a full-size write must wrap
       and fail: the ring, its sequence and what it delivers stay unchanged. */
    next_seq = r.NextSequence;
    if (append(&r, 1000) == 0) FAIL("small record refused");
    ULONGLONG head = r.Head, nextSequence = r.NextSequence, read = r.Read;
    SIMMCAP_SEGMENT all = {data, 3 * max};
    if (RingAppendWrite(&r, 7, 0, &all, 1, 3 * max) != 0) FAIL("a write larger than the free space was taken");
    if (r.Head != head || r.NextSequence != nextSequence || r.Read != read) FAIL("a refused write changed the ring");
    if (append(&r, 64) == 0) FAIL("ring unusable after a refused write");
    used = RingCopyOut(&r, out, room);
    if (check(out, used, nextSequence) != next_seq) FAIL("records after a refused write");
    if (RingAppendWrite(&r, 7, 0, &all, 1, 0) != 0) FAIL("an empty write took a record");
    /* Segments that hold less than the write: nothing is delivered. */
    head = r.Head; nextSequence = r.NextSequence; read = r.Read;
    SIMMCAP_SEGMENT shortSeg = {data, 1000};
    if (RingAppendWrite(&r, 7, 0, &shortSeg, 1, 5000) != 0) FAIL("a short buffer was taken");
    if (r.Head != head || r.NextSequence != nextSequence || r.Read != read) FAIL("a short buffer changed the ring");
    free(r.Buffer); free(out); free(data);
    puts("split writes ok");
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
    split_writes();
    puts("ring ok: 200 rounds");
    return 0;
}
