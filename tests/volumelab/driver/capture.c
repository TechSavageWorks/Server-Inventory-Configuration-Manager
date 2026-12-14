// A volatile observation window, never the source of truth after a restart.
// A gap poisons the whole window. Replication pressure cannot fail a local
// write, hold an IRP for a reader, or turn a partial trace into a good one.
#include "lab.h"
#include <mountdev.h>
#include <ntdddisk.h>
#include <ntddvol.h>
#include <ntddstor.h>

static IO_COMPLETION_ROUTINE CompleteObservation;

static VOID
LoseLocked(LAB_LOG *log, ULONG reason, ULONG detail)
{
    // Even after an ordering gap, a later unknown operation or device
    // interruption must disqualify the change map. Keep the first loss.
    if (reason != LossFull && reason != LossConcurrent) log->DirtyValid = FALSE;
    if (log->Mode == LabActive) {
        log->Loss = reason;
        log->Detail = detail;
        log->Mode = LabLost;
    }
}

// This is only a read hint for a completely new seed. Track every
// attempted write from Arm, including previously acknowledged changes,
// the request that poisons capture and later local writes. An unsuccessful
// write can over-report a page. No map can authorize an ordered receipt.
static VOID
TrackWriteLocked(LAB_LOG *log, ULONGLONG offset, ULONG bytes)
{
    ULONG page, last;
    if (!log->DirtyValid || !log->Owner ||
        (log->Mode != LabActive && log->Mode != LabLost)) return;
    if (!bytes || bytes > LAB_MAX_WRITE || offset > LAB_VOLUME_BYTES - bytes ||
        log->DirtyWrites == MAXULONGLONG) {
        log->DirtyValid = FALSE;
        return;
    }
    ++log->DirtyWrites;
    page = (ULONG)(offset / LAB_PAGE_BYTES);
    last = (ULONG)((offset + bytes - 1) / LAB_PAGE_BYTES);
    for (; page <= last; ++page) {
        log->Dirty[page / 8] |= (UCHAR)(1u << (page % 8));
    }
}

VOID
LabOnline(LAB_LOG *log, BOOLEAN online, ULONG detail)
{
    KIRQL old;
    KeAcquireSpinLock(&log->Lock, &old);
    log->Online = online;
    if (!online) LoseLocked(log, LossPower, detail);
    KeReleaseSpinLock(&log->Lock, old);
}

// Only controls known to leave volume contents unchanged are exempt.
// Pass-through, offload, trim and zeroing can change bytes outside writes.
static BOOLEAN
LeavesDataUnchanged(PIO_STACK_LOCATION stack)
{
    switch (stack->Parameters.DeviceIoControl.IoControlCode) {
    case IOCTL_DISK_MEDIA_REMOVAL:
        // NTFS changes the media ejection lock when the exclusive lock
        // is released. This control carries no write payload. Continue
        // to treat removal and power transitions as loss.
        return stack->Parameters.DeviceIoControl.InputBufferLength == sizeof(PREVENT_MEDIA_REMOVAL) &&
               stack->Parameters.DeviceIoControl.OutputBufferLength == 0;
    case IOCTL_MOUNTDEV_QUERY_DEVICE_NAME:
    case IOCTL_MOUNTDEV_QUERY_SUGGESTED_LINK_NAME:
    case IOCTL_MOUNTDEV_QUERY_UNIQUE_ID:
    case IOCTL_MOUNTDEV_QUERY_STABLE_GUID:
    case IOCTL_DISK_GET_LENGTH_INFO:
    case IOCTL_DISK_GET_PARTITION_INFO:
    case IOCTL_DISK_GET_PARTITION_INFO_EX:
    case IOCTL_DISK_GET_DRIVE_GEOMETRY:
    case IOCTL_DISK_GET_DRIVE_GEOMETRY_EX:
    case IOCTL_DISK_IS_WRITABLE:
    case IOCTL_DISK_CHECK_VERIFY:
    case IOCTL_STORAGE_CHECK_VERIFY:
    case IOCTL_STORAGE_CHECK_VERIFY2:
    case IOCTL_STORAGE_GET_HOTPLUG_INFO:
    case IOCTL_STORAGE_GET_DEVICE_NUMBER:
    case IOCTL_STORAGE_GET_DEVICE_NUMBER_EX:
    case IOCTL_STORAGE_QUERY_PROPERTY:
    case IOCTL_VOLUME_GET_VOLUME_DISK_EXTENTS:
    case IOCTL_VOLUME_GET_GPT_ATTRIBUTES:
    case IOCTL_VOLUME_IS_OFFLINE:
    case IOCTL_VOLUME_IS_CLUSTERED:
    case IOCTL_VOLUME_SUPPORTS_ONLINE_OFFLINE:
        return TRUE;
    default:
        return FALSE;
    }
}

