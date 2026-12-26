//go:build windows && amd64 && simm_volume_lab

package volumelab

// These are application commits, independent of either driver's cursor.
const (
	JointSeed       = 8
	JointLastCommit = 16
	JointFinal      = 24
	JointProofLimit = 2 * 4096
)
