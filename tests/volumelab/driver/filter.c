// Disposable Windows Server guest only. No class filter, physical-disk
// interface, or standalone write operation.
#include "lab.h"
#include <ntdddisk.h>
#include <initguid.h>
#include <devpkey.h>

// Keep each complete binding contiguous so guest setup can verify the
// letter, instance and GPT identity together before registering anything.
typedef struct {
    WCHAR Letter[2];
    WCHAR Instance[RTL_NUMBER_OF(L"STORAGE\\VOLUME\\{00000000-0000-0000-0000-000000000000}#0000000001800000")];
    WCHAR Partition[RTL_NUMBER_OF(L"{00000000-0000-0000-0000-000000000000}")];
} LAB_TARGET;
#include "labtarget.h"
C_ASSERT(RTL_NUMBER_OF(Targets) == 1 || RTL_NUMBER_OF(Targets) == 2);

DRIVER_INITIALIZE DriverEntry;
static EVT_WDF_DRIVER_DEVICE_ADD AddVolume;
static EVT_WDF_DEVICE_D0_EXIT PowerDown;
static EVT_WDF_DEVICE_SURPRISE_REMOVAL RemoveVolume;
static EVT_WDF_DEVICE_D0_ENTRY PowerUp;
static EVT_WDF_OBJECT_CONTEXT_CLEANUP DeleteControl;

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

// The firmware description and Hyper-V integration properties can arrive
// after PnP starts the volume. Require all of them at every reader open.
// The computer name and exact PnP identity still gate attachment at boot.
BOOLEAN
LabGuestReady(VOID)
{
    PCWSTR path = L"\\Registry\\Machine\\Software\\Microsoft\\Virtual Machine\\Guest\\Parameters";
    PCWSTR bios = L"\\Registry\\Machine\\Hardware\\Description\\System\\BIOS";
    return RegistryEquals(bios, L"SystemProductName", L"Virtual Machine") &&
           RegistryEquals(bios, L"SystemManufacturer", L"Microsoft Corporation") &&
           RegistryEquals(path, L"VirtualMachineName", L"SIMM909-SRC") &&
           RegistryEquals(path, L"PhysicalHostName", L"DESKTOP");
}

static const LAB_TARGET *
ScratchVolume(PWDFDEVICE_INIT init)
{
    WDF_DEVICE_PROPERTY_DATA property;
    DEVPROPTYPE type;
    WCHAR id[200];
    UNICODE_STRING actual, expected;
    ULONG length, i;
    NTSTATUS status;

    if (!RegistryEquals(L"\\Registry\\Machine\\System\\CurrentControlSet\\Control\\ComputerName\\ComputerName",
                        L"ComputerName", L"SIMM909-SRC")) {
        return NULL;
    }
    WDF_DEVICE_PROPERTY_DATA_INIT(&property, &DEVPKEY_Device_InstanceId);
    status = WdfFdoInitQueryPropertyEx(init, &property, sizeof(id), id, &length, &type);
    if (!NT_SUCCESS(status) || type != DEVPROP_TYPE_STRING ||
        length != sizeof(Targets[0].Instance) || id[RTL_NUMBER_OF(Targets[0].Instance) - 1] != L'\0') {
        return NULL;
    }
    RtlInitUnicodeString(&actual, id);
    for (i = 0; i < RTL_NUMBER_OF(Targets); ++i) {
        RtlInitUnicodeString(&expected, Targets[i].Instance);
        if (RtlEqualUnicodeString(&actual, &expected, TRUE)) return &Targets[i];
    }
    return NULL;
}

