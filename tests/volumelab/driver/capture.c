// A volatile observation window, never the source of truth after a restart.
// A gap poisons the whole window. Replication pressure cannot fail a local
// write, hold an IRP for a reader, or turn a partial trace into a good one.
#include "lab.h"
#include <ntdddisk.h>
#include <ntddvol.h>
#include <ntddstor.h>

static IO_COMPLETION_ROUTINE CompleteObservation;

static LAB_SLOT *
Slot(LAB_LOG *log, ULONGLONG sequence)
{
    return &log->Slots[(sequence - 1) % LAB_DEPTH];
}

static VOID
LoseLocked(LAB_LOG *log, ULONG reason, ULONG detail)
{
    if (log->Mode == LabActive) {
        log->Loss = reason;
        log->Detail = detail;
        log->Mode = LabLost;
    }
}

VOID
LabInvalidate(LAB_LOG *log, ULONG loss, ULONG detail)
{
    KIRQL old;
    KeAcquireSpinLock(&log->Lock, &old);
    LoseLocked(log, loss, detail);
    KeReleaseSpinLock(&log->Lock, old);
}

// Only non-mutating controls are exempt. In particular pass-through,
// offload, trim and zeroing requests can change bytes outside IRP_MJ_WRITE.
static BOOLEAN
IsQuery(ULONG code)
{
    switch (code) {
    case LAB_IOCTL:
    case IOCTL_DISK_GET_LENGTH_INFO:
    case IOCTL_DISK_GET_PARTITION_INFO:
    case IOCTL_DISK_GET_PARTITION_INFO_EX:
    case IOCTL_DISK_GET_DRIVE_GEOMETRY:
    case IOCTL_DISK_GET_DRIVE_GEOMETRY_EX:
    case IOCTL_DISK_IS_WRITABLE:
    case IOCTL_DISK_CHECK_VERIFY:
    case IOCTL_STORAGE_CHECK_VERIFY:
    case IOCTL_STORAGE_CHECK_VERIFY2:
    case IOCTL_STORAGE_GET_DEVICE_NUMBER:
    case IOCTL_STORAGE_GET_DEVICE_NUMBER_EX:
    case IOCTL_STORAGE_QUERY_PROPERTY:
    case IOCTL_VOLUME_GET_VOLUME_DISK_EXTENTS:
    case IOCTL_VOLUME_IS_OFFLINE:
    case IOCTL_VOLUME_IS_CLUSTERED:
    case IOCTL_VOLUME_SUPPORTS_ONLINE_OFFLINE:
        return TRUE;
    default:
        return FALSE;
    }
}

// Reserve every chunk of one request before exposing any part of it.
// Order concurrent disjoint writes by admission. Never guess an order for
// overlapping writes or a flush racing an unfinished write.
static LAB_PENDING *
ReserveLocked(LAB_LOG *log, ULONGLONG offset, ULONG bytes, ULONG flags)
{
    ULONGLONG n;
    LAB_SLOT *s;
    LAB_PENDING *p;
    ULONG i, parts;

    if (log->Mode != LabActive) return &log->Pass;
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
            if (!s->Ready && (((flags | s->Flags) & LabFlush) ||
                (s->Offset < offset + bytes && offset < s->Offset + s->Length))) {
                LoseLocked(log, LossConcurrent, flags);
                return &log->Pass;
            }
        }
    }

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
    LAB_LOG *log = LabLog(device);
    LAB_PENDING *p;
    ULONG flags = 0;
    ULONG code = 0;
    KIRQL old;

    switch (stack->MajorFunction) {
    case IRP_MJ_CLEANUP:
        KeAcquireSpinLock(&log->Lock, &old);
        if (log->Owner && log->Owner == stack->FileObject) {
            LoseLocked(log, LossOwner, 0);
            if (log->Mode == LabSealed) {
                log->Mode = LabLost;
                log->Loss = LossOwner;
            }
            log->Owner = NULL;
        }
        KeReleaseSpinLock(&log->Lock, old);
        break;
    case IRP_MJ_DEVICE_CONTROL:
        code = stack->Parameters.DeviceIoControl.IoControlCode;
        if (IsQuery(code)) break;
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
        p = ReserveLocked(log, (ULONGLONG)stack->Parameters.Write.ByteOffset.QuadPart,
                          stack->Parameters.Write.Length, flags);
    } else if (flags & LabFlush) {
        p = ReserveLocked(log, 0, 0, flags);
    } else {
        LoseLocked(log, LossControl, code);
        p = &log->Pass;
    }
    KeReleaseSpinLock(&log->Lock, old);

    if (p->Parts && !Sample(irp, p, FALSE)) {
        LabInvalidate(log, LossBuffer, p->Bytes);
        p = &log->Pass;
    }
    IoCopyCurrentIrpStackLocationToNext(irp);
    IoSetCompletionRoutine(irp, CompleteObservation, p, TRUE, TRUE, TRUE);
    return WdfDeviceWdmDispatchPreprocessedIrp(device, irp);
}

