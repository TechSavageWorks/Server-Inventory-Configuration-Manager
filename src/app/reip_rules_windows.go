//go:build windows

package main

import (
	"net/http"
	"strings"
)

// handleReIPRules serves /api/reip (AGENTS.md rule 219): GET lists the
// saved rule sets; POST saves or deletes one, or works out what the rules
// give each VM of the server shown in Discovery (preview, read only).
func (a *application) handleReIPRules(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	store := newReIPStore(a.update.settingsDir)
	fail := func(status int, message string) {
		writeJSON(response, status, map[string]any{"ok": false, "error": message})
	}
	capital := func(err error) string { t := err.Error(); return strings.ToUpper(t[:1]) + t[1:] + "." }
	users := func(id string) []string {
		if runner := a.plansRunner(); runner != nil {
			return runner.ReIPSetUsers(id)
		}
		return []string{}
	}
	if request.Method == http.MethodGet {
		sets, err := store.List()
		if err != nil {
			fail(http.StatusInternalServerError, capital(err))
			return
		}
		used := map[string][]string{}
		for _, set := range sets {
			used[set.ID] = users(set.ID)
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "sets": sets, "usedBy": used})
		return
	}
	var input struct {
		Action string     `json:"action"`
		Set    reipSet    `json:"set"`
		ID     string     `json:"id"`
		Server string     `json:"server"`
		Rules  []reipRule `json:"rules"`
		VMs    []cxVM     `json:"vms"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	switch input.Action {
	case "save":
		saved, err := store.Save(input.Set)
		if err != nil {
			fail(http.StatusBadRequest, capital(err))
			return
		}
		changed := []string{}
		if runner := a.plansRunner(); runner != nil {
			changed = runner.UpdateReIPSet(saved)
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "set": saved, "plansChanged": changed})
	case "delete":
		if err := store.Delete(input.ID); err != nil {
			fail(http.StatusBadRequest, capital(err))
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "plansKeepCopy": users(input.ID)})
	case "preview":
		settings := cxSettings{VMs: input.VMs, ReIP: &cxReIP{Rules: input.Rules}}
		if err := cxCheck(&settings); err != nil {
			fail(http.StatusBadRequest, capital(err))
			return
		}
		a.mu.Lock()
		inventory := a.vmware.inventoryFor(input.Server)
		if inventory == nil {
			inventory = a.vmware.inventory
		}
		var machines []vmMachine
		if inventory != nil {
			for _, vm := range input.VMs {
				for i := range inventory.VMs {
					if strings.EqualFold(inventory.VMs[i].ID, vm.VMID) {
						machines = append(machines, inventory.VMs[i])
					}
				}
			}
		}
		a.mu.Unlock()
		if inventory == nil {
			fail(http.StatusBadRequest, "Read the server these VMs are on in Discovery first.")
			return
		}
		_, results := cxResolvedVMs(&settings, machines)
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "results": results})
	default:
		fail(http.StatusBadRequest, "Unknown re-IP action.")
	}
}
