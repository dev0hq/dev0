//go:build !windows

package editors

import "fmt"

func OpenStackShell(_ string, _ []string, _ map[string]string) error {
	return fmt.Errorf("stack shell launcher is Windows-only")
}
