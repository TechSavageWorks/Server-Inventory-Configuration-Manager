/*
 * simmcap.sys - live capture volume filter for Server Inventory and Migration
 * Manager (docs/LIVE_CAPTURE_DRIVER.md, rule 342).
 *
 * An upper filter on the Volume class. It journals each completed write on a
 * volume the agent started, in completion order, into one ring shared by every
 * volume, and marks the changed range in a per-volume bitmap. It never fails,
 * delays or changes a write: copying is best effort, the write always goes
 * down unchanged, and any problem turns that volume to pass-through.
 *
 * Rules that keep the volume stack safe:
 *   - DriverEntry and EvtDeviceAdd never fail for a reason of ours, because a
 *     failed volume filter can stop Windows from starting. Memory is taken at
 *     the agent's START, not at boot.
 *   - The write path takes no pageable code, allocates nothing and waits on no
 *     lock other than two short spin locks.
 *   - Parameters\Disabled = 1 makes every volume pass-through.
 */
#include <ntddk.h>
#include <wdf.h>
#include <ntdddisk.h>
#include <ntddvol.h>
#include "simmcap_abi.h"
#define SIMMCAP_RING_LOCK KSPIN_LOCK
#include "simmcap_ring.h"

#define SIMMCAP_TAG 'pmCS'
#define SIMMCAP_RING_DEFAULT_MB 64u
#define SIMMCAP_RING_MIN_MB 4u
#define SIMMCAP_RING_MAX_MB 512u
#define SIMMCAP_BITMAP_MAX_BITS (32u * 1024u * 1024u) /* 4 MB per bitmap */
#define SIMMCAP_BITMAP_MIN_GRANULARITY (64u * 1024u)

/*
 * The shadow copy flush-and-hold request (ntddsnap.h). VSS sends it through
 * the whole volume stack; when it completes, writes before it are on the
 * volume and later ones are held. Stage 1 checks the value on a lab VM.
 */
#ifndef IOCTL_VOLSNAP_FLUSH_AND_HOLD_WRITES
#define IOCTL_VOLSNAP_FLUSH_AND_HOLD_WRITES CTL_CODE(0x00000053, 0, METHOD_BUFFERED, FILE_READ_ACCESS | FILE_WRITE_ACCESS)
#endif

#pragma warning(disable : 4996) /* ExAllocatePoolWithTag keeps the driver loadable on older Windows */


typedef struct _SIMMCAP_GLOBALS {
    SIMMCAP_RING Ring;
    WDFWAITLOCK SetupLock;   /* control device and ring setup, PASSIVE only */
    WDFDEVICE Control;
    WDFQUEUE PendingReads;   /* READ requests waiting for records */
    WDFDPC Wake;
    LONG Volumes;
    LONG NextVolumeId;
    ULONGLONG Generation;
    ULONG RingMegabytes;
    BOOLEAN Disabled;
    BOOLEAN RingReady;
} SIMMCAP_GLOBALS;

static SIMMCAP_GLOBALS g;

typedef struct _SIMMCAP_VOLUME {
    WDFDEVICE Device;
    WDFIOTARGET Lower;
    WDFQUEUE Passive;       /* our own volume requests, run at PASSIVE_LEVEL */
    ULONG VolumeId;
    volatile LONG Flags;
    ULONGLONG VolumeBytes;
    ULONG Granularity;
    ULONG BitmapBytes;
    PULONG Bitmap;          /* the live bitmap */
    PULONG Spare;           /* swapped in by SWAP_BITMAP */
    KSPIN_LOCK BitmapLock;
    volatile LONG64 WritesSeen;
    volatile LONG64 BytesSeen;
    volatile LONG64 Dropped;
} SIMMCAP_VOLUME, *PSIMMCAP_VOLUME;
WDF_DECLARE_CONTEXT_TYPE_WITH_NAME(SIMMCAP_VOLUME, VolumeOf)

typedef struct _SIMMCAP_WRITE {
    ULONGLONG Offset;
    ULONG Length;
    PMDL Mdl;
} SIMMCAP_WRITE, *PSIMMCAP_WRITE;
WDF_DECLARE_CONTEXT_TYPE_WITH_NAME(SIMMCAP_WRITE, WriteOf)

DRIVER_INITIALIZE DriverEntry;
EVT_WDF_DRIVER_DEVICE_ADD SimmCapDeviceAdd;
EVT_WDF_DRIVER_UNLOAD SimmCapUnload;
EVT_WDF_OBJECT_CONTEXT_CLEANUP SimmCapVolumeCleanup;
EVT_WDF_IO_QUEUE_IO_WRITE SimmCapWrite;
EVT_WDF_IO_QUEUE_IO_DEVICE_CONTROL SimmCapVolumeControl;
EVT_WDF_IO_QUEUE_IO_DEVICE_CONTROL SimmCapVolumePassive;
EVT_WDF_IO_QUEUE_IO_DEVICE_CONTROL SimmCapControlRequest;
EVT_WDF_REQUEST_COMPLETION_ROUTINE SimmCapWriteDone;
EVT_WDF_REQUEST_COMPLETION_ROUTINE SimmCapHoldDone;
EVT_WDF_REQUEST_COMPLETION_ROUTINE SimmCapResetDone;
EVT_WDF_DEVICE_FILE_CREATE SimmCapControlOpen;
EVT_WDF_DPC SimmCapWake;

