//go:build windows

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	winPipePrefix    = `\\.\pipe\dev0-`
	winPipeBufSize   = 65536
	winMaxPipeLength = 256
)

var (
	modKernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procWaitNamedPipeW   = modKernel32.NewProc("WaitNamedPipeW")
	procConnectNamedPipe = modKernel32.NewProc("ConnectNamedPipe")
)

func currentUserSIDs() (userSID *windows.SID, ownerSID *windows.SID, err error) {
	token := windows.GetCurrentProcessToken()
	tu, err := token.GetTokenUser()
	if err != nil {
		return nil, nil, fmt.Errorf("query token user: %w", err)
	}
	userSID, err = tu.User.Sid.Copy()
	if err != nil {
		return nil, nil, fmt.Errorf("copy user sid: %w", err)
	}
	var needed uint32
	_ = windows.GetTokenInformation(token, windows.TokenOwner, nil, 0, &needed)
	if needed >= uint32(unsafe.Sizeof((*windows.SID)(nil))) {
		buf := make([]byte, needed)
		if err := windows.GetTokenInformation(token, windows.TokenOwner, &buf[0], needed, &needed); err == nil {
			ownerPtr := *(*(*windows.SID))(unsafe.Pointer(&buf[0]))
			if ownerPtr != nil {
				if copied, cErr := ownerPtr.Copy(); cErr == nil {
					ownerSID = copied
				}
			}
		}
	}
	return userSID, ownerSID, nil
}

// DefaultEndpoint returns the per-user Windows Named Pipe endpoint derived from the current user SID.
func DefaultEndpoint() (string, error) {
	userSID, _, err := currentUserSIDs()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(userSID.String()))
	return winPipePrefix + hex.EncodeToString(sum[:8]), nil
}

// ValidateEndpoint checks that endpoint is a safe, local dev0 per-user Named Pipe path.
func ValidateEndpoint(endpoint string) error {
	if endpoint == "" || len(endpoint) > winMaxPipeLength || hasControlChars(endpoint) {
		return fmt.Errorf("%w: invalid pipe path length or control chars", ErrEndpointInvalid)
	}
	if !strings.HasPrefix(strings.ToLower(endpoint), winPipePrefix) {
		return fmt.Errorf("%w: pipe must start with %s", ErrEndpointInvalid, winPipePrefix)
	}
	suffix := endpoint[len(winPipePrefix):]
	if suffix == "" || strings.ContainsAny(suffix, `/\:*?"<>| `) || strings.Contains(suffix, "..") {
		return fmt.Errorf("%w: invalid pipe name %q", ErrEndpointInvalid, suffix)
	}
	return nil
}

// Listen opens a per-user Named Pipe listener with a strict protected current-user SDDL DACL.
func Listen(endpoint string) (net.Listener, error) {
	if err := ValidateEndpoint(endpoint); err != nil {
		return nil, err
	}
	userSID, ownerSID, err := currentUserSIDs()
	if err != nil {
		return nil, err
	}
	namePtr, err := windows.UTF16PtrFromString(endpoint)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEndpointInvalid, err)
	}
	// Protected DACL granting full access only to the current user SID (and token owner if distinct).
	sddl := fmt.Sprintf("D:P(A;;GA;;;%s)", userSID.String())
	if ownerSID != nil && !ownerSID.Equals(userSID) {
		sddl = fmt.Sprintf("D:P(A;;GA;;;%s)(A;;GA;;;%s)", userSID.String(), ownerSID.String())
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("build pipe security descriptor: %w", err)
	}
	sa := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
		InheritHandle:      0,
	}
	closeEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("create pipe close event: %w", err)
	}
	firstHandle, err := createPipeInstance(namePtr, &sa, true)
	if err != nil {
		_ = windows.CloseHandle(closeEv)
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil, fmt.Errorf("%w: %w", ErrEndpointInUse, err)
		}
		return nil, err
	}
	return &pipeListener{
		endpoint: endpoint,
		namePtr:  namePtr,
		sa:       sa,
		sd:       sd,
		first:    firstHandle,
		closeEv:  closeEv,
	}, nil
}

func createPipeInstance(namePtr *uint16, sa *windows.SecurityAttributes, first bool) (windows.Handle, error) {
	openMode := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		openMode |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	pipeMode := uint32(windows.PIPE_TYPE_BYTE | windows.PIPE_READMODE_BYTE | windows.PIPE_WAIT | windows.PIPE_REJECT_REMOTE_CLIENTS)
	h, err := windows.CreateNamedPipe(
		namePtr,
		openMode,
		pipeMode,
		windows.PIPE_UNLIMITED_INSTANCES,
		winPipeBufSize,
		winPipeBufSize,
		0,
		sa,
	)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return h, nil
}

