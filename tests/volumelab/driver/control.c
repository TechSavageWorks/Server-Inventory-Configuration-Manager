// A volume filesystem can consume IRP_MJ_CLEANUP before it reaches a
// storage filter. A separate, local admin-only control file gives the
// consumer a real lifetime. No read/write, arbitrary device or address API.
#include "lab.h"

static EVT_WDF_IO_IN_CALLER_CONTEXT CheckCaller;
static EVT_WDF_DEVICE_FILE_CREATE OpenControl;

typedef struct {
    BOOLEAN Closed;
} LAB_FILE;
WDF_DECLARE_CONTEXT_TYPE_WITH_NAME(LAB_FILE, LabFile)

typedef struct {
    BOOLEAN Authorized;
} LAB_ACCESS;
WDF_DECLARE_CONTEXT_TYPE_WITH_NAME(LAB_ACCESS, LabAccess)

NTSTATUS
LabCreateControl(WDFDRIVER driver, LAB_LINK *volume)
{
    DECLARE_CONST_UNICODE_STRING(acl, L"D:P(A;;GA;;;SY)(A;;GA;;;BA)");
    UNICODE_STRING name, path;
    WDF_OBJECT_ATTRIBUTES attr;
    WDF_FILEOBJECT_CONFIG files;
    WDF_IO_QUEUE_CONFIG queue;
    WDFDEVICE control;
    PWDFDEVICE_INIT init;
    NTSTATUS status;

    RtlInitUnicodeString(&name, volume->Second ? L"\\Device\\Simm909VolumeLabY" : L"\\Device\\Simm909VolumeLab");
    RtlInitUnicodeString(&path, volume->Second ? L"\\DosDevices\\Global\\Simm909VolumeLabY" :
                                                L"\\DosDevices\\Global\\Simm909VolumeLab");
    init = WdfControlDeviceInitAllocate(driver, &acl);
    if (!init) return STATUS_INSUFFICIENT_RESOURCES;
    WdfDeviceInitSetDeviceType(init, 0x9090);
    WdfDeviceInitSetCharacteristics(init, FILE_DEVICE_SECURE_OPEN, TRUE);
    WdfDeviceInitSetIoInCallerContextCallback(init, CheckCaller);
    WDF_OBJECT_ATTRIBUTES_INIT_CONTEXT_TYPE(&attr, LAB_ACCESS);
    WdfDeviceInitSetRequestAttributes(init, &attr);
    WDF_OBJECT_ATTRIBUTES_INIT_CONTEXT_TYPE(&attr, LAB_FILE);
    WDF_FILEOBJECT_CONFIG_INIT(&files, OpenControl, WDF_NO_EVENT_CALLBACK, LabCloseOwner);
    WdfDeviceInitSetFileObjectConfig(init, &files, &attr);
    status = WdfDeviceInitAssignName(init, &name);
    if (!NT_SUCCESS(status)) {
        WdfDeviceInitFree(init);
        return status;
    }
    WDF_OBJECT_ATTRIBUTES_INIT_CONTEXT_TYPE(&attr, LAB_LINK);
    attr.ExecutionLevel = WdfExecutionLevelPassive;
    attr.EvtDestroyCallback = LabDestroyLink;
    status = WdfDeviceCreate(&init, &attr, &control);
    if (!NT_SUCCESS(status)) {
        if (init) WdfDeviceInitFree(init);
        return status;
    }
    InterlockedIncrement(&volume->Log->References);
    LabLink(control)->Log = volume->Log;
    volume->Control = control;
    WDF_IO_QUEUE_CONFIG_INIT_DEFAULT_QUEUE(&queue, WdfIoQueueDispatchParallel);
    queue.PowerManaged = WdfFalse;
    queue.EvtIoDeviceControl = LabControl;
    status = WdfIoQueueCreate(control, &queue, WDF_NO_OBJECT_ATTRIBUTES, WDF_NO_HANDLE);
    if (!NT_SUCCESS(status)) return status;
    status = WdfDeviceCreateSymbolicLink(control, &path);
    if (!NT_SUCCESS(status)) return status;
    WdfControlFinishInitializing(control);
    return STATUS_SUCCESS;
}

_Use_decl_annotations_
static VOID
OpenControl(WDFDEVICE device, WDFREQUEST request, WDFFILEOBJECT file)
{
    PCUNICODE_STRING name = WdfFileObjectGetFileName(file);
    UNREFERENCED_PARAMETER(device);
    if (name && name->Length) {
        WdfRequestComplete(request, STATUS_OBJECT_NAME_INVALID);
        return;
    }
    WdfRequestComplete(request, LabGuestReady() ? STATUS_SUCCESS : STATUS_ACCESS_DENIED);
}