/* ---------------------------------------------------------------- ring */

/*
 * Appends one record, or one WRITE record per SIMMCAP_MAX_RECORD_DATA bytes
 * of a write (RingAppendWrite, from segs). Other records carry no data. When a volume
 * lost records, an OVERFLOW record must go first; if it does not fit either,
 * the volume stays lost and the bitmap carries the change. Returns the
 * record's sequence, or 0 when it was dropped.
 */
static ULONGLONG RingAppend(PSIMMCAP_VOLUME v, USHORT type, ULONGLONG offset, ULONGLONG length,
                            ULONGLONG tag, const SIMMCAP_SEGMENT *segs, ULONG count)
{
    SIMMCAP_RING *r = &g.Ring;
    KLOCK_QUEUE_HANDLE lock;
    ULONGLONG seq = 0;
    ULONG volumeId = v ? v->VolumeId : 0;

    KeAcquireInStackQueuedSpinLock(&r->Lock, &lock);
    if (v && (v->Flags & SIMMCAP_VOLUME_LOST)) {
        SIMMCAP_RECORD *ovf = RingReserve(r, SIMMCAP_HEADER);
        if (ovf == NULL) {
            goto dropped;
        }
        FillHeader(ovf, SIMMCAP_RECORD_OVERFLOW, volumeId, 0, ++r->NextSequence, 0, 0, 0);
        InterlockedAnd(&v->Flags, ~(LONG)SIMMCAP_VOLUME_LOST);
    }
    if (type == SIMMCAP_RECORD_WRITE) {
        /* One record per SIMMCAP_MAX_RECORD_DATA bytes of the write. */
        seq = RingAppendWrite(r, volumeId, offset, segs, count, length);
        if (seq == 0) {
            goto dropped;
        }
    } else {
        SIMMCAP_RECORD *rec = RingReserve(r, SIMMCAP_HEADER);
        if (rec == NULL) {
            goto dropped;
        }
        seq = ++r->NextSequence;
        FillHeader(rec, type, volumeId, 0, seq, offset, length, tag);
    }
    KeReleaseInStackQueuedSpinLock(&lock);
    if (g.Wake) {
        WdfDpcEnqueue(g.Wake);
    }
    return seq;

dropped:
    r->Dropped++;
    if (v) {
        InterlockedOr(&v->Flags, SIMMCAP_VOLUME_LOST);
        InterlockedIncrement64(&v->Dropped);
    }
    KeReleaseInStackQueuedSpinLock(&lock);
    return 0;
}

/* Takes the ring memory on the first START. PASSIVE_LEVEL. */
static NTSTATUS RingEnsure(VOID)
{
    NTSTATUS status = STATUS_SUCCESS;
    if (g.SetupLock == NULL) {
        return STATUS_DEVICE_NOT_READY;
    }
    WdfWaitLockAcquire(g.SetupLock, NULL);
    if (!g.RingReady) {
        ULONGLONG size = (ULONGLONG)g.RingMegabytes * 1024ull * 1024ull;
        PUCHAR buffer = (PUCHAR)ExAllocatePoolWithTag(NonPagedPoolNx, (SIZE_T)size, SIMMCAP_TAG);
        if (buffer == NULL) {
            status = STATUS_INSUFFICIENT_RESOURCES;
        } else {
            KLOCK_QUEUE_HANDLE lock;
            KeAcquireInStackQueuedSpinLock(&g.Ring.Lock, &lock);
            g.Ring.Buffer = buffer;
            g.Ring.Size = size;
            KeReleaseInStackQueuedSpinLock(&lock);
            g.RingReady = TRUE;
        }
    }
    WdfWaitLockRelease(g.SetupLock);
    return status;
}

/* ---------------------------------------------------------------- bitmap */

static VOID BitmapMark(PSIMMCAP_VOLUME v, ULONGLONG offset, ULONGLONG length)
{
    KLOCK_QUEUE_HANDLE lock;
    if (v->Bitmap == NULL || length == 0) {
        return;
    }
    ULONGLONG first = offset / v->Granularity;
    ULONGLONG last = (offset + length - 1) / v->Granularity;
    ULONGLONG bits = (ULONGLONG)v->BitmapBytes * 8ull;
    if (last >= bits) {
        last = bits - 1; /* a write past the recorded length: mark the end */
    }
    if (first > last) {
        first = last;
    }
    KeAcquireInStackQueuedSpinLock(&v->BitmapLock, &lock);
    for (ULONGLONG bit = first; bit <= last; bit++) {
        v->Bitmap[bit / 32] |= 1u << (bit % 32);
    }
    KeReleaseInStackQueuedSpinLock(&lock);
}

/* ---------------------------------------------------------------- write path */

static VOID Forward(WDFREQUEST request, WDFIOTARGET target)
{
    WDF_REQUEST_SEND_OPTIONS options;
    WDF_REQUEST_SEND_OPTIONS_INIT(&options, WDF_REQUEST_SEND_OPTION_SEND_AND_FORGET);
    if (!WdfRequestSend(request, target, &options)) {
        WdfRequestComplete(request, WdfRequestGetStatus(request));
    }
}

