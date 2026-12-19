//go:build !windows

package doctor

func systemCertutilExe() string {
	return "certutil"
}