// Dial connects to a per-user Named Pipe and verifies its owner matches the current OS user.
func Dial(ctx context.Context, endpoint string) (net.Conn, error) {
	if err := ValidateEndpoint(endpoint); err != nil {
		return nil, err
	}
	userSID, ownerSID, err := currentUserSIDs()
	if err != nil {
		return nil, err
	}
	namePtr, err := windows.UTF16PtrFromString(endpoint)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEndpointInvalid, err)
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(
			namePtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE|windows.READ_CONTROL,
			0,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED,
			0,
		)
		if err == nil {
			if vErr := verifyPipeOwner(h, userSID, ownerSID); vErr != nil {
				_ = windows.CloseHandle(h)
				return nil, vErr
			}
			return newPipeConn(h, endpoint), nil
		}
		if errors.Is(err, windows.ERROR_PIPE_BUSY) {
			waitMS := uint32(50)
			if dl, ok := ctx.Deadline(); ok {
				rem := time.Until(dl)
				if rem <= 0 {
					return nil, context.DeadlineExceeded
				}
				if ms := uint32(rem.Milliseconds()); ms > 0 && ms < waitMS {
					waitMS = ms
				}
			}
			_, _, _ = procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(namePtr)), uintptr(waitMS))
			continue
		}
		return nil, err
	}
}

func verifyPipeOwner(h windows.Handle, userSID, ownerSID *windows.SID) error {
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("%w: verify pipe owner: %w", ErrUnauthorizedPeer, err)
	}
	pipeOwner, _, err := sd.Owner()
	if err != nil || pipeOwner == nil {
		return fmt.Errorf("%w: missing pipe owner SID", ErrUnauthorizedPeer)
	}
	if pipeOwner.Equals(userSID) {
		return nil
	}
	if ownerSID != nil && pipeOwner.Equals(ownerSID) {
		return nil
	}
	return fmt.Errorf("%w: pipe owner %s does not match current user %s", ErrUnauthorizedPeer, pipeOwner.String(), userSID.String())
}

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

type pipeListener struct {
	endpoint string
	namePtr  *uint16
	sa       windows.SecurityAttributes
	sd       *windows.SECURITY_DESCRIPTOR
	mu       sync.Mutex
	wg       sync.WaitGroup
	first    windows.Handle
	closed   atomic.Bool
	closeEv  windows.Handle
}

func (l *pipeListener) Accept() (net.Conn, error) {
	for {
		if l.closed.Load() {
			return nil, net.ErrClosed
		}
		l.mu.Lock()
		if l.closed.Load() {
			l.mu.Unlock()
			return nil, net.ErrClosed
		}
		h := l.first
		l.first = 0
		l.mu.Unlock()

		if h == 0 || h == windows.InvalidHandle {
			var err error
			h, err = createPipeInstance(l.namePtr, &l.sa, false)
			if err != nil {
				if l.closed.Load() {
					return nil, net.ErrClosed
				}
				return nil, err
			}
		}

		if err := l.waitConnect(h); err != nil {
			_ = windows.CloseHandle(h)
			if l.closed.Load() {
				return nil, net.ErrClosed
			}
			if errors.Is(err, windows.ERROR_NO_DATA) {
				// Client connected and disconnected before Accept completed; retry.
				continue
			}
			return nil, err
		}
		return newPipeConn(h, l.endpoint), nil
	}
}

func cancelOverlapped(h windows.Handle, ov *windows.Overlapped) {
	_ = windows.CancelIoEx(h, ov)
	var transferred uint32
	_ = windows.GetOverlappedResult(h, ov, &transferred, true)
}

func (l *pipeListener) waitConnect(h windows.Handle) error {
	l.mu.Lock()
	if l.closed.Load() {
		l.mu.Unlock()
		return net.ErrClosed
	}
	l.wg.Add(1)
	l.mu.Unlock()
	defer l.wg.Done()
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(ev) }()
	var ov windows.Overlapped
	ov.HEvent = ev
	r1, _, callErr := procConnectNamedPipe.Call(uintptr(h), uintptr(unsafe.Pointer(&ov)))
	if r1 != 0 {
		return nil
	}
	if errors.Is(callErr, windows.ERROR_PIPE_CONNECTED) {
		return nil
	}
	if !errors.Is(callErr, windows.ERROR_IO_PENDING) {
		return callErr
	}
	handles := [2]windows.Handle{ev, l.closeEv}
	waitRes, err := windows.WaitForMultipleObjects(handles[:], false, windows.INFINITE)
	if err != nil {
		cancelOverlapped(h, &ov)
		return err
	}
	if waitRes == windows.WAIT_OBJECT_0+1 {
		cancelOverlapped(h, &ov)
		return net.ErrClosed
	}
	var transferred uint32
	return windows.GetOverlappedResult(h, &ov, &transferred, false)
}

func (l *pipeListener) Close() error {
	if !l.closed.CompareAndSwap(false, true) {
		return nil
	}
	_ = windows.SetEvent(l.closeEv)
	l.mu.Lock()
	h := l.first
	l.first = 0
	l.mu.Unlock()
	if h != 0 && h != windows.InvalidHandle {
		_ = windows.CloseHandle(h)
	}
	l.wg.Wait()
	_ = windows.CloseHandle(l.closeEv)
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr(l.endpoint) }

