package main

import "fmt"

// Job checks and the Windows copy engine must explain the same VSS
// HRESULT the same way. Keep the original code for the Windows event log.
// Values are from the Windows SDK's vsserror.h.
var vssErrorText = map[uint32]string{
	0x80042301: "VSS is in the wrong state for this step",
	0x80042302: "VSS hit an unexpected error",
	0x80042304: "The shadow copy provider is not registered",
	0x80042306: "The shadow copy provider refused the request",
	0x80042308: "A VSS object was not found",
	0x8004230C: "Shadow copies are not supported on this volume",
	0x8004230D: "The VSS object already exists",
	0x8004230E: "The shadow copy provider does not support this volume",
	0x8004230F: "The shadow copy provider failed unexpectedly",
	0x80042312: "Too many volumes are in this shadow copy set",
	0x80042313: "Windows timed out flushing writes to disk",
	0x80042314: "Windows timed out holding writes for the shadow copy",
	0x80042315: "A VSS writer failed unexpectedly",
	0x80042316: "Another shadow copy is being taken right now",
	0x80042317: "The volume already has the maximum number of shadow copies",
	0x80042318: "VSS could not contact its writers. Check the COM+ Event System and Volume Shadow Copy services",
	0x80042319: "The writer did not respond to the status request",
	0x8004231F: "There is not enough shadow copy storage space on the volume",
	0x80042320: "No shadow copies were imported",
	0x80042336: "The writer reported a partial failure",
	0x800423F0: "The shadow copy is missing volumes the writer needs",
	0x800423F1: "The writer ran out of system resources",
	0x800423F2: "Writer timed out",
	0x800423F3: "The writer reported a temporary failure",
	0x800423F4: "The writer reported a failure that needs attention before retrying",
	0x800423F5: "The writer could not complete recovery",
	0x800706BA: "The Volume Shadow Copy service of Windows is not running",
	0x800706BE: "The Volume Shadow Copy service of Windows stopped unexpectedly",
	0x800706BF: "The Volume Shadow Copy service of Windows stopped unexpectedly",
	0x80010108: "The Volume Shadow Copy service of Windows stopped unexpectedly",
	0x80070005: "Access denied (the agent must run as SYSTEM or an administrator)",
}

// vssErrSetInProgress is VSS_E_SNAPSHOT_SET_IN_PROGRESS.
const vssErrSetInProgress = 0x80042316

// vssRetries says how often a shadow copy that failed with code is tried
// again. A set that is being taken ends within a minute. When the Volume
// Shadow Copy service itself stopped or crashed, Windows starts it again for
// the next request, so that one is asked for once more (rule 491).
func vssRetries(code uint32) int {
	switch code {
	case vssErrSetInProgress:
		return 3
	case 0x800706BA, 0x800706BE, 0x800706BF, 0x80010108: // the service went away
		return 1
	}
	return 0
}

func vssProblem(code uint32, fallback string) string {
	text := vssErrorText[code]
	if text == "" {
		text = fallback
	}
	return fmt.Sprintf("%s (0x%08X)", text, code)
}

type vssError struct {
	step string
	code uint32
}

func (e vssError) Error() string {
	return e.step + ": " + vssProblem(e.code, "Volume Shadow Copy failed")
}
