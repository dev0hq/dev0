//go:build windows

package doctor

import (
	"errors"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func systemCertutilExe() string {
	if sysDir, err := windows.GetSystemWindowsDirectory(); err == nil && sysDir != "" {
		return filepath.Join(sysDir, "System32", "certutil.exe")
	}
	return `C:\Windows\System32\certutil.exe`
}

func isRootCATrusted(commonName string) (bool, error) {
	storeName, err := windows.UTF16PtrFromString("Root")
	if err != nil {
		return false, err
	}
	store, err := windows.CertOpenStore(
		windows.CERT_STORE_PROV_SYSTEM,
		0,
		0,
		windows.CERT_SYSTEM_STORE_CURRENT_USER|windows.CERT_STORE_READONLY_FLAG,
		uintptr(unsafe.Pointer(storeName)),
	)
	if err != nil {
		return false, err
	}
	defer func() { _ = windows.CertCloseStore(store, 0) }()

	var prev *windows.CertContext
	nameBuf := make([]uint16, 256)
	for {
		cert, enumErr := windows.CertEnumCertificatesInStore(store, prev)
		if cert == nil {
			if enumErr != nil && !errors.Is(enumErr, windows.Errno(windows.CRYPT_E_NOT_FOUND)) {
				return false, enumErr
			}
			return false, nil
		}
		prev = cert
		n := windows.CertGetNameString(cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &nameBuf[0], uint32(len(nameBuf)))
		if n > 1 && int(n) <= len(nameBuf) {
			if strings.EqualFold(windows.UTF16ToString(nameBuf[:n-1]), commonName) {
				_ = windows.CertFreeCertificateContext(cert)
				return true, nil
			}
		} else if int(n) > len(nameBuf) {
			big := make([]uint16, n)
			if n2 := windows.CertGetNameString(cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &big[0], n); n2 > 1 && int(n2) <= len(big) {
				if strings.EqualFold(windows.UTF16ToString(big[:n2-1]), commonName) {
					_ = windows.CertFreeCertificateContext(cert)
					return true, nil
				}
			}
		}
	}
}