static NTSTATUS
ControlLocked(LAB_LOG *log, PFILE_OBJECT owner, const LAB_COMMAND *cmd, LAB_REPLY *reply, size_t capacity)
{
    LAB_SLOT *s;

    if (cmd->Version != LAB_VERSION || !owner ||
        (cmd->Action != LabAck && cmd->Sequence)) return STATUS_INVALID_PARAMETER;

    if (cmd->Action != LabQuery) {
        if (!IsEqualGUID(&cmd->Instance, &log->Instance) || cmd->Epoch != log->Epoch) {
            return STATUS_REVISION_MISMATCH;
        }
        if (log->Owner && log->Owner != owner) return STATUS_ACCESS_DENIED;
    }
    switch (cmd->Action) {
    case LabQuery:
        break;
    case LabArm:
        if (log->Mode != LabOff || log->InFlight || log->Epoch == MAXULONGLONG) {
            return STATUS_DEVICE_BUSY;
        }
        log->Owner = owner;
        ++log->Epoch;
        log->Mode = LabActive;
        break;
    case LabPeek:
        if (log->Mode != LabActive && log->Mode != LabSealed) return STATUS_DEVICE_NOT_READY;
        if (log->Ack == log->Tail) break;
        s = Slot(log, log->Ack + 1);
        if (!s->Ready) break;
        if (capacity < sizeof(*reply) + s->Length) return STATUS_BUFFER_TOO_SMALL;
        reply->Sequence = log->Ack + 1;
        reply->Offset = s->Offset;
        reply->Length = s->Length;
        reply->Flags = s->Flags;
        RtlCopyMemory(reply + 1, s->Data, s->Length);
        s->Seen = TRUE;
        break;
    case LabAck:
        if (log->Mode != LabActive && log->Mode != LabSealed) return STATUS_DEVICE_NOT_READY;
        if (!cmd->Sequence) return STATUS_INVALID_PARAMETER;
        if (cmd->Sequence == log->Ack) break; // repeated receipt
        if (cmd->Sequence != log->Ack + 1 || log->Ack == log->Tail) return STATUS_INVALID_PARAMETER;
        s = Slot(log, cmd->Sequence);
        if (!s->Ready || !s->Seen) return STATUS_INVALID_DEVICE_STATE;
        RtlSecureZeroMemory(s->Data, s->Length);
        ++log->Ack;
        break;
    case LabSeal:
        if (log->Mode != LabActive || log->InFlight) return STATUS_DEVICE_BUSY;
        log->Mode = LabSealed;
        break;
    case LabReset:
        // A lost epoch must be abandoned and re-seeded. A valid epoch
        // cannot be dropped behind the consumer's back.
        if (log->InFlight || !(log->Mode == LabLost ||
            (log->Mode == LabSealed && log->Ack == log->Tail))) return STATUS_DEVICE_BUSY;
        log->Owner = NULL;
        log->Mode = LabOff;
        log->Ack = log->Tail = 0;
        log->Loss = log->Detail = 0;
        break;
    default:
        return STATUS_INVALID_PARAMETER;
    }

    reply->Version = LAB_VERSION;
    reply->Mode = log->Mode;
    reply->Instance = log->Instance;
    reply->Epoch = log->Epoch;
    reply->Ack = log->Ack;
    reply->Tail = log->Tail;
    reply->Loss = log->Loss;
    reply->Detail = log->Detail;
    reply->InFlight = log->InFlight;
    reply->Depth = LAB_DEPTH;
    return STATUS_SUCCESS;
}

_Use_decl_annotations_
VOID
LabControl(WDFQUEUE queue, WDFREQUEST request, size_t outLength, size_t inLength, ULONG code)
{
    WDFDEVICE device = WdfIoQueueGetDevice(queue);
    LAB_LOG *log = LabLog(device);
    LAB_COMMAND command;
    LAB_REPLY *reply;
    PVOID input;
    PFILE_OBJECT owner;
    NTSTATUS status;
    KIRQL old;

    if (code != LAB_IOCTL) {
        WDF_REQUEST_SEND_OPTIONS options;
        WDF_REQUEST_SEND_OPTIONS_INIT(&options, WDF_REQUEST_SEND_OPTION_SEND_AND_FORGET);
        if (!WdfRequestSend(request, WdfDeviceGetIoTarget(device), &options)) {
            WdfRequestComplete(request, WdfRequestGetStatus(request));
        }
        return;
    }
    if (inLength != sizeof(command) || outLength < sizeof(*reply)) {
        WdfRequestComplete(request, STATUS_INFO_LENGTH_MISMATCH);
        return;
    }
    status = WdfRequestRetrieveInputBuffer(request, sizeof(command), &input, NULL);
    if (!NT_SUCCESS(status)) {
        WdfRequestComplete(request, status);
        return;
    }
    // METHOD_BUFFERED aliases input and output.
    RtlCopyMemory(&command, input, sizeof(command));
    status = WdfRequestRetrieveOutputBuffer(request, sizeof(*reply), (PVOID *)&reply, NULL);
    if (!NT_SUCCESS(status)) {
        WdfRequestComplete(request, status);
        return;
    }
    owner = IoGetCurrentIrpStackLocation(WdfRequestWdmGetIrp(request))->FileObject;
    RtlZeroMemory(reply, sizeof(*reply));
    KeAcquireSpinLock(&log->Lock, &old);
    status = ControlLocked(log, owner, &command, reply, outLength);
    KeReleaseSpinLock(&log->Lock, old);
    WdfRequestCompleteWithInformation(request, status, NT_SUCCESS(status) ? sizeof(*reply) + reply->Length : 0);
}