_Use_decl_annotations_
NTSTATUS
DriverEntry(PDRIVER_OBJECT driver, PUNICODE_STRING path)
{
    WDF_DRIVER_CONFIG config;
    // Required before using the WDK's zeroed NX pool wrapper on Server 2016/2019.
    ExInitializeDriverRuntime(DrvRtPoolNxOptIn);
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
    LAB_LINK *link;
    LAB_LOG *log;
    const LAB_TARGET *target;
    NTSTATUS status;
    ULONG i;
    static const UCHAR observe[] = {
        IRP_MJ_WRITE, IRP_MJ_FLUSH_BUFFERS,
        IRP_MJ_DEVICE_CONTROL, IRP_MJ_INTERNAL_DEVICE_CONTROL
    };

    WdfFdoInitSetFilter(init);
    // Leave every other stack untouched, even on a registration mistake.
    target = ScratchVolume(init);
    if (!target) return STATUS_SUCCESS;

    WDF_PNPPOWER_EVENT_CALLBACKS_INIT(&pnp);
    pnp.EvtDeviceD0Entry = PowerUp;
    pnp.EvtDeviceD0Exit = PowerDown;
    pnp.EvtDeviceSurpriseRemoval = RemoveVolume;
    WdfDeviceInitSetPnpPowerEventCallbacks(init, &pnp);
    for (i = 0; i < RTL_NUMBER_OF(observe); ++i) {
        status = WdfDeviceInitAssignWdmIrpPreprocessCallback(init, LabObserve, observe[i], NULL, 0);
        if (!NT_SUCCESS(status)) return status;
    }

    WDF_OBJECT_ATTRIBUTES_INIT_CONTEXT_TYPE(&attr, LAB_LINK);
    attr.EvtCleanupCallback = DeleteControl;
    attr.EvtDestroyCallback = LabDestroyLink;
    status = WdfDeviceCreate(&init, &attr, &device);
    if (!NT_SUCCESS(status)) return status;
    link = LabLink(device);
    link->Partition = target->Partition;
    link->Second = (BOOLEAN)(target->Letter[0] == L'Y');
    log = ExAllocatePoolZero(NonPagedPoolNx, sizeof(*log), LAB_TAG);
    if (!log) return STATUS_INSUFFICIENT_RESOURCES;
    log->References = 1;
    KeInitializeSpinLock(&log->Lock);
    link->Log = log;
    log->Device = device;
    log->Pass.Log = log;
    log->TrimCompletion.Log = log;
    status = ExUuidCreate(&log->Instance);
    if (!NT_SUCCESS(status)) return status;
    log->Slots = ExAllocatePoolZero(NonPagedPoolNx, sizeof(LAB_SLOT) * LAB_DEPTH, LAB_TAG);
    if (log->Slots == NULL) return STATUS_INSUFFICIENT_RESOURCES;
    return LabCreateControl(driver, link);
}

// Hyper-V can reuse the PnP name at a given offset when a disposable
// OS disk is restored. Verify the actual GPT identity before accepting
// control requests. Never fail the local volume because observation is off.
static BOOLEAN
CheckPartition(WDFDEVICE device)
{
    UNICODE_STRING id;
    GUID expected;
    PARTITION_INFORMATION_EX info;
    WDF_MEMORY_DESCRIPTOR buffer;
    WDF_REQUEST_SEND_OPTIONS options;
    ULONG_PTR size = 0;
    NTSTATUS status;
    RtlInitUnicodeString(&id, LabLink(device)->Partition);
    if (!NT_SUCCESS(RtlGUIDFromString(&id, &expected))) return FALSE;
    RtlZeroMemory(&info, sizeof(info));
    WDF_MEMORY_DESCRIPTOR_INIT_BUFFER(&buffer, &info, sizeof(info));
    WDF_REQUEST_SEND_OPTIONS_INIT(&options, WDF_REQUEST_SEND_OPTION_TIMEOUT);
    WDF_REQUEST_SEND_OPTIONS_SET_TIMEOUT(&options, WDF_REL_TIMEOUT_IN_SEC(3));
    status = WdfIoTargetSendIoctlSynchronously(WdfDeviceGetIoTarget(device), NULL,
        IOCTL_DISK_GET_PARTITION_INFO_EX, NULL, &buffer, &options, &size);
    return status == STATUS_SUCCESS && size == sizeof(info) &&
           info.PartitionStyle == PARTITION_STYLE_GPT &&
           info.StartingOffset.QuadPart == 24LL * 1024 * 1024 &&
           info.PartitionLength.QuadPart == LAB_VOLUME_BYTES &&
           IsEqualGUID(&info.Gpt.PartitionId, &expected);
}

_Use_decl_annotations_
static NTSTATUS
PowerUp(WDFDEVICE device, WDF_POWER_DEVICE_STATE previous)
{
    UNREFERENCED_PARAMETER(previous);
    LabOnline(LabLink(device)->Log, CheckPartition(device), 0);
    return STATUS_SUCCESS;
}

_Use_decl_annotations_
static NTSTATUS
PowerDown(WDFDEVICE device, WDF_POWER_DEVICE_STATE target)
{
    LabOnline(LabLink(device)->Log, FALSE, (ULONG)target);
    return STATUS_SUCCESS;
}

_Use_decl_annotations_
static VOID
RemoveVolume(WDFDEVICE device)
{
    LabOnline(LabLink(device)->Log, FALSE, 0);
}

_Use_decl_annotations_
static VOID
DeleteControl(WDFOBJECT object)
{
    LAB_LINK *link = LabLink((WDFDEVICE)object);
    if (link->Control) {
        LabOnline(link->Log, FALSE, 0);
        WdfObjectDelete(link->Control);
    }
}

_Use_decl_annotations_
VOID
LabDestroyLink(WDFOBJECT object)
{
    LAB_LOG *log = LabLink((WDFDEVICE)object)->Log;
    if (log && InterlockedDecrement(&log->References) == 0) {
        if (log->Slots) {
            RtlSecureZeroMemory(log->Slots, sizeof(LAB_SLOT) * LAB_DEPTH);
            ExFreePoolWithTag(log->Slots, LAB_TAG);
        }
        ExFreePoolWithTag(log, LAB_TAG);
    }
}
