//go:build !windows

package doctor

import "errors"

func systemCertutilExe() string {
	return "certutil"
}

func isRootCATrusted(_ string) (bool, error) {
	return false, errors.New("unsupported platform")
}
