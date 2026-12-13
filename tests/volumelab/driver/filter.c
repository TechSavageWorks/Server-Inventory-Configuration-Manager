// Disposable Server 2025 guest only. No class filter, control device,
// symbolic link, physical-disk interface, or standalone write operation.
#include "lab.h"
#include "labtarget.h"
#include <initguid.h>
#include <devpkey.h>

DRIVER_INITIALIZE DriverEntry;
static EVT_WDF_DRIVER_DEVICE_ADD AddVolume;
static EVT_WDF_DEVICE_D0_EXIT PowerDown;
static EVT_WDF_DEVICE_SURPRISE_REMOVAL RemoveVolume;
static EVT_WDF_OBJECT_CONTEXT_DESTROY DestroyLog;
static EVT_WDF_IO_IN_CALLER_CONTEXT CheckCaller;

static BOOLEAN
RegistryEquals(PCWSTR path, PCWSTR value, PCWSTR expected)
{
    WCHAR data[64];
    UNICODE_STRING keyName, name, wanted, actual;
    WDFKEY key;
    NTSTATUS status;

    RtlInitUnicodeString(&keyName, path);
    RtlInitUnicodeString(&name, value);
    RtlInitUnicodeString(&wanted, expected);
    RtlInitEmptyUnicodeString(&actual, data, sizeof(data));
    status = WdfRegistryOpenKey(NULL, &keyName, KEY_QUERY_VALUE, WDF_NO_OBJECT_ATTRIBUTES, &key);
    if (!NT_SUCCESS(status)) return FALSE;
    status = WdfRegistryQueryUnicodeString(key, &name, NULL, &actual);
    WdfRegistryClose(key);
    return NT_SUCCESS(status) && RtlEqualUnicodeString(&actual, &wanted, TRUE);
}

static BOOLEAN
IsScratchVolume(PWDFDEVICE_INIT init)
{
    WDF_DEVICE_PROPERTY_DATA property;
    DEVPROPTYPE type;
    WCHAR id[200];
    UNICODE_STRING actual, expected = RTL_CONSTANT_STRING(LAB_INSTANCE);
    ULONG length;
    NTSTATUS status;

    if (!RegistryEquals(L"\\Registry\\Machine\\System\\CurrentControlSet\\Control\\ComputerName\\ComputerName",
                        L"ComputerName", L"SIMM909-SRC") ||
        !RegistryEquals(L"\\Registry\\Machine\\Hardware\\Description\\System\\BIOS",
                        L"SystemProductName", L"Virtual Machine") ||
        !RegistryEquals(L"\\Registry\\Machine\\Software\\Microsoft\\Virtual Machine\\Guest\\Parameters",
                        L"VirtualMachineName", L"SIMM909-SRC")) {
        return FALSE;
    }
    WDF_DEVICE_PROPERTY_DATA_INIT(&property, &DEVPKEY_Device_InstanceId);
    status = WdfFdoInitQueryPropertyEx(init, &property, sizeof(id), id, &length, &type);
    if (!NT_SUCCESS(status) || type != DEVPROP_TYPE_STRING ||
        length != sizeof(LAB_INSTANCE) || id[RTL_NUMBER_OF(LAB_INSTANCE) - 1] != L'\0') {
        return FALSE;
    }
    RtlInitUnicodeString(&actual, id);
    return RtlEqualUnicodeString(&actual, &expected, TRUE);
}

_Use_decl_annotations_
NTSTATUS
DriverEntry(PDRIVER_OBJECT driver, PUNICODE_STRING path)
{
    WDF_DRIVER_CONFIG config;
    WDF_DRIVER_CONFIG_INIT(&config, AddVolume);
    config.DriverPoolTag = LAB_TAG;
    return WdfDriverCreate(driver, path, WDF_NO_OBJECT_ATTRIBUTES, &config, WDF_NO_HANDLE);
}

