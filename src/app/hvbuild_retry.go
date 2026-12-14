package main

// hvBuildFollowUpTargets lists the steps previewed again by themselves after
// an apply: the applied step and the step after it, or, when the apply
// failed, the applied step alone (the steps after it wait for it, and its
// fresh preview says what is left to retry).
func hvBuildFollowUpTargets(steps []hvBuildStepInfo, applied string, failed bool) []hvBuildStepInfo {
	targets := []hvBuildStepInfo{}
	for index, step := range steps {
		if step.ID != applied {
			continue
		}
		targets = append(targets, step)
		if !failed && index+1 < len(steps) {
			targets = append(targets, steps[index+1])
		}
	}
	return targets
}
