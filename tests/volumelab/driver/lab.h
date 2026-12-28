// Private test protocol. Only an elevated caller in the selected guest can
// consume a record. All fields are fixed width, little endian and pointer free.
#pragma once
#define POOL_ZERO_DOWN_LEVEL_SUPPORT
#include <ntddk.h>
#include <wdf.h>

#define LAB_IOCTL CTL_CODE(0x9090, 0x909, METHOD_BUFFERED, FILE_READ_DATA | FILE_WRITE_DATA)
#define LAB_VERSION 1u
#define LAB_VOLUME_BYTES (224ull * 1024 * 1024)
#define LAB_DATA_BYTES 16384u
#define LAB_DEPTH 256u
#define LAB_MAX_WRITE (1024u * 1024u)
#define LAB_MAX_PEEK 64u
#define LAB_CONTROL_LIMIT 16u
#define LAB_TAG '909S'
#define LAB_PAGE_BYTES 4096u
#define LAB_MAP_BYTES (LAB_VOLUME_BYTES / LAB_PAGE_BYTES / 8)
C_ASSERT(LAB_MAP_BYTES * 8 * LAB_PAGE_BYTES == LAB_VOLUME_BYTES);
C_ASSERT(LAB_MAP_BYTES + sizeof(ULONGLONG) <= LAB_DATA_BYTES);

enum LAB_ACTION {
    LabQuery = 1, LabArm, LabPeek, LabAck, LabSeal, LabReset,
    LabPeekAt, LabUnsupported, LabReadDirty, LabArmParallelFlushes,
    LabArmPoints, LabMarkPoint, LabArmRawPoints, LabDsmSummary,
    LabArmTrimPoints, LabReadTrim, LabBeginTrim, LabRearmDirty
};
enum LAB_MODE { LabOff, LabActive, LabSealed, LabLost };
enum LAB_LOSS {
    LossNone, LossFull, LossRange, LossConcurrent, LossBuffer,
    LossCompletion, LossControl, LossOwner, LossPower, LossChanged, LossFlushType
};
enum LAB_FLAGS {
    LabData = 1, LabFlush = 2, LabFirst = 4, LabLast = 8,
    LabPaging = 16, LabWriteThrough = 32,
    LabUncertain = 64 // flush overlapped a write, never a recovery fence
};

typedef struct {
    ULONG Version;
    ULONG Action;
    GUID Instance;
    ULONGLONG Epoch;
    ULONGLONG Sequence;
} LAB_COMMAND;

typedef struct {
    ULONG Version;
    ULONG Mode;
    GUID Instance;
    ULONGLONG Epoch;
    ULONGLONG Ack;
    ULONGLONG Tail;
    ULONGLONG Sequence; // zero if the head is not yet available
    ULONGLONG Offset;
    ULONG Length;
    ULONG Flags;
    ULONG Loss;
    ULONG InFlight;
    ULONG Detail; // First loss, parallel flush count, or uncertain flush count in point mode.
    ULONG Depth;
    // Peek payload, control numbers or write count and bitmap, Length bytes.
} LAB_REPLY;

C_ASSERT(sizeof(LAB_COMMAND) == 40);
C_ASSERT(sizeof(LAB_REPLY) == 88);

// Metadata about only the first failing data set management request.
// Never export caller buffers, range addresses or data after loss.
typedef struct {
    ULONG InputBytes;
    ULONG OutputBytes;
    ULONG Action;
    ULONG Flags;
    ULONG Shape; // 0 unavailable, 1 header, 2 bounded sector ranges, 3 whole pages
    ULONG Ranges;
    ULONGLONG Bytes;
} LAB_DSM_INFO;
C_ASSERT(sizeof(LAB_DSM_INFO) == 32);

// A set of pages to reread under lock, never an ordered stream of zeroes.
// RequestPages counts repeated submissions against the same fixed budget.
#define LAB_MAX_TRIM_PAGES 512u
typedef struct {
    ULONGLONG After; // highest sequence submitted before a trim completed
    ULONG Requests;
    ULONG RequestPages;
    UCHAR Pages[LAB_MAP_BYTES];
} LAB_TRIM_MAP;
C_ASSERT(sizeof(LAB_TRIM_MAP) == 16 + LAB_MAP_BYTES);
C_ASSERT(sizeof(LAB_TRIM_MAP) <= LAB_DATA_BYTES);

typedef struct _LAB_LOG LAB_LOG;
typedef struct {
    LAB_LOG *Log;
    ULONGLONG Sequence;
    ULONG Parts; // zero for a pass-through completion
    ULONG Bytes;
} LAB_PENDING;

typedef struct {
    LAB_PENDING Pending;
    ULONGLONG Offset;
    ULONG Length;
    ULONG Flags;
    BOOLEAN Ready;
    BOOLEAN Seen;
    BOOLEAN EligibleFlush;
    ULONG FlushAttributes; // Minor code, stack flags and paging indicator.
    UCHAR Data[LAB_DATA_BYTES];
} LAB_SLOT;

struct _LAB_LOG {
    WDFDEVICE Device;
    LONG References;
    BOOLEAN Online;
    KSPIN_LOCK Lock;
    GUID Instance;
    WDFFILEOBJECT Owner; // identity only, cleared by the control file's cleanup
    ULONGLONG Epoch;
    ULONGLONG Ack;
    ULONGLONG Tail;
    ULONG Mode;
    ULONG Loss;
    ULONG Detail;
    ULONG InFlight;
    ULONG UnsupportedCount;
    ULONG Unsupported[LAB_CONTROL_LIMIT];
    BOOLEAN DsmSeen;
    LAB_DSM_INFO Dsm;
    BOOLEAN TrimPoints;
    BOOLEAN TrimStarted;
    LAB_TRIM_MAP Trim;
    LAB_PENDING TrimCompletion;
    ULONG ParallelFlushes;
    BOOLEAN AllowParallelFlushes;
    BOOLEAN PointMode;
    BOOLEAN RawPoints;
    ULONG UncertainFlushes;
    ULONGLONG Point;
    BOOLEAN DirtyValid;
    ULONGLONG DirtyWrites;
    ULONGLONG DirtySample; // last count copied out with a complete loss map
    UCHAR Dirty[LAB_MAP_BYTES];
    LAB_PENDING Pass;
    LAB_SLOT *Slots;
};
static __forceinline LAB_SLOT *
Slot(LAB_LOG *log, ULONGLONG sequence)
{
    return &log->Slots[(sequence - 1) % LAB_DEPTH];
}

// The filter and control device can disappear in either order. The last
// destroy callback frees the shared nonpaged storage.
typedef struct {
    LAB_LOG *Log;
    WDFDEVICE Control;
    PCWSTR Partition;
    BOOLEAN Second;
} LAB_LINK;
WDF_DECLARE_CONTEXT_TYPE_WITH_NAME(LAB_LINK, LabLink)

EVT_WDFDEVICE_WDM_IRP_PREPROCESS LabObserve;
EVT_WDF_IO_QUEUE_IO_DEVICE_CONTROL LabControl;
EVT_WDF_FILE_CLEANUP LabCloseOwner;
VOID LabOnline(LAB_LOG *log, BOOLEAN online, ULONG detail);
NTSTATUS LabCreateControl(WDFDRIVER driver, LAB_LINK *volume);
BOOLEAN LabGuestReady(VOID);
EVT_WDF_OBJECT_CONTEXT_DESTROY LabDestroyLink;