// Check the effective caller before queueing. The METHOD_BUFFERED request
// also requires a read/write control handle and an enabled volume privilege.
_Use_decl_annotations_
static VOID
CheckCaller(WDFDEVICE device, WDFREQUEST request)
{
    PIRP irp = WdfRequestWdmGetIrp(request);
    PIO_STACK_LOCATION stack = IoGetCurrentIrpStackLocation(irp);
    NTSTATUS status;

    if (stack->MajorFunction == IRP_MJ_DEVICE_CONTROL &&
        stack->Parameters.DeviceIoControl.IoControlCode == LAB_IOCTL) {
        if (KeGetCurrentIrql() != PASSIVE_LEVEL || irp->RequestorMode != UserMode ||
            !stack->FileObject ||
            !NT_SUCCESS(IoValidateDeviceIoControlAccess(irp, FILE_READ_DATA | FILE_WRITE_DATA)) ||
            !SeSinglePrivilegeCheck(RtlConvertLongToLuid(SE_MANAGE_VOLUME_PRIVILEGE), UserMode)) {
            WdfRequestComplete(request, STATUS_ACCESS_DENIED);
            return;
        }
        LabAccess(request)->Authorized = TRUE;
    }
    status = WdfDeviceEnqueueRequest(device, request);
    if (!NT_SUCCESS(status)) WdfRequestComplete(request, status);
}

_Use_decl_annotations_
VOID
LabCloseOwner(WDFFILEOBJECT file)
{
    LAB_LOG *log = LabLink(WdfFileObjectGetDevice(file))->Log;
    KIRQL old;

    KeAcquireSpinLock(&log->Lock, &old);
    LabFile(file)->Closed = TRUE;
    if (log->Owner == file) {
        log->DirtyValid = FALSE;
        if (log->Mode != LabLost) {
            log->Mode = LabLost;
            log->Loss = LossOwner;
            log->Detail = 0;
        }
        log->Owner = NULL;
    }
    KeReleaseSpinLock(&log->Lock, old);
}

static NTSTATUS
PeekLocked(LAB_LOG *log, ULONGLONG seq, LAB_REPLY *reply, size_t capacity)
{
    LAB_SLOT *s;
    if (log->Mode != LabActive && log->Mode != LabSealed) return STATUS_DEVICE_NOT_READY;
    // An ordered, bounded look ahead. Do not expose a hole or let a
    // short buffer mark a slot seen. Receipts remain strictly per slot.
    if (seq <= log->Ack || seq > log->Tail || seq - log->Ack > LAB_MAX_PEEK) {
        return STATUS_INVALID_PARAMETER;
    }
    if (seq != log->Ack + 1 && !Slot(log, seq - 1)->Seen) return STATUS_INVALID_DEVICE_STATE;
    s = Slot(log, seq);
    if (!s->Ready) return STATUS_SUCCESS;
    if (capacity < sizeof(*reply) + s->Length) return STATUS_BUFFER_TOO_SMALL;
    reply->Sequence = seq;
    reply->Offset = s->Offset;
    reply->Length = s->Length;
    reply->Flags = s->Flags;
    RtlCopyMemory(reply + 1, s->Data, s->Length);
    s->Seen = TRUE;
    return STATUS_SUCCESS;
}

static BOOLEAN
DirtyReadyLocked(LAB_LOG *log, WDFFILEOBJECT owner)
{
    return (BOOLEAN)(log->Mode == LabLost && log->Owner == owner && log->DirtyValid &&
        (log->Loss == LossFull || log->Loss == LossConcurrent) &&
        !log->InFlight && log->DirtyWrites != 0);
}

// The caller holds the log lock and has excluded all unfinished requests.
// Preserve the device instance and the monotonically increasing epoch.
static VOID
ResetLocked(LAB_LOG *log)
{
    log->Owner = NULL;
    log->Mode = LabOff;
    log->Ack = log->Tail = 0;
    log->Loss = log->Detail = 0;
    log->AllowParallelFlushes = FALSE;
    log->ParallelFlushes = 0;
    log->PointMode = FALSE;
    log->RawPoints = FALSE;
    log->TrimPoints = FALSE;
    log->TrimStarted = FALSE;
    RtlZeroMemory(&log->Trim, sizeof(log->Trim));
    log->UncertainFlushes = 0;
    log->Point = 0;
    log->UnsupportedCount = 0;
    RtlZeroMemory(log->Unsupported, sizeof(log->Unsupported));
    log->DsmSeen = FALSE;
    RtlZeroMemory(&log->Dsm, sizeof(log->Dsm));
    log->DirtyValid = FALSE;
    log->DirtyWrites = 0;
    log->DirtySample = 0;
    RtlZeroMemory(log->Dirty, sizeof(log->Dirty));
}