type pipeConn struct {
	mu      sync.Mutex
	ioWG    sync.WaitGroup
	h       windows.Handle
	addr    pipeAddr
	closed  atomic.Bool
	readDL  atomic.Int64
	writeDL atomic.Int64
	closeEv windows.Handle
}

func newPipeConn(h windows.Handle, endpoint string) *pipeConn {
	closeEv, _ := windows.CreateEvent(nil, 1, 0, nil)
	return &pipeConn{
		h:       h,
		addr:    pipeAddr(endpoint),
		closeEv: closeEv,
	}
}

func (c *pipeConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return c.doIO(p, false, c.readDL.Load())
}

func (c *pipeConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return c.doIO(p, true, c.writeDL.Load())
}

func (c *pipeConn) doIO(p []byte, isWrite bool, deadlineNano int64) (int, error) {
	c.mu.Lock()
	if c.closed.Load() || c.h == windows.InvalidHandle || c.h == 0 {
		c.mu.Unlock()
		return 0, net.ErrClosed
	}
	c.ioWG.Add(1)
	h := c.h
	closeEv := c.closeEv
	c.mu.Unlock()
	defer c.ioWG.Done()

	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = windows.CloseHandle(ev) }()

	var ov windows.Overlapped
	ov.HEvent = ev
	var n uint32
	if isWrite {
		err = windows.WriteFile(h, p, &n, &ov)
	} else {
		err = windows.ReadFile(h, p, &n, &ov)
	}
	if err == nil {
		return int(n), nil
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return 0, mapPipeIOErr(err, isWrite)
	}

	waitMS := uint32(windows.INFINITE)
	if deadlineNano > 0 {
		rem := time.Until(time.Unix(0, deadlineNano))
		if rem <= 0 {
			cancelOverlapped(h, &ov)
			return 0, errTimeout{}
		}
		waitMS = uint32(rem.Milliseconds())
		if waitMS == 0 {
			waitMS = 1
		}
	}

	if closeEv != 0 {
		handles := [2]windows.Handle{ev, closeEv}
		res, wErr := windows.WaitForMultipleObjects(handles[:], false, waitMS)
		if wErr != nil {
			cancelOverlapped(h, &ov)
			return 0, wErr
		}
		if res == uint32(windows.WAIT_TIMEOUT) {
			cancelOverlapped(h, &ov)
			return 0, errTimeout{}
		}
		if res == windows.WAIT_OBJECT_0+1 {
			cancelOverlapped(h, &ov)
			return 0, net.ErrClosed
		}
	} else {
		res, wErr := windows.WaitForSingleObject(ev, waitMS)
		if wErr != nil {
			cancelOverlapped(h, &ov)
			return 0, wErr
		}
		if res == uint32(windows.WAIT_TIMEOUT) {
			cancelOverlapped(h, &ov)
			return 0, errTimeout{}
		}
	}

	if gErr := windows.GetOverlappedResult(h, &ov, &n, false); gErr != nil {
		return int(n), mapPipeIOErr(gErr, isWrite)
	}
	return int(n), nil
}

func mapPipeIOErr(err error, isWrite bool) error {
	if !isWrite && (errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) || errors.Is(err, syscall.ERROR_HANDLE_EOF)) {
		return io.EOF
	}
	return err
}

func (c *pipeConn) Close() error {
	c.mu.Lock()
	if !c.closed.CompareAndSwap(false, true) {
		c.mu.Unlock()
		return nil
	}
	h := c.h
	ev := c.closeEv
	c.mu.Unlock()

	if ev != 0 {
		_ = windows.SetEvent(ev)
	}
	if h != windows.InvalidHandle && h != 0 {
		_ = windows.CancelIoEx(h, nil)
	}
	c.ioWG.Wait()

	c.mu.Lock()
	c.h = windows.InvalidHandle
	c.closeEv = 0
	c.mu.Unlock()
	if h != windows.InvalidHandle && h != 0 {
		_ = windows.CloseHandle(h)
	}
	if ev != 0 {
		_ = windows.CloseHandle(ev)
	}
	return nil
}

func (c *pipeConn) LocalAddr() net.Addr  { return c.addr }
func (c *pipeConn) RemoteAddr() net.Addr { return c.addr }

func (c *pipeConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

func (c *pipeConn) SetReadDeadline(t time.Time) error {
	if t.IsZero() {
		c.readDL.Store(0)
	} else {
		c.readDL.Store(t.UnixNano())
	}
	return nil
}

func (c *pipeConn) SetWriteDeadline(t time.Time) error {
	if t.IsZero() {
		c.writeDL.Store(0)
	} else {
		c.writeDL.Store(t.UnixNano())
	}
	return nil
}

type errTimeout struct{}

func (errTimeout) Error() string   { return "i/o timeout" }
func (errTimeout) Timeout() bool   { return true }
func (errTimeout) Temporary() bool { return true }