_Use_decl_annotations_
static NTSTATUS
AddVolume(WDFDRIVER driver, PWDFDEVICE_INIT init)
{
    WDFDEVICE device;
    WDF_PNPPOWER_EVENT_CALLBACKS pnp;
    WDF_OBJECT_ATTRIBUTES attr;
    WDF_IO_QUEUE_CONFIG queue;
    LAB_LOG *log;
    NTSTATUS status;
    ULONG i;
    static const UCHAR observe[] = {
        IRP_MJ_WRITE, IRP_MJ_FLUSH_BUFFERS, IRP_MJ_CLEANUP,
        IRP_MJ_DEVICE_CONTROL, IRP_MJ_INTERNAL_DEVICE_CONTROL
    };
    UNREFERENCED_PARAMETER(driver);

    WdfFdoInitSetFilter(init);
    // Leave every other stack untouched, even on a registration mistake.
    if (!IsScratchVolume(init)) return STATUS_SUCCESS;

    WDF_PNPPOWER_EVENT_CALLBACKS_INIT(&pnp);
    pnp.EvtDeviceD0Exit = PowerDown;
    pnp.EvtDeviceSurpriseRemoval = RemoveVolume;
    WdfDeviceInitSetPnpPowerEventCallbacks(init, &pnp);
    WdfDeviceInitSetIoInCallerContextCallback(init, CheckCaller);
    for (i = 0; i < RTL_NUMBER_OF(observe); ++i) {
        status = WdfDeviceInitAssignWdmIrpPreprocessCallback(init, LabObserve, observe[i], NULL, 0);
        if (!NT_SUCCESS(status)) return status;
    }

    WDF_OBJECT_ATTRIBUTES_INIT_CONTEXT_TYPE(&attr, LAB_LOG);
    attr.EvtDestroyCallback = DestroyLog;
    status = WdfDeviceCreate(&init, &attr, &device);
    if (!NT_SUCCESS(status)) return status;
    log = LabLog(device);
    KeInitializeSpinLock(&log->Lock);
    log->Device = device;
    log->Pass.Log = log;
    status = ExUuidCreate(&log->Instance);
    if (!NT_SUCCESS(status)) return status;
    log->Slots = ExAllocatePool2(POOL_FLAG_NON_PAGED, sizeof(LAB_SLOT) * LAB_DEPTH, LAB_TAG);
    if (log->Slots == NULL) return STATUS_INSUFFICIENT_RESOURCES;

    WDF_IO_QUEUE_CONFIG_INIT_DEFAULT_QUEUE(&queue, WdfIoQueueDispatchParallel);
    queue.PowerManaged = WdfFalse;
    queue.EvtIoDeviceControl = LabControl;
    return WdfIoQueueCreate(device, &queue, WDF_NO_OBJECT_ATTRIBUTES, WDF_NO_HANDLE);
}

// Check the effective caller before queueing. The METHOD_BUFFERED request
// also requires a read/write volume handle and an enabled volume privilege.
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
    }
    status = WdfDeviceEnqueueRequest(device, request);
    if (!NT_SUCCESS(status)) WdfRequestComplete(request, status);
}

_Use_decl_annotations_
static NTSTATUS
PowerDown(WDFDEVICE device, WDF_POWER_DEVICE_STATE target)
{
    LabInvalidate(LabLog(device), LossPower, (ULONG)target);
    return STATUS_SUCCESS;
}

_Use_decl_annotations_
static VOID
RemoveVolume(WDFDEVICE device)
{
    LabInvalidate(LabLog(device), LossPower, 0);
}

_Use_decl_annotations_
static VOID
DestroyLog(WDFOBJECT object)
{
    LAB_LOG *log = LabLog((WDFDEVICE)object);
    if (log->Slots) {
        RtlSecureZeroMemory(log->Slots, sizeof(LAB_SLOT) * LAB_DEPTH);
        ExFreePoolWithTag(log->Slots, LAB_TAG);
    }
}