static VOID SendWithCompletion(WDFREQUEST request, WDFIOTARGET target,
                               PFN_WDF_REQUEST_COMPLETION_ROUTINE done, PVOID context)
{
    WdfRequestFormatRequestUsingCurrentType(request);
    WdfRequestSetCompletionRoutine(request, done, context);
    if (!WdfRequestSend(request, target, WDF_NO_SEND_OPTIONS)) {
        WdfRequestComplete(request, WdfRequestGetStatus(request));
    }
}

VOID SimmCapWrite(WDFQUEUE queue, WDFREQUEST request, size_t length)
{
    PSIMMCAP_VOLUME v = VolumeOf(WdfIoQueueGetDevice(queue));
    if (g.Disabled || !(v->Flags & SIMMCAP_VOLUME_CAPTURING) || length == 0) {
        Forward(request, v->Lower);
        return;
    }
    WDF_REQUEST_PARAMETERS params;
    WDF_REQUEST_PARAMETERS_INIT(&params);
    WdfRequestGetParameters(request, &params);
    PSIMMCAP_WRITE w = WriteOf(request);
    w->Offset = (ULONGLONG)params.Parameters.Write.DeviceOffset;
    w->Length = (ULONG)length;
    w->Mdl = NULL;
    if (!NT_SUCCESS(WdfRequestRetrieveInputWdmMdl(request, &w->Mdl))) {
        w->Mdl = NULL;
    }
    /* Marked before it goes down, so a failed or partial write is still covered. */
    BitmapMark(v, w->Offset, w->Length);
    SendWithCompletion(request, v->Lower, SimmCapWriteDone, v);
}

VOID SimmCapWriteDone(WDFREQUEST request, WDFIOTARGET target, PWDF_REQUEST_COMPLETION_PARAMS params, WDFCONTEXT context)
{
    PSIMMCAP_VOLUME v = (PSIMMCAP_VOLUME)context;
    PSIMMCAP_WRITE w = WriteOf(request);
    NTSTATUS status = params->IoStatus.Status;
    UNREFERENCED_PARAMETER(target);

    if (NT_SUCCESS(status) && (v->Flags & SIMMCAP_VOLUME_CAPTURING)) {
        ULONGLONG limit = g.Ring.Size / 8;
        SIMMCAP_SEGMENT segs[SIMMCAP_MAX_SEGMENTS];
        ULONG count = 0, reason = 0;
        ULONGLONG have = 0;
        if (w->Mdl == NULL) {
            reason = SIMMCAP_DIRTY_NO_MDL;
        } else if (w->Length > limit) {
            reason = SIMMCAP_DIRTY_TOO_LARGE;
        } else {
            /* The data may come as a chain of MDLs: take each piece in order. */
            for (PMDL m = w->Mdl; m != NULL && have < w->Length; m = m->Next) {
                if (count == SIMMCAP_MAX_SEGMENTS) {
                    reason = SIMMCAP_DIRTY_CHAIN;
                    break;
                }
                PVOID p = MmGetSystemAddressForMdlSafe(m, (MM_PAGE_PRIORITY)(NormalPagePriority | MdlMappingNoExecute));
                if (p == NULL) {
                    reason = SIMMCAP_DIRTY_MAP;
                    break;
                }
                ULONGLONG bytes = MmGetMdlByteCount(m);
                if (bytes > w->Length - have) {
                    bytes = w->Length - have;
                }
                segs[count].Data = (const UCHAR *)p;
                segs[count].Bytes = bytes;
                count++;
                have += bytes;
            }
            if (reason == 0 && have < w->Length) {
                reason = SIMMCAP_DIRTY_SHORT;
            }
        }
        if (reason == 0 && RingAppend(v, SIMMCAP_RECORD_WRITE, w->Offset, w->Length, 0, segs, count) == 0) {
            reason = SIMMCAP_DIRTY_FULL; /* dropped: the volume is LOST and the bitmap carries it */
        }
        if (reason != 0 && reason != SIMMCAP_DIRTY_FULL) {
            RingAppend(v, SIMMCAP_RECORD_DIRTY, w->Offset, w->Length, reason, NULL, 0);
        }
        /*
         * Marked again after its record: a write still in flight when the
         * bitmap was swapped was marked only in the old bitmap, but its record
         * (or its drop) comes after SequenceAtSwap. Marking here keeps the rule
         * "every record after SequenceAtSwap is in the current bitmap".
         */
        BitmapMark(v, w->Offset, w->Length);
        InterlockedIncrement64(&v->WritesSeen);
        InterlockedAdd64(&v->BytesSeen, (LONG64)w->Length);
    }
    WdfRequestCompleteWithInformation(request, status, params->IoStatus.Information);
}

/* VSS flush-and-hold finished: every write before it is on the volume. */
VOID SimmCapHoldDone(WDFREQUEST request, WDFIOTARGET target, PWDF_REQUEST_COMPLETION_PARAMS params, WDFCONTEXT context)
{
    PSIMMCAP_VOLUME v = (PSIMMCAP_VOLUME)context;
    UNREFERENCED_PARAMETER(target);
    if (NT_SUCCESS(params->IoStatus.Status) && (v->Flags & SIMMCAP_VOLUME_CAPTURING)) {
        RingAppend(v, SIMMCAP_RECORD_MARKER, SIMMCAP_MARKER_APP, 0, 0, NULL, 0);
    }
    WdfRequestCompleteWithInformation(request, params->IoStatus.Status, params->IoStatus.Information);
}

