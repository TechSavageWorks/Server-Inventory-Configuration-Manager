/*
 * simmcap_abi.h - the interface between simmcap.sys (the live capture volume
 * filter) and the replication agent. src/livecap/livecap.go mirrors every value
 * here; TestLiveCaptureABIMatchesHeader keeps the two in step.
 *
 * Two kinds of handle reach the driver:
 *   - a volume handle (\\.\C:) opened for read and write by an administrator:
 *     the SIMMCAP_VOLUME_* requests travel down that volume's stack and the
 *     filter on that volume answers them instead of passing them on;
 *   - the control device \\.\SimmCapControl, open to SYSTEM only and to one
 *     handle at a time: it reads and acknowledges the write journal.
 *
 * Every structure has a fixed size, little endian, 8-byte aligned.
 */
#pragma once

#define SIMMCAP_ABI_VERSION 1u
#define SIMMCAP_CONTROL_NAME L"\\Device\\SimmCapControl"
#define SIMMCAP_CONTROL_LINK L"\\DosDevices\\SimmCapControl"

#define SIMMCAP_DEVICE_TYPE 0xA45Du
#define SIMMCAP_CTL(fn, method, access) CTL_CODE(SIMMCAP_DEVICE_TYPE, 0x900 + (fn), method, access)

/* Volume handle requests. */
#define IOCTL_SIMMCAP_VOLUME_START       SIMMCAP_CTL(0, METHOD_BUFFERED, FILE_READ_ACCESS | FILE_WRITE_ACCESS)
#define IOCTL_SIMMCAP_VOLUME_STOP        SIMMCAP_CTL(1, METHOD_BUFFERED, FILE_READ_ACCESS | FILE_WRITE_ACCESS)
#define IOCTL_SIMMCAP_VOLUME_QUERY       SIMMCAP_CTL(2, METHOD_BUFFERED, FILE_READ_ACCESS)
#define IOCTL_SIMMCAP_VOLUME_SWAP_BITMAP SIMMCAP_CTL(3, METHOD_OUT_DIRECT, FILE_READ_ACCESS | FILE_WRITE_ACCESS)

/* Control device requests. */
#define IOCTL_SIMMCAP_READ   SIMMCAP_CTL(16, METHOD_OUT_DIRECT, FILE_READ_ACCESS)
#define IOCTL_SIMMCAP_ACK    SIMMCAP_CTL(17, METHOD_BUFFERED, FILE_WRITE_ACCESS)
#define IOCTL_SIMMCAP_MARKER SIMMCAP_CTL(18, METHOD_BUFFERED, FILE_WRITE_ACCESS)
#define IOCTL_SIMMCAP_STATS  SIMMCAP_CTL(19, METHOD_BUFFERED, FILE_READ_ACCESS)

/* Volume flags (SIMMCAP_VOLUME_INFO.Flags). */
#define SIMMCAP_VOLUME_CAPTURING  0x1u /* writes are journaled */
#define SIMMCAP_VOLUME_LOST       0x2u /* a record was dropped; an OVERFLOW record follows */
#define SIMMCAP_VOLUME_FAULTED    0x4u /* capture stopped itself; only a new START resumes */

/* Driver flags (SIMMCAP_STATS.Flags). */
#define SIMMCAP_DRIVER_DISABLED   0x1u /* Parameters\Disabled = 1: pass-through only */
#define SIMMCAP_DRIVER_RING_READY 0x2u