static VOID
ArmLocked(LAB_LOG *log, WDFFILEOBJECT owner, ULONG action)
{
    log->Owner = owner;
    ++log->Epoch;
    log->RawPoints = action == LabArmRawPoints;
    log->TrimPoints = action == LabArmTrimPoints;
    log->PointMode = (BOOLEAN)(log->RawPoints || log->TrimPoints || action == LabArmPoints);
    log->AllowParallelFlushes = action != LabArm;
    log->DirtyValid = TRUE;
    log->Mode = LabActive;
}

static NTSTATUS
ControlLocked(LAB_LOG *log, WDFFILEOBJECT owner, const LAB_COMMAND *cmd, LAB_REPLY *reply, size_t capacity)
{
    LAB_SLOT *s;
    NTSTATUS status;

    if (!owner || LabFile(owner)->Closed) return STATUS_FILE_CLOSED;
    if (!log->Online) return STATUS_DEVICE_NOT_READY;
    if (cmd->Version != LAB_VERSION ||
        (cmd->Action != LabAck && cmd->Action != LabPeekAt &&
         cmd->Action != LabMarkPoint && cmd->Action != LabRearmDirty &&
         cmd->Sequence)) return STATUS_INVALID_PARAMETER;

    if (cmd->Action != LabQuery) {
        if (!IsEqualGUID(&cmd->Instance, &log->Instance) || cmd->Epoch != log->Epoch) {
            return STATUS_REVISION_MISMATCH;
        }
        if (log->Owner && log->Owner != owner) return STATUS_ACCESS_DENIED;
    }
    switch (cmd->Action) {
    case LabQuery:
        break;
    case LabBeginTrim:
        // Trims during either monitored baseline read are fatal. Permit
        // the opt-in transition once, only after an idle mounted seed.
        if (!log->TrimPoints || log->TrimStarted || log->Owner != owner ||
            log->Mode != LabActive || log->InFlight || log->Ack ||
            !log->DirtyValid || log->DirtyWrites) return STATUS_INVALID_DEVICE_STATE;
        log->TrimStarted = TRUE;
        break;
    case LabReadTrim:
        if (!log->TrimPoints || log->Owner != owner || log->Mode != LabSealed ||
            log->InFlight || !log->Trim.Requests || log->Trim.After >= log->Tail ||
            log->Ack != log->Tail || log->Point != log->Tail) return STATUS_INVALID_DEVICE_STATE;
        reply->Length = sizeof(log->Trim);
        if (capacity < sizeof(*reply) + reply->Length) return STATUS_BUFFER_TOO_SMALL;
        RtlCopyMemory(reply + 1, &log->Trim, sizeof(log->Trim));
        break;
    case LabReadDirty:
        // Only the same live reader may inspect its own failed window.
        // A non-consuming sample. Require an external volume lock and
        // full readback in the supervised guest before re-seeding.
        if (!DirtyReadyLocked(log, owner)) return STATUS_INVALID_DEVICE_STATE;
        reply->Length = (ULONG)(sizeof(log->DirtyWrites) + sizeof(log->Dirty));
        if (capacity < sizeof(*reply) + reply->Length) return STATUS_BUFFER_TOO_SMALL;
        RtlCopyMemory(reply + 1, &log->DirtyWrites, sizeof(log->DirtyWrites));
        RtlCopyMemory((PUCHAR)(reply + 1) + sizeof(log->DirtyWrites),
                      log->Dirty, sizeof(log->Dirty));
        log->DirtySample = log->DirtyWrites;
        break;
    case LabRearmDirty:
        // A sample alone does not certify the image. The reader must lock
        // the volume and verify the replacement separately. No write can
        // enter between comparing the observed count and starting a new,
        // strict window. Never repair or acknowledge the previous epoch.
        if (!DirtyReadyLocked(log, owner) || log->Epoch == MAXULONGLONG ||
            cmd->Sequence != log->DirtySample || cmd->Sequence != log->DirtyWrites) {
            return STATUS_INVALID_DEVICE_STATE;
        }
        ResetLocked(log);
        ArmLocked(log, owner, LabArm);
        break;
    case LabDsmSummary:
        if (log->Mode != LabLost || log->Loss != LossControl || log->Owner != owner ||
            !log->DsmSeen) return STATUS_INVALID_DEVICE_STATE;
        reply->Length = sizeof(log->Dsm);
        if (capacity < sizeof(*reply) + reply->Length) return STATUS_BUFFER_TOO_SMALL;
        RtlCopyMemory(reply + 1, &log->Dsm, sizeof(log->Dsm));
        break;
    case LabUnsupported:
        if (log->Mode != LabLost || log->Loss != LossControl || log->Owner != owner) {
            return STATUS_INVALID_DEVICE_STATE;
        }
        reply->Length = log->UnsupportedCount * sizeof(ULONG);
        if (capacity < sizeof(*reply) + reply->Length) return STATUS_BUFFER_TOO_SMALL;
        RtlCopyMemory(reply + 1, log->Unsupported, reply->Length);
        break;
    case LabArm:
    case LabArmParallelFlushes:
    case LabArmPoints:
    case LabArmRawPoints:
    case LabArmTrimPoints:
        if (log->Mode != LabOff || log->InFlight || log->Epoch == MAXULONGLONG) {
            return STATUS_DEVICE_BUSY;
        }
        ArmLocked(log, owner, cmd->Action);
        break;
    case LabPeek:
        if (log->Mode != LabActive && log->Mode != LabSealed) return STATUS_DEVICE_NOT_READY;
        if (log->Ack == log->Tail) break;
        status = PeekLocked(log, log->Ack + 1, reply, capacity);
        if (!NT_SUCCESS(status)) return status;
        break;
    case LabPeekAt:
        status = PeekLocked(log, cmd->Sequence, reply, capacity);
        if (!NT_SUCCESS(status)) return status;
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
    case LabMarkPoint:
        // A candidate only. The holder must compare the frozen image and
        // its independent writer evidence before accepting a replica.
        // The tail's metadata is retained even after the payload is freed.
        if (!log->PointMode || log->Mode != LabActive || log->InFlight ||
            (log->TrimPoints && (!log->Trim.Requests || log->Trim.After >= log->Tail)) ||
            !cmd->Sequence || cmd->Sequence != log->Tail ||
            log->Ack != log->Tail) return STATUS_INVALID_DEVICE_STATE;
        s = Slot(log, log->Tail);
        if (!s->Ready || !s->Seen || !s->EligibleFlush ||
            s->Flags != (LabFirst | LabLast | LabFlush)) return STATUS_INVALID_DEVICE_STATE;
        log->Point = log->Tail;
        break;
    case LabSeal:
        if (log->Mode != LabActive || log->InFlight) return STATUS_DEVICE_BUSY;
        if (log->PointMode && (!log->Point || log->Point != log->Tail)) return STATUS_INVALID_DEVICE_STATE;
        log->Mode = LabSealed;
        break;
    case LabReset:
        // A lost epoch must be abandoned and re-seeded. A valid epoch
        // cannot be dropped behind the consumer's back.
        if (log->InFlight || !(log->Mode == LabLost ||
            (log->Mode == LabSealed && log->Ack == log->Tail))) return STATUS_DEVICE_BUSY;
        ResetLocked(log);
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
    reply->Detail = log->Mode == LabSealed ? log->ParallelFlushes : log->Detail;
    if (log->PointMode && (cmd->Action == LabMarkPoint || log->Mode == LabSealed)) {
        reply->Detail = log->UncertainFlushes;
    }
    if (log->PointMode && reply->Sequence && (reply->Flags & LabFlush)) {
        reply->Detail = Slot(log, reply->Sequence)->FlushAttributes;
    }
    reply->InFlight = log->InFlight;
    reply->Depth = LAB_DEPTH;
    return STATUS_SUCCESS;
}

_Use_decl_annotations_
VOID
LabControl(WDFQUEUE queue, WDFREQUEST request, size_t outLength, size_t inLength, ULONG code)
{
    WDFDEVICE device = WdfIoQueueGetDevice(queue);
    LAB_LOG *log = LabLink(device)->Log;
    LAB_COMMAND command;
    LAB_REPLY *reply;
    PVOID input;
    WDFFILEOBJECT owner;
    NTSTATUS status;
    KIRQL old;

    if (code != LAB_IOCTL || !LabAccess(request)->Authorized) {
        WdfRequestComplete(request, STATUS_ACCESS_DENIED);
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
    owner = WdfRequestGetFileObject(request);
    RtlZeroMemory(reply, sizeof(*reply));
    KeAcquireSpinLock(&log->Lock, &old);
    status = ControlLocked(log, owner, &command, reply, outLength);
    KeReleaseSpinLock(&log->Lock, old);
    WdfRequestCompleteWithInformation(request, status, NT_SUCCESS(status) ? sizeof(*reply) + reply->Length : 0);
}