/* The volume's layout changed or it went offline: stop and tell the agent. */
VOID SimmCapResetDone(WDFREQUEST request, WDFIOTARGET target, PWDF_REQUEST_COMPLETION_PARAMS params, WDFCONTEXT context)
{
    PSIMMCAP_VOLUME v = (PSIMMCAP_VOLUME)context;
    UNREFERENCED_PARAMETER(target);
    if (InterlockedAnd(&v->Flags, ~(LONG)SIMMCAP_VOLUME_CAPTURING) & SIMMCAP_VOLUME_CAPTURING) {
        InterlockedOr(&v->Flags, SIMMCAP_VOLUME_FAULTED);
        RingAppend(v, SIMMCAP_RECORD_RESET, 0, 0, 0, NULL, 0);
    }
    WdfRequestCompleteWithInformation(request, params->IoStatus.Status, params->IoStatus.Information);
}

static BOOLEAN ChangesLayout(ULONG code)
{
    switch (code) {
    case IOCTL_DISK_GROW_PARTITION:
    case IOCTL_DISK_SET_PARTITION_INFO:
    case IOCTL_DISK_SET_PARTITION_INFO_EX:
    case IOCTL_VOLUME_OFFLINE:
        return TRUE;
    default:
        return FALSE;
    }
}

VOID SimmCapVolumeControl(WDFQUEUE queue, WDFREQUEST request, size_t outLen, size_t inLen, ULONG code)
{
    PSIMMCAP_VOLUME v = VolumeOf(WdfIoQueueGetDevice(queue));
    UNREFERENCED_PARAMETER(outLen);
    UNREFERENCED_PARAMETER(inLen);

    if (DEVICE_TYPE_FROM_CTL_CODE(code) == SIMMCAP_DEVICE_TYPE) {
        NTSTATUS status = v->Passive ? WdfRequestForwardToIoQueue(request, v->Passive) : STATUS_DEVICE_NOT_READY;
        if (!NT_SUCCESS(status)) {
            WdfRequestComplete(request, status);
        }
        return;
    }
    if (code == IOCTL_VOLSNAP_FLUSH_AND_HOLD_WRITES && (v->Flags & SIMMCAP_VOLUME_CAPTURING)) {
        SendWithCompletion(request, v->Lower, SimmCapHoldDone, v);
        return;
    }
    if (ChangesLayout(code) && (v->Flags & SIMMCAP_VOLUME_CAPTURING)) {
        SendWithCompletion(request, v->Lower, SimmCapResetDone, v);
        return;
    }
    Forward(request, v->Lower);
}

/* ---------------------------------------------------------------- volume requests (PASSIVE) */

static NTSTATUS VolumeLength(PSIMMCAP_VOLUME v, ULONGLONG *bytes)
{
    GET_LENGTH_INFORMATION info;
    WDF_MEMORY_DESCRIPTOR out;
    ULONG_PTR returned = 0;
    WDF_MEMORY_DESCRIPTOR_INIT_BUFFER(&out, &info, sizeof(info));
    NTSTATUS status = WdfIoTargetSendIoctlSynchronously(v->Lower, NULL, IOCTL_DISK_GET_LENGTH_INFO,
                                                        NULL, &out, NULL, &returned);
    if (NT_SUCCESS(status) && returned < sizeof(info)) {
        status = STATUS_INVALID_DEVICE_STATE;
    }
    if (NT_SUCCESS(status)) {
        *bytes = (ULONGLONG)info.Length.QuadPart;
    }
    return status;
}

static NTSTATUS VolumeStart(PSIMMCAP_VOLUME v)
{
    if (g.Disabled) {
        return STATUS_DEVICE_NOT_READY;
    }
    NTSTATUS status = RingEnsure();
    if (!NT_SUCCESS(status)) {
        return status;
    }
    if (v->Bitmap == NULL) {
        ULONGLONG bytes = 0;
        status = VolumeLength(v, &bytes);
        if (!NT_SUCCESS(status) || bytes == 0) {
            return NT_SUCCESS(status) ? STATUS_INVALID_DEVICE_STATE : status;
        }
        ULONGLONG granularity = SIMMCAP_BITMAP_MIN_GRANULARITY;
        while ((bytes + granularity - 1) / granularity > SIMMCAP_BITMAP_MAX_BITS) {
            granularity *= 2;
        }
        ULONGLONG bits = (bytes + granularity - 1) / granularity;
        ULONG bitmapBytes = (ULONG)(((bits + 31) / 32) * 4);
        PULONG live = (PULONG)ExAllocatePoolWithTag(NonPagedPoolNx, bitmapBytes, SIMMCAP_TAG);
        PULONG spare = (PULONG)ExAllocatePoolWithTag(NonPagedPoolNx, bitmapBytes, SIMMCAP_TAG);
        if (live == NULL || spare == NULL) {
            if (live) ExFreePoolWithTag(live, SIMMCAP_TAG);
            if (spare) ExFreePoolWithTag(spare, SIMMCAP_TAG);
            return STATUS_INSUFFICIENT_RESOURCES;
        }
        RtlZeroMemory(live, bitmapBytes);
        RtlZeroMemory(spare, bitmapBytes);
        v->VolumeBytes = bytes;
        v->Granularity = (ULONG)granularity;
        v->BitmapBytes = bitmapBytes;
        v->Spare = spare;
        InterlockedExchangePointer((PVOID volatile *)&v->Bitmap, live);
    }
    InterlockedAnd(&v->Flags, ~(LONG)(SIMMCAP_VOLUME_FAULTED | SIMMCAP_VOLUME_LOST));
    InterlockedOr(&v->Flags, SIMMCAP_VOLUME_CAPTURING);
    return STATUS_SUCCESS;
}