// Preserve the original reason. While the same reader still owns a failed
// window, retain a small set of control numbers for diagnosis. Never keep
// control input, output, caller addresses or any post-loss write payload.
static VOID
UnsupportedLocked(LAB_LOG *log, ULONG code)
{
    ULONG i;
    LoseLocked(log, LossControl, code);
    if (!log->Owner || log->Mode != LabLost || log->Loss != LossControl ||
        log->UnsupportedCount >= LAB_CONTROL_LIMIT) return;
    for (i = 0; i < log->UnsupportedCount; ++i) {
        if (log->Unsupported[i] == code) return;
    }
    log->Unsupported[log->UnsupportedCount++] = code;
}

// An unfinished flush is still private. Mark it only once even if several
// writes overlap it. Never change a record that a reader could have seen.
static VOID
MarkUncertain(LAB_LOG *log, ULONG *flags)
{
    if (!(*flags & LabUncertain)) {
        *flags |= LabUncertain;
        if (log->UncertainFlushes != MAXULONG) ++log->UncertainFlushes;
    }
}

// Reserve every chunk of one request before exposing any part of it.
// Disjoint writes commute. Only point mode can retain a flush racing a
// write, and then only as a diagnostic. Never order overlapping writes.
static LAB_PENDING *
ReserveLocked(LAB_LOG *log, ULONGLONG offset, ULONG bytes, ULONG flags, ULONG flushAttributes)
{
    ULONGLONG n;
    LAB_SLOT *s;
    LAB_PENDING *p;
    ULONG i, parts;
    BOOLEAN shared = FALSE;
    BOOLEAN eligibleFlush = (BOOLEAN)((flags & LabFlush) && !flushAttributes);

    if (log->Mode != LabActive) return &log->Pass;
    if (log->PointMode && (flags & LabFlush)) {
        // The locked RAW fixture on this guest sends exactly stack flag
        // 0x02. Keep it separate from ordinary NTFS flushes. Never change
        // the IRP or treat other minor codes, flags or paging I/O as safe.
        ULONG expected = log->RawPoints ? 0x0200u : 0;
        if (flushAttributes != expected) {
            LoseLocked(log, LossFlushType, flushAttributes);
            return &log->Pass;
        }
        eligibleFlush = TRUE;
    }
    if (!(flags & LabFlush) && (!bytes || bytes > LAB_MAX_WRITE ||
        offset > LAB_VOLUME_BYTES - bytes)) {
        LoseLocked(log, LossRange, bytes);
        return &log->Pass;
    }
    parts = bytes ? (bytes + LAB_DATA_BYTES - 1) / LAB_DATA_BYTES : 1;
    if (log->Tail - log->Ack > LAB_DEPTH - parts || log->Tail >= MAXULONGLONG - parts) {
        LoseLocked(log, LossFull, parts);
        return &log->Pass;
    }
    if (log->InFlight > 1) {
        for (n = log->Ack + 1; n <= log->Tail; ++n) {
            s = Slot(log, n);
            if (s->Ready) continue;
            if (log->AllowParallelFlushes && eligibleFlush && s->EligibleFlush) {
                shared = TRUE;
                continue;
            }
            // Both directions matter. Keep scanning every slot so that a
            // concurrent flush cannot hide a conflicting data range.
            if (log->PointMode) {
                if (eligibleFlush && (s->Flags & LabData)) {
                    MarkUncertain(log, &flags);
                    continue;
                }
                if ((flags & LabData) && s->EligibleFlush) {
                    MarkUncertain(log, &s->Flags);
                    continue;
                }
            }
            if (((flags | s->Flags) & LabFlush) ||
                (s->Offset < offset + bytes && offset < s->Offset + s->Length)) {
                // Record both sides of the first conflict without keeping
                // offset, addresses or any caller's information. Low byte:
                // new flags. Next byte: unfinished slot flags. Upper half:
                // count of prior observed requests still in flight.
                ULONG detail = (flags & 0xffu) | ((s->Flags & 0xffu) << 8);
                detail |= min(log->InFlight - 1, 0xffffu) << 16;
                LoseLocked(log, LossConcurrent, detail);
                return &log->Pass;
            }
        }
    }

    if (shared && log->ParallelFlushes != MAXULONG) ++log->ParallelFlushes;
    p = &Slot(log, log->Tail + 1)->Pending;
    p->Log = log;
    p->Sequence = log->Tail + 1;
    p->Parts = parts;
    p->Bytes = bytes;
    for (i = 0; i < parts; ++i) {
        s = Slot(log, ++log->Tail);
        s->Offset = offset;
        s->Length = min(bytes, LAB_DATA_BYTES);
        s->Flags = flags | (i == 0 ? LabFirst : 0) | (i + 1 == parts ? LabLast : 0);
        s->Ready = FALSE;
        s->Seen = FALSE;
        s->EligibleFlush = eligibleFlush;
        s->FlushAttributes = flushAttributes;
        offset += s->Length;
        bytes -= s->Length;
    }
    return p;
}