/* Record types. */
#define SIMMCAP_RECORD_PAD      0u /* never delivered */
#define SIMMCAP_RECORD_WRITE    1u /* Offset, Length and Length bytes of data */
#define SIMMCAP_RECORD_DIRTY    2u /* Offset and Length changed; data not kept, read it from a snapshot */
/* Why a write became DIRTY (the DIRTY record's Tag). */
#define SIMMCAP_DIRTY_NO_MDL    1u /* the request carried no data buffer */
#define SIMMCAP_DIRTY_TOO_LARGE 2u /* larger than an eighth of the ring */
#define SIMMCAP_DIRTY_MAP       3u /* its data could not be mapped */
#define SIMMCAP_DIRTY_SHORT     4u /* its buffer held less than the write */
#define SIMMCAP_DIRTY_CHAIN     5u /* its buffer was a chain of more than SIMMCAP_MAX_SEGMENTS pieces */
#define SIMMCAP_DIRTY_FULL      6u /* the ring had no room for its data */
#define SIMMCAP_MAX_SEGMENTS    16u
#define SIMMCAP_RECORD_MARKER   3u /* Offset = marker kind, Tag = caller's tag; VolumeId 0 = every volume */
#define SIMMCAP_RECORD_OVERFLOW 4u /* records of VolumeId were dropped before this one; resync from the bitmap */
#define SIMMCAP_RECORD_RESET    5u /* VolumeId's layout changed or went offline; capture stopped */

#define SIMMCAP_MARKER_CRASH 1u /* every write completed before it is ahead of it */
#define SIMMCAP_MARKER_APP   2u /* a VSS flush-and-hold completed on VolumeId */

#define SIMMCAP_RECORD_MAGIC 0x50434D53u /* "SMCP" */
#define SIMMCAP_MAX_RECORD_DATA (4u * 1024u * 1024u) /* larger writes arrive as several WRITE records */
#define SIMMCAP_READ_MIN (SIMMCAP_MAX_RECORD_DATA + 64u) /* smallest READ buffer */

typedef struct _SIMMCAP_RECORD {
    ULONG Magic;
    USHORT Type;
    USHORT HeaderBytes;   /* sizeof(SIMMCAP_RECORD) */
    ULONG VolumeId;
    ULONG DataBytes;      /* bytes of data after the header (WRITE only) */
    ULONGLONG Sequence;   /* one counter for every volume, in completion order */
    ULONGLONG Offset;     /* byte offset on the volume, or the marker kind */
    ULONGLONG Length;     /* bytes changed on the volume */
    ULONGLONG Tag;        /* MARKER: the caller's tag */
} SIMMCAP_RECORD;         /* 48 bytes; a record takes HeaderBytes + DataBytes rounded up to 8 */

typedef struct _SIMMCAP_VOLUME_INFO {
    ULONG Version;
    ULONG VolumeId;
    ULONG Flags;
    ULONG BitmapGranularity; /* bytes of volume per bitmap bit */
    ULONGLONG VolumeBytes;
    ULONGLONG Generation;    /* changes whenever the driver loads */
    ULONGLONG WritesSeen;
    ULONGLONG BytesSeen;
    ULONGLONG RecordsDropped;
} SIMMCAP_VOLUME_INFO;

typedef struct _SIMMCAP_BITMAP_HEADER {
    ULONG Version;
    ULONG VolumeId;
    ULONG BitmapGranularity;
    ULONG BitmapBytes;       /* bytes that follow this header */
    ULONGLONG SequenceAtSwap;/* the last sequence handed out before the swap */
} SIMMCAP_BITMAP_HEADER;

typedef struct _SIMMCAP_ACK_IN {
    ULONGLONG Sequence;      /* every record up to and including it may be freed */
} SIMMCAP_ACK_IN;

typedef struct _SIMMCAP_MARKER_IN {
    ULONG Kind;              /* SIMMCAP_MARKER_CRASH */
    ULONG Reserved;
    ULONGLONG Tag;
} SIMMCAP_MARKER_IN;

typedef struct _SIMMCAP_MARKER_OUT {
    ULONGLONG Sequence;
} SIMMCAP_MARKER_OUT;

typedef struct _SIMMCAP_STATS {
    ULONG Version;
    ULONG Flags;
    ULONG Volumes;
    ULONG Reserved;
    ULONGLONG Generation;
    ULONGLONG RingBytes;
    ULONGLONG RingUsed;
    ULONGLONG NextSequence;  /* the next sequence that will be handed out */
    ULONGLONG AckedSequence;
    ULONGLONG RecordsDropped;
} SIMMCAP_STATS;