static VOID VolumeInfo(PSIMMCAP_VOLUME v, SIMMCAP_VOLUME_INFO *info)
{
    RtlZeroMemory(info, sizeof(*info));
    info->Version = SIMMCAP_ABI_VERSION;
    info->VolumeId = v->VolumeId;
    info->Flags = (ULONG)v->Flags;
    info->BitmapGranularity = v->Granularity;
    info->VolumeBytes = v->VolumeBytes;
    info->Generation = g.Generation;
    info->WritesSeen = (ULONGLONG)v->WritesSeen;
    info->BytesSeen = (ULONGLONG)v->BytesSeen;
    info->RecordsDropped = (ULONGLONG)v->Dropped;
}

static NTSTATUS VolumeSwapBitmap(PSIMMCAP_VOLUME v, WDFREQUEST request, size_t *written)
{
    PVOID out = NULL;
    size_t room = 0;
    if (v->Bitmap == NULL) {
        return STATUS_DEVICE_NOT_READY;
    }
    size_t need = sizeof(SIMMCAP_BITMAP_HEADER) + v->BitmapBytes;
    NTSTATUS status = WdfRequestRetrieveOutputBuffer(request, need, &out, &room);
    if (!NT_SUCCESS(status)) {
        return status;
    }
    KLOCK_QUEUE_HANDLE lock;
    KeAcquireInStackQueuedSpinLock(&v->BitmapLock, &lock);
    PULONG old = v->Bitmap;
    v->Bitmap = v->Spare;
    v->Spare = old;
    KeReleaseInStackQueuedSpinLock(&lock);

    SIMMCAP_BITMAP_HEADER *h = (SIMMCAP_BITMAP_HEADER *)out;
    h->Version = SIMMCAP_ABI_VERSION;
    h->VolumeId = v->VolumeId;
    h->BitmapGranularity = v->Granularity;
    h->BitmapBytes = v->BitmapBytes;
    {
        KLOCK_QUEUE_HANDLE ring;
        KeAcquireInStackQueuedSpinLock(&g.Ring.Lock, &ring);
        h->SequenceAtSwap = g.Ring.NextSequence;
        KeReleaseInStackQueuedSpinLock(&ring);
    }
    /* Only SWAP_BITMAP touches the spare, and the passive queue runs one at a time. */
    RtlCopyMemory(h + 1, old, v->BitmapBytes);
    RtlZeroMemory(old, v->BitmapBytes);
    *written = need;
    return STATUS_SUCCESS;
}

VOID SimmCapVolumePassive(WDFQUEUE queue, WDFREQUEST request, size_t outLen, size_t inLen, ULONG code)
{
    PSIMMCAP_VOLUME v = VolumeOf(WdfIoQueueGetDevice(queue));
    NTSTATUS status = STATUS_INVALID_DEVICE_REQUEST;
    size_t written = 0;
    PVOID out = NULL;
    UNREFERENCED_PARAMETER(outLen);
    UNREFERENCED_PARAMETER(inLen);

    switch (code) {
    case IOCTL_SIMMCAP_VOLUME_START:
        status = VolumeStart(v);
        if (!NT_SUCCESS(status)) {
            break;
        }
        /* fall through: START answers with the volume's info */
    case IOCTL_SIMMCAP_VOLUME_QUERY:
        status = WdfRequestRetrieveOutputBuffer(request, sizeof(SIMMCAP_VOLUME_INFO), &out, NULL);
        if (NT_SUCCESS(status)) {
            VolumeInfo(v, (SIMMCAP_VOLUME_INFO *)out);
            written = sizeof(SIMMCAP_VOLUME_INFO);
        }
        break;
    case IOCTL_SIMMCAP_VOLUME_STOP:
        InterlockedAnd(&v->Flags, ~(LONG)SIMMCAP_VOLUME_CAPTURING);
        status = STATUS_SUCCESS;
        break;
    case IOCTL_SIMMCAP_VOLUME_SWAP_BITMAP:
        status = VolumeSwapBitmap(v, request, &written);
        break;
    default:
        break;
    }
    WdfRequestCompleteWithInformation(request, status, written);
}

/* ---------------------------------------------------------------- control device */

