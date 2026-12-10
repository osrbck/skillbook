//go:build !linux && !darwin

package agentack

// agyQuota: reading Antigravity's quota needs a pseudo-terminal and the Unix tools that list a
// process's ports, so on other systems its usage is not measured.
func agyQuota(binary string) *Obj { return nil }
