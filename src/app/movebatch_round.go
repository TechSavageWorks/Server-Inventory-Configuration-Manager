package main

// mbRoundRequest is what one round of a plan's VM asks for, whichever way
// the copy travels: this computer as the new host, or another host over the
// network. Every choice of a VM or its plan goes in here and nowhere else:
// a choice only one route knew was dropped on the other (rules 624, 637).
// The caller adds the folder, the limit and the progress of its route.
func mbRoundRequest(plan *mbPlan, vm *mbVM, m vmMachine, cutover bool) vmMoveRequest {
	settings := mbSettingsFor(plan.Settings, vm)
	return vmMoveRequest{VMID: m.ID, Name: m.Name, Datacenter: m.Datacenter, Cutover: cutover,
		Quiesce: settings.Quiesce && !cutover, EjectMedia: settings.EjectMedia,
		RemoveLeftover: vm.DropCheckpoint, LeavePhysicalRDM: mbLeavesRDM(vm)}
}