/* Fills waiting READ requests. Runs as a DPC after records arrive. */
VOID SimmCapWake(WDFDPC dpc)
{
    UNREFERENCED_PARAMETER(dpc);
    for (;;) {
        WDFREQUEST request = NULL;
        if (g.PendingReads == NULL || !NT_SUCCESS(WdfIoQueueRetrieveNextRequest(g.PendingReads, &request))) {
            return;
        }
        PVOID out = NULL;
        size_t room = 0;
        NTSTATUS status = WdfRequestRetrieveOutputBuffer(request, sizeof(SIMMCAP_RECORD), &out, &room);
        SIZE_T used = 0;
        if (NT_SUCCESS(status)) {
            KLOCK_QUEUE_HANDLE lock;
            KeAcquireInStackQueuedSpinLock(&g.Ring.Lock, &lock);
            used = RingCopyOut(&g.Ring, (PUCHAR)out, room);
            if (used == 0) {
                /* Nothing new (another reader took it): wait again. */
                status = WdfRequestRequeue(request);
                KeReleaseInStackQueuedSpinLock(&lock);
                if (!NT_SUCCESS(status)) {
                    WdfRequestComplete(request, status);
                }
                return;
            }
            KeReleaseInStackQueuedSpinLock(&lock);
        }
        WdfRequestCompleteWithInformation(request, status, used);
    }
}

/* Answers a READ now, or parks it until records arrive. Always takes the request. */
static VOID ControlRead(WDFREQUEST request)
{
    PVOID out = NULL;
    size_t room = 0;
    SIZE_T used = 0;
    NTSTATUS status = WdfRequestRetrieveOutputBuffer(request, SIMMCAP_READ_MIN, &out, &room);
    if (NT_SUCCESS(status) && (!g.RingReady || g.PendingReads == NULL)) {
        status = STATUS_DEVICE_NOT_READY;
    }
    if (NT_SUCCESS(status)) {
        KLOCK_QUEUE_HANDLE lock;
        KeAcquireInStackQueuedSpinLock(&g.Ring.Lock, &lock);
        used = RingCopyOut(&g.Ring, (PUCHAR)out, room);
        if (used == 0) {
            /* Parked under the lock, so a record appended now still wakes it. */
            status = WdfRequestForwardToIoQueue(request, g.PendingReads);
            KeReleaseInStackQueuedSpinLock(&lock);
            if (NT_SUCCESS(status)) {
                return;
            }
            WdfRequestComplete(request, status);
            return;
        }
        KeReleaseInStackQueuedSpinLock(&lock);
    }
    WdfRequestCompleteWithInformation(request, status, used);
}

VOID SimmCapControlRequest(WDFQUEUE queue, WDFREQUEST request, size_t outLen, size_t inLen, ULONG code)
{
    NTSTATUS status = STATUS_INVALID_DEVICE_REQUEST;
    size_t written = 0;
    PVOID in = NULL, out = NULL;
    KLOCK_QUEUE_HANDLE lock;
    UNREFERENCED_PARAMETER(queue);
    UNREFERENCED_PARAMETER(outLen);
    UNREFERENCED_PARAMETER(inLen);

    switch (code) {
    case IOCTL_SIMMCAP_READ:
        ControlRead(request);
        return;
    case IOCTL_SIMMCAP_ACK:
        status = WdfRequestRetrieveInputBuffer(request, sizeof(SIMMCAP_ACK_IN), &in, NULL);
        if (NT_SUCCESS(status)) {
            KeAcquireInStackQueuedSpinLock(&g.Ring.Lock, &lock);
            RingAcknowledge(&g.Ring, ((SIMMCAP_ACK_IN *)in)->Sequence);
            KeReleaseInStackQueuedSpinLock(&lock);
        }
        break;
    case IOCTL_SIMMCAP_MARKER:
        status = WdfRequestRetrieveInputBuffer(request, sizeof(SIMMCAP_MARKER_IN), &in, NULL);
        if (NT_SUCCESS(status)) {
            status = WdfRequestRetrieveOutputBuffer(request, sizeof(SIMMCAP_MARKER_OUT), &out, NULL);
        }
        if (NT_SUCCESS(status)) {
            SIMMCAP_MARKER_IN m = *(SIMMCAP_MARKER_IN *)in;
            ULONGLONG seq = m.Kind == SIMMCAP_MARKER_CRASH
                ? RingAppend(NULL, SIMMCAP_RECORD_MARKER, m.Kind, 0, m.Tag, NULL, 0) : 0;
            if (seq == 0) {
                status = m.Kind == SIMMCAP_MARKER_CRASH ? STATUS_INSUFFICIENT_RESOURCES : STATUS_INVALID_PARAMETER;
            } else {
                ((SIMMCAP_MARKER_OUT *)out)->Sequence = seq;
                written = sizeof(SIMMCAP_MARKER_OUT);
            }
        }
        break;
    case IOCTL_SIMMCAP_STATS:
        status = WdfRequestRetrieveOutputBuffer(request, sizeof(SIMMCAP_STATS), &out, NULL);
        if (NT_SUCCESS(status)) {
            SIMMCAP_STATS *s = (SIMMCAP_STATS *)out;
            RtlZeroMemory(s, sizeof(*s));
            s->Version = SIMMCAP_ABI_VERSION;
            s->Flags = (g.Disabled ? SIMMCAP_DRIVER_DISABLED : 0) | (g.RingReady ? SIMMCAP_DRIVER_RING_READY : 0);
            s->Volumes = (ULONG)g.Volumes;
            s->Generation = g.Generation;
            KeAcquireInStackQueuedSpinLock(&g.Ring.Lock, &lock);
            s->RingBytes = g.Ring.Size;
            s->RingUsed = RingUsed(&g.Ring);
            s->NextSequence = g.Ring.NextSequence + 1;
            s->AckedSequence = g.Ring.AckedSequence;
            s->RecordsDropped = g.Ring.Dropped;
            KeReleaseInStackQueuedSpinLock(&lock);
            written = sizeof(SIMMCAP_STATS);
        }
        break;
    default:
        break;
    }
    WdfRequestCompleteWithInformation(request, status, written);
}

