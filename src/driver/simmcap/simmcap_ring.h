/*
 * simmcap_ring.h - the write journal ring of simmcap.sys. Plain C with no
 * kernel calls, so tests/driver/ring_test.c runs the same code on the build
 * machine (tests/test_driver_ring.py). Callers hold the ring lock.
 *
 * Positions are monotonic byte counts; the buffer index is pos % Size.
 *   Free <= Read <= Head
 *   [Free, Read)  delivered, waiting for an acknowledgment
 *   [Read, Head)  not delivered yet
 */
#pragma once

#define SIMMCAP_ALIGN8(x) (((x) + 7ull) & ~7ull)
#define SIMMCAP_HEADER ((ULONGLONG)sizeof(SIMMCAP_RECORD))

typedef struct _SIMMCAP_RING {
    PUCHAR Buffer;
    ULONGLONG Size;     /* multiple of 8 */
    ULONGLONG Head;     /* next byte to write (monotonic) */
    ULONGLONG Read;     /* next byte to deliver */
    ULONGLONG Free;     /* first byte not yet acknowledged */
    ULONGLONG NextSequence;
    ULONGLONG AckedSequence;
    ULONGLONG Dropped;
    SIMMCAP_RING_LOCK Lock;
} SIMMCAP_RING;

static ULONGLONG RingUsed(const SIMMCAP_RING *r) { return r->Head - r->Free; }

/* Bytes from pos to the end of the buffer. */
static ULONGLONG RingTail(const SIMMCAP_RING *r, ULONGLONG pos) { return r->Size - (pos % r->Size); }

/*
 * Reserves room for one record of total bytes and returns its address, or
 * NULL when the ring is full. A record never wraps: the rest of the buffer
 * becomes a PAD record, or is skipped when it is shorter than a header (the
 * reader applies the same rule). Caller holds the ring lock.
 */
static SIMMCAP_RECORD *RingReserve(SIMMCAP_RING *r, ULONGLONG total)
{
    if (r->Buffer == NULL || r->Size == 0 || total > r->Size) {
        return NULL;
    }
    ULONGLONG tail = RingTail(r, r->Head);
    ULONGLONG skip = tail < total ? tail : 0;
    if (RingUsed(r) + skip + total > r->Size) {
        return NULL;
    }
    if (skip) {
        if (skip >= SIMMCAP_HEADER) {
            SIMMCAP_RECORD *pad = (SIMMCAP_RECORD *)(r->Buffer + (r->Head % r->Size));
            RtlZeroMemory(pad, sizeof(*pad));
            pad->Magic = SIMMCAP_RECORD_MAGIC;
            pad->Type = SIMMCAP_RECORD_PAD;
            pad->HeaderBytes = (USHORT)sizeof(SIMMCAP_RECORD);
            pad->DataBytes = (ULONG)(skip - SIMMCAP_HEADER);
        }
        r->Head += skip;
    }
    SIMMCAP_RECORD *rec = (SIMMCAP_RECORD *)(r->Buffer + (r->Head % r->Size));
    r->Head += total;
    return rec;
}

/* Size of the record (or skipped tail) at pos. Caller holds the lock and pos < Head. */
static ULONGLONG RingStep(const SIMMCAP_RING *r, ULONGLONG pos, const SIMMCAP_RECORD **out)
{
    ULONGLONG tail = RingTail(r, pos);
    *out = NULL;
    if (tail < SIMMCAP_HEADER) {
        return tail;
    }
    const SIMMCAP_RECORD *rec = (const SIMMCAP_RECORD *)(r->Buffer + (pos % r->Size));
    *out = rec;
    return SIMMCAP_ALIGN8(SIMMCAP_HEADER + rec->DataBytes);
}

static VOID FillHeader(SIMMCAP_RECORD *rec, USHORT type, ULONG volume, ULONG data,
                       ULONGLONG seq, ULONGLONG offset, ULONGLONG length, ULONGLONG tag)
{
    rec->Magic = SIMMCAP_RECORD_MAGIC;
    rec->Type = type;
    rec->HeaderBytes = (USHORT)sizeof(SIMMCAP_RECORD);
    rec->VolumeId = volume;
    rec->DataBytes = data;
    rec->Sequence = seq;
    rec->Offset = offset;
    rec->Length = length;
    rec->Tag = tag;
}