// Never dereference UserBuffer. An unsupported MDL shape or a mapping
// failure loses this epoch, leaving the original IRP unmodified.
static BOOLEAN
Sample(PIRP irp, LAB_PENDING *p, BOOLEAN compare)
{
    const UCHAR *data;
    ULONG i;
    if (!p->Bytes) return TRUE;
    if (irp->MdlAddress) {
        PMDL mdl = irp->MdlAddress;
        if (mdl->Next || MmGetMdlByteCount(mdl) < p->Bytes) return FALSE;
        data = MmGetSystemAddressForMdlSafe(mdl, NormalPagePriority | MdlMappingNoExecute);
    } else if (irp->Flags & IRP_BUFFERED_IO) {
        data = irp->AssociatedIrp.SystemBuffer;
    } else {
        return FALSE;
    }
    if (!data) return FALSE;
    for (i = 0; i < p->Parts; ++i) {
        LAB_SLOT *s = Slot(p->Log, p->Sequence + i);
        if (compare) {
            if (RtlCompareMemory(s->Data, data, s->Length) != s->Length) return FALSE;
        } else {
            RtlCopyMemory(s->Data, data, s->Length);
        }
        data += s->Length;
    }
    return TRUE;
}

_Use_decl_annotations_
static NTSTATUS
CompleteObservation(PDEVICE_OBJECT device, PIRP irp, PVOID context)
{
    LAB_PENDING *p = context;
    LAB_LOG *log = p->Log;
    KIRQL old;
    ULONG i, failure = LossNone;
    UNREFERENCED_PARAMETER(device);

    if (p->Parts) {
        if (irp->IoStatus.Status != STATUS_SUCCESS ||
            (p->Bytes && irp->IoStatus.Information != p->Bytes)) {
            failure = LossCompletion;
        } else if (!Sample(irp, p, TRUE)) {
            failure = LossChanged;
        }
    }
    KeAcquireSpinLock(&log->Lock, &old);
    if (failure) {
        LoseLocked(log, failure, (ULONG)irp->IoStatus.Status);
    } else {
        for (i = 0; i < p->Parts; ++i) Slot(log, p->Sequence + i)->Ready = TRUE;
    }
    --log->InFlight;
    KeReleaseSpinLock(&log->Lock, old);
    // The first slot can be reclaimed immediately after unlocking.
    if (irp->PendingReturned) IoMarkIrpPending(irp);
    WdfObjectDereference(log->Device);
    return STATUS_CONTINUE_COMPLETION;
}

_Use_decl_annotations_
NTSTATUS
LabObserve(WDFDEVICE device, PIRP irp)
{
    PIO_STACK_LOCATION stack = IoGetCurrentIrpStackLocation(irp);
    LAB_LOG *log = LabLink(device)->Log;
    LAB_PENDING *p;
    ULONG flags = 0;
    ULONG code = 0;
    KIRQL old;

    switch (stack->MajorFunction) {
    case IRP_MJ_DEVICE_CONTROL:
        code = stack->Parameters.DeviceIoControl.IoControlCode;
        if (LeavesDataUnchanged(stack)) break;
        goto observe;
    case IRP_MJ_INTERNAL_DEVICE_CONTROL:
        code = stack->Parameters.DeviceIoControl.IoControlCode;
        goto observe;
    case IRP_MJ_WRITE:
        flags = LabData;
        if (irp->Flags & IRP_PAGING_IO) flags |= LabPaging;
        if (stack->Flags & SL_WRITE_THROUGH) flags |= LabWriteThrough;
        goto observe;
    case IRP_MJ_FLUSH_BUFFERS:
        flags = LabFlush;
        goto observe;
    }
    IoSkipCurrentIrpStackLocation(irp);
    return WdfDeviceWdmDispatchPreprocessedIrp(device, irp);

observe:
    // Count pass-through I/O too, so Arm cannot straddle an old request.
    WdfObjectReference(device);
    KeAcquireSpinLock(&log->Lock, &old);
    ++log->InFlight;
    if (flags & LabData) {
        TrackWriteLocked(log, (ULONGLONG)stack->Parameters.Write.ByteOffset.QuadPart,
                         stack->Parameters.Write.Length);
        p = ReserveLocked(log, (ULONGLONG)stack->Parameters.Write.ByteOffset.QuadPart,
                          stack->Parameters.Write.Length, flags, 0);
    } else if (flags & LabFlush) {
        p = ReserveLocked(log, 0, 0, flags,
                          (ULONG)stack->MinorFunction | ((ULONG)stack->Flags << 8) |
                          (irp->Flags & IRP_PAGING_IO ? 0x10000u : 0));
    } else {
        UnsupportedLocked(log, code);
        p = &log->Pass;
    }
    KeReleaseSpinLock(&log->Lock, old);

    if (p->Parts && !Sample(irp, p, FALSE)) {
        KeAcquireSpinLock(&log->Lock, &old);
        LoseLocked(log, LossBuffer, p->Bytes);
        KeReleaseSpinLock(&log->Lock, old);
        p = &log->Pass;
    }
    IoCopyCurrentIrpStackLocationToNext(irp);
    IoSetCompletionRoutine(irp, CompleteObservation, p, TRUE, TRUE, TRUE);
    return WdfDeviceWdmDispatchPreprocessedIrp(device, irp);
}