/* A new reader gets every record it has not acknowledged again. */
VOID SimmCapControlOpen(WDFDEVICE device, WDFREQUEST request, WDFFILEOBJECT file)
{
    KLOCK_QUEUE_HANDLE lock;
    UNREFERENCED_PARAMETER(device);
    UNREFERENCED_PARAMETER(file);
    KeAcquireInStackQueuedSpinLock(&g.Ring.Lock, &lock);
    g.Ring.Read = g.Ring.Free;
    KeReleaseInStackQueuedSpinLock(&lock);
    WdfRequestComplete(request, STATUS_SUCCESS);
}

/* SYSTEM only, one handle at a time. Called with SetupLock held. */
static NTSTATUS ControlCreate(WDFDRIVER driver)
{
    DECLARE_CONST_UNICODE_STRING(sddl, L"D:P(A;;GA;;;SY)");
    DECLARE_CONST_UNICODE_STRING(name, SIMMCAP_CONTROL_NAME);
    DECLARE_CONST_UNICODE_STRING(link, SIMMCAP_CONTROL_LINK);
    WDF_FILEOBJECT_CONFIG files;
    WDF_IO_QUEUE_CONFIG qc;
    WDFDEVICE control = NULL;
    WDFQUEUE queue = NULL;
    NTSTATUS status;

    PWDFDEVICE_INIT init = WdfControlDeviceInitAllocate(driver, &sddl);
    if (init == NULL) {
        return STATUS_INSUFFICIENT_RESOURCES;
    }
    WdfDeviceInitSetExclusive(init, TRUE);
    WdfDeviceInitSetDeviceType(init, FILE_DEVICE_UNKNOWN);
    WdfDeviceInitSetCharacteristics(init, FILE_DEVICE_SECURE_OPEN, TRUE);
    WDF_FILEOBJECT_CONFIG_INIT(&files, SimmCapControlOpen, WDF_NO_EVENT_CALLBACK, WDF_NO_EVENT_CALLBACK);
    WdfDeviceInitSetFileObjectConfig(init, &files, WDF_NO_OBJECT_ATTRIBUTES);
    status = WdfDeviceInitAssignName(init, &name);
    if (NT_SUCCESS(status)) {
        status = WdfDeviceCreate(&init, WDF_NO_OBJECT_ATTRIBUTES, &control);
    }
    if (!NT_SUCCESS(status)) {
        if (init) WdfDeviceInitFree(init);
        return status;
    }
    status = WdfDeviceCreateSymbolicLink(control, &link);
    if (NT_SUCCESS(status)) {
        WDF_IO_QUEUE_CONFIG_INIT_DEFAULT_QUEUE(&qc, WdfIoQueueDispatchSequential);
        qc.EvtIoDeviceControl = SimmCapControlRequest;
        status = WdfIoQueueCreate(control, &qc, WDF_NO_OBJECT_ATTRIBUTES, &queue);
    }
    if (NT_SUCCESS(status)) {
        WDF_IO_QUEUE_CONFIG_INIT(&qc, WdfIoQueueDispatchManual);
        status = WdfIoQueueCreate(control, &qc, WDF_NO_OBJECT_ATTRIBUTES, &g.PendingReads);
    }
    if (NT_SUCCESS(status)) {
        WDF_DPC_CONFIG dc;
        WDF_OBJECT_ATTRIBUTES da;
        WDF_DPC_CONFIG_INIT(&dc, SimmCapWake);
        WDF_OBJECT_ATTRIBUTES_INIT(&da);
        da.ParentObject = control;
        status = WdfDpcCreate(&dc, &da, &g.Wake);
    }
    if (!NT_SUCCESS(status)) {
        g.PendingReads = NULL;
        g.Wake = NULL;
        WdfObjectDelete(control);
        return status;
    }
    WdfControlFinishInitializing(control);
    g.Control = control;
    return STATUS_SUCCESS;
}

/* ---------------------------------------------------------------- PnP */