/* One piece of a write's data: an MDL chain gives one per MDL. */
typedef struct _SIMMCAP_SEGMENT {
    const UCHAR *Data;
    ULONGLONG Bytes;
} SIMMCAP_SEGMENT;

/*
 * Appends one completed write as consecutive WRITE records of at most
 * SIMMCAP_MAX_RECORD_DATA bytes each, all or none, so a write larger than one
 * record still arrives with its data instead of as a DIRTY range. The data
 * comes from count segments in order (an MDL chain), which together hold at
 * least length bytes. The pieces are disjoint and take consecutive sequences
 * under one lock, so no other record falls between them. Returns the first
 * piece's sequence, or 0 with the ring unchanged when they do not all fit.
 * Caller holds the lock.
 */
static ULONGLONG RingAppendWrite(SIMMCAP_RING *r, ULONG volume, ULONGLONG offset,
                                 const SIMMCAP_SEGMENT *segs, ULONG count, ULONGLONG length)
{
    ULONGLONG head = r->Head, sequence = r->NextSequence, first = 0, done = 0, used = 0;
    ULONG seg = 0;
    if (length == 0 || count == 0) {
        return 0;
    }
    while (done < length) {
        ULONG piece = (ULONG)((length - done) < SIMMCAP_MAX_RECORD_DATA ? (length - done) : SIMMCAP_MAX_RECORD_DATA);
        SIMMCAP_RECORD *rec = RingReserve(r, SIMMCAP_ALIGN8(SIMMCAP_HEADER + piece));
        if (rec == NULL) {
            /* Nothing past head was delivered (the lock is held): undo the pieces. */
            r->Head = head;
            r->NextSequence = sequence;
            return 0;
        }
        ULONGLONG seq = ++r->NextSequence;
        if (first == 0) {
            first = seq;
        }
        FillHeader(rec, SIMMCAP_RECORD_WRITE, volume, piece, seq, offset + done, piece, 0);
        PUCHAR to = (PUCHAR)(rec + 1);
        ULONG filled = 0;
        while (filled < piece) {
            if (seg >= count) {
                /* The segments held less than length: never deliver a short piece. */
                r->Head = head;
                r->NextSequence = sequence;
                return 0;
            }
            ULONGLONG left = segs[seg].Bytes - used;
            ULONG take = (ULONG)(left < (ULONGLONG)(piece - filled) ? left : (ULONGLONG)(piece - filled));
            RtlCopyMemory(to + filled, segs[seg].Data + used, take);
            filled += take;
            used += take;
            if (used == segs[seg].Bytes) {
                seg++;
                used = 0;
            }
        }
        done += piece;
    }
    return first;
}

/*
 * Copies whole delivered records from Read into out. Records stay in the ring
 * until acknowledged; a new open of the control device delivers them again.
 * Caller holds the lock.
 */
static SIZE_T RingCopyOut(SIMMCAP_RING *r, PUCHAR out, SIZE_T room)
{
    SIZE_T used = 0;
    while (r->Read < r->Head) {
        const SIMMCAP_RECORD *rec;
        ULONGLONG step = RingStep(r, r->Read, &rec);
        if (rec && rec->Type != SIMMCAP_RECORD_PAD) {
            if (step > room - used) {
                break;
            }
            RtlCopyMemory(out + used, rec, (SIZE_T)step);
            used += (SIZE_T)step;
        }
        r->Read += step;
    }
    return used;
}

/* Frees every record up to and including seq. Caller holds the lock. */
static VOID RingAcknowledge(SIMMCAP_RING *r, ULONGLONG seq)
{
    while (r->Free < r->Read) {
        const SIMMCAP_RECORD *rec;
        ULONGLONG step = RingStep(r, r->Free, &rec);
        if (rec && rec->Type != SIMMCAP_RECORD_PAD && rec->Sequence > seq) {
            break;
        }
        r->Free += step;
    }
    if (seq > r->AckedSequence && seq < r->NextSequence + 1) {
        r->AckedSequence = seq;
    }
}