NTSTATUS SimmCapDeviceAdd(WDFDRIVER driver, PWDFDEVICE_INIT init)
{
    WDF_OBJECT_ATTRIBUTES attributes;
    WDF_IO_QUEUE_CONFIG qc;
    WDFDEVICE device = NULL;
    NTSTATUS status;

    WdfFdoInitSetFilter(init);
    WDF_OBJECT_ATTRIBUTES_INIT_CONTEXT_TYPE(&attributes, SIMMCAP_WRITE);
    WdfDeviceInitSetRequestAttributes(init, &attributes);

    WDF_OBJECT_ATTRIBUTES_INIT_CONTEXT_TYPE(&attributes, SIMMCAP_VOLUME);
    attributes.EvtCleanupCallback = SimmCapVolumeCleanup;
    status = WdfDeviceCreate(&init, &attributes, &device);
    if (!NT_SUCCESS(status)) {
        return status; /* the framework could not build the device; nothing of ours failed */
    }
    PSIMMCAP_VOLUME v = VolumeOf(device);
    RtlZeroMemory(v, sizeof(*v));
    v->Device = device;
    v->Lower = WdfDeviceGetIoTarget(device);
    v->VolumeId = (ULONG)InterlockedIncrement(&g.NextVolumeId);
    KeInitializeSpinLock(&v->BitmapLock);

    WDF_IO_QUEUE_CONFIG_INIT_DEFAULT_QUEUE(&qc, WdfIoQueueDispatchParallel);
    qc.PowerManaged = WdfFalse;
    qc.EvtIoWrite = SimmCapWrite;
    qc.EvtIoDeviceControl = SimmCapVolumeControl;
    status = WdfIoQueueCreate(device, &qc, WDF_NO_OBJECT_ATTRIBUTES, WDF_NO_HANDLE);
    if (!NT_SUCCESS(status)) {
        return status;
    }
    WDF_IO_QUEUE_CONFIG_INIT(&qc, WdfIoQueueDispatchSequential);
    qc.PowerManaged = WdfFalse;
    qc.EvtIoDeviceControl = SimmCapVolumePassive;
    WDF_OBJECT_ATTRIBUTES_INIT(&attributes);
    attributes.ExecutionLevel = WdfExecutionLevelPassive;
    if (!NT_SUCCESS(WdfIoQueueCreate(device, &qc, &attributes, &v->Passive))) {
        v->Passive = NULL; /* capture can't start on this volume; the volume still works */
    }

    InterlockedIncrement(&g.Volumes);
    if (g.SetupLock) {
        WdfWaitLockAcquire(g.SetupLock, NULL);
        if (g.Control == NULL) {
            (VOID)ControlCreate(driver); /* without it nothing captures, and the volume still works */
        }
        WdfWaitLockRelease(g.SetupLock);
    }
    return STATUS_SUCCESS;
}

VOID SimmCapVolumeCleanup(WDFOBJECT object)
{
    PSIMMCAP_VOLUME v = VolumeOf((WDFDEVICE)object);
    InterlockedAnd(&v->Flags, ~(LONG)SIMMCAP_VOLUME_CAPTURING);
    if (v->Bitmap) ExFreePoolWithTag(v->Bitmap, SIMMCAP_TAG);
    if (v->Spare) ExFreePoolWithTag(v->Spare, SIMMCAP_TAG);
    v->Bitmap = v->Spare = NULL;
    if (InterlockedDecrement(&g.Volumes) == 0 && g.SetupLock) {
        WdfWaitLockAcquire(g.SetupLock, NULL);
        if (g.Control) {
            WDFDEVICE control = g.Control;
            g.Wake = NULL;
            g.PendingReads = NULL;
            g.Control = NULL;
            WdfObjectDelete(control);
        }
        WdfWaitLockRelease(g.SetupLock);
    }
}

VOID SimmCapUnload(WDFDRIVER driver)
{
    UNREFERENCED_PARAMETER(driver);
    if (g.Ring.Buffer) {
        ExFreePoolWithTag(g.Ring.Buffer, SIMMCAP_TAG);
        g.Ring.Buffer = NULL;
    }
}

static VOID ReadParameters(WDFDRIVER driver)
{
    WDFKEY key = NULL;
    ULONG value = 0;
    DECLARE_CONST_UNICODE_STRING(disabled, L"Disabled");
    DECLARE_CONST_UNICODE_STRING(ring, L"RingMegabytes");
    g.RingMegabytes = SIMMCAP_RING_DEFAULT_MB;
    if (!NT_SUCCESS(WdfDriverOpenParametersRegistryKey(driver, KEY_READ, WDF_NO_OBJECT_ATTRIBUTES, &key))) {
        return;
    }
    if (NT_SUCCESS(WdfRegistryQueryULong(key, &disabled, &value))) {
        g.Disabled = value != 0;
    }
    if (NT_SUCCESS(WdfRegistryQueryULong(key, &ring, &value)) && value >= SIMMCAP_RING_MIN_MB && value <= SIMMCAP_RING_MAX_MB) {
        g.RingMegabytes = value;
    }
    WdfRegistryClose(key);
}

NTSTATUS DriverEntry(PDRIVER_OBJECT object, PUNICODE_STRING path)
{
    WDF_DRIVER_CONFIG config;
    WDFDRIVER driver = NULL;
    LARGE_INTEGER now;

    RtlZeroMemory(&g, sizeof(g));
    KeInitializeSpinLock(&g.Ring.Lock);
    KeQuerySystemTime(&now);
    g.Generation = (ULONGLONG)now.QuadPart;

    WDF_DRIVER_CONFIG_INIT(&config, SimmCapDeviceAdd);
    config.EvtDriverUnload = SimmCapUnload;
    NTSTATUS status = WdfDriverCreate(object, path, WDF_NO_OBJECT_ATTRIBUTES, &config, &driver);
    if (!NT_SUCCESS(status)) {
        return status;
    }
    ReadParameters(driver);
    if (!NT_SUCCESS(WdfWaitLockCreate(WDF_NO_OBJECT_ATTRIBUTES, &g.SetupLock))) {
        g.Disabled = TRUE; /* can't coordinate setup safely: pass-through only */
    }
    return STATUS_SUCCESS;
}
