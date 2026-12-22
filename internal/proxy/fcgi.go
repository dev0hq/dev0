package proxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	fcgiVersion1 = 1

	fcgiBeginRequest = 1
	fcgiAbortRequest = 2
	fcgiEndRequest   = 3
	fcgiParams       = 4
	fcgiStdin        = 5
	fcgiStdout       = 6
	fcgiStderr       = 7
	fcgiData         = 8

	fcgiResponder = 1

	fcgiRequestComplete = 0

	fcgiHeaderLen       = 8
	fcgiMaxContentLen   = 65535
	fcgiMaxHeaderBytes  = 64 << 10
	fcgiMaxStderrBytes  = 16 << 10
	fcgiDefaultMaxStdin = 32 << 20
	fcgiMaxParamLen     = 1 << 20
)

var (
	// ErrInvalidFCGIRecord is returned when a FastCGI wire record fails protocol validation.
	ErrInvalidFCGIRecord = errors.New("invalid fastcgi record")
	// ErrFCGIBadResponse is returned when a FastCGI responder emits malformed HTTP/CGI headers.
	ErrFCGIBadResponse = errors.New("malformed fastcgi response")
	// ErrFCGIBodyTooLarge is returned when a streamed request body exceeds FCGIClient.MaxBodyBytes.
	ErrFCGIBodyTooLarge = errors.New("request body exceeds limit")
)

// FCGIRecord represents a single FastCGI protocol v1 record.
type FCGIRecord struct {
	Type      byte
	RequestID uint16
	Content   []byte
}

// EncodeFCGIRecord validates and writes a FastCGI v1 record with 8-byte alignment padding.
func EncodeFCGIRecord(w io.Writer, rec FCGIRecord) error {
	if !isKnownFCGIRecordType(rec.Type) {
		return fmt.Errorf("%w: unknown type %d", ErrInvalidFCGIRecord, rec.Type)
	}
	if len(rec.Content) > fcgiMaxContentLen {
		return fmt.Errorf("%w: content length %d exceeds %d", ErrInvalidFCGIRecord, len(rec.Content), fcgiMaxContentLen)
	}
	contentLen := len(rec.Content)
	padLen := (8 - (contentLen % 8)) % 8

	var hdr [fcgiHeaderLen]byte
	hdr[0] = fcgiVersion1
	hdr[1] = rec.Type
	binary.BigEndian.PutUint16(hdr[2:4], rec.RequestID)
	binary.BigEndian.PutUint16(hdr[4:6], uint16(contentLen))
	hdr[6] = byte(padLen)
	hdr[7] = 0

	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if contentLen > 0 {
		if _, err := w.Write(rec.Content); err != nil {
			return err
		}
	}
	if padLen > 0 {
		var pad [7]byte
		if _, err := w.Write(pad[:padLen]); err != nil {
			return err
		}
	}
	return nil
}

// DecodeFCGIRecord reads and strictly validates a single FastCGI v1 record including padding.
func DecodeFCGIRecord(r io.Reader) (FCGIRecord, error) {
	var hdr [fcgiHeaderLen]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return FCGIRecord{}, err
	}
	if hdr[0] != fcgiVersion1 {
		return FCGIRecord{}, fmt.Errorf("%w: unsupported version %d", ErrInvalidFCGIRecord, hdr[0])
	}
	recType := hdr[1]
	if !isKnownFCGIRecordType(recType) {
		return FCGIRecord{}, fmt.Errorf("%w: unknown type %d", ErrInvalidFCGIRecord, recType)
	}
	reqID := binary.BigEndian.Uint16(hdr[2:4])
	// uint16 guarantees contentLen is always <= fcgiMaxContentLen (65535).
	contentLen := int(binary.BigEndian.Uint16(hdr[4:6]))
	padLen := int(hdr[6])

	var content []byte
	if contentLen > 0 {
		content = make([]byte, contentLen)
		if _, err := io.ReadFull(r, content); err != nil {
			return FCGIRecord{}, err
		}
	}
	if padLen > 0 {
		var padBuf [255]byte
		if _, err := io.ReadFull(r, padBuf[:padLen]); err != nil {
			return FCGIRecord{}, err
		}
	}
	return FCGIRecord{
		Type:      recType,
		RequestID: reqID,
		Content:   content,
	}, nil
}

func isKnownFCGIRecordType(t byte) bool {
	return t >= fcgiBeginRequest && t <= fcgiData
}

func writeFCGIStream(w io.Writer, recType byte, reqID uint16, data []byte) error {
	for len(data) > 0 {
		n := min(len(data), fcgiMaxContentLen)
		if err := EncodeFCGIRecord(w, FCGIRecord{
			Type:      recType,
			RequestID: reqID,
			Content:   data[:n],
		}); err != nil {
			return err
		}
		data = data[n:]
	}
	return EncodeFCGIRecord(w, FCGIRecord{
		Type:      recType,
		RequestID: reqID,
	})
}

func encodeFCGIParams(params map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	for k, v := range params {
		if len(k) > fcgiMaxParamLen || len(v) > fcgiMaxParamLen {
			return nil, fmt.Errorf("fastcgi param %q exceeds size limit", k)
		}
		writeFCGILen(&buf, len(k))
		writeFCGILen(&buf, len(v))
		buf.WriteString(k)
		buf.WriteString(v)
	}
	return buf.Bytes(), nil
}

func writeFCGILen(buf *bytes.Buffer, n int) {
	if n < 128 {
		buf.WriteByte(byte(n))
		return
	}
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(n)|0x80000000)
	buf.Write(b[:])
}

// ResolveScriptFilename maps a request URL path to a PHP SCRIPT_FILENAME strictly confined inside docRoot.
// It handles PATH_INFO splitting for ".php/..." URLs, directory index.php resolution, and
// Laravel/Symfony/WordPress front-controller fallback to "/index.php" for clean non-file URLs.
func ResolveScriptFilename(docRoot, reqPath string) (scriptFilename, scriptName, pathInfo string, err error) {
	if reqPath == "" {
		reqPath = "/"
	}
	scriptName = reqPath
	lower := strings.ToLower(reqPath)
	isExplicitPHP := strings.HasSuffix(lower, ".php") || strings.Contains(lower, ".php/")
	if idx := strings.Index(lower, ".php/"); idx >= 0 {
		scriptName = reqPath[:idx+4]
		pathInfo = reqPath[idx+4:]
	}

	resolved, err := ResolveStaticPath(docRoot, scriptName)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !isExplicitPHP {
			return resolveFrontController(docRoot)
		}
		return "", "", "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !isExplicitPHP {
			return resolveFrontController(docRoot)
		}
		return "", "", "", err
	}
	if info.IsDir() {
		indexURL := path.Join(scriptName, "index.php")
		if !strings.HasPrefix(indexURL, "/") {
			indexURL = "/" + indexURL
		}
		resolvedIdx, err := ResolveStaticPath(docRoot, indexURL)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && indexURL != "/index.php" {
				return resolveFrontController(docRoot)
			}
			return "", "", "", err
		}
		idxInfo, err := os.Stat(resolvedIdx)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && indexURL != "/index.php" {
				return resolveFrontController(docRoot)
			}
			return "", "", "", err
		}
		if !idxInfo.Mode().IsRegular() {
			return "", "", "", ErrPathTraversal
		}
		return resolvedIdx, indexURL, "", nil
	}
	if !info.Mode().IsRegular() {
		return "", "", "", ErrPathTraversal
	}
	return resolved, scriptName, pathInfo, nil
}

func resolveFrontController(docRoot string) (scriptFilename, scriptName, pathInfo string, err error) {
	resolvedIdx, err := ResolveStaticPath(docRoot, "/index.php")
	if err != nil {
		return "", "", "", err
	}
	idxInfo, err := os.Stat(resolvedIdx)
	if err != nil {
		return "", "", "", err
	}
	if !idxInfo.Mode().IsRegular() {
		return "", "", "", ErrPathTraversal
	}
	return resolvedIdx, "/index.php", "", nil
}

// FCGIClient executes HTTP requests against a local PHP FastCGI responder.
type FCGIClient struct {
	Timeout      time.Duration
	MaxBodyBytes int64
	KeepAlive    bool
	MaxIdleConns int
	IdleTimeout  time.Duration

	poolMu     sync.Mutex
	poolClosed bool
	idle       map[string][]pooledFCGIConn
}

// ServeHTTP executes req against the FastCGI responder at addr using docRoot and writes the response to w.
// It returns bounded stderr output, whether response headers were already written, and any error.
func (c *FCGIClient) ServeHTTP(w http.ResponseWriter, req *http.Request, addr, docRoot, scriptFilename, scriptName, pathInfo string) (string, bool, error) {
	ctx := req.Context()
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	maxBody := c.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = fcgiDefaultMaxStdin
	}

	if _, err := ResolveStaticPath(docRoot, scriptName); err != nil {
		return "", false, err
	}
	if req.ContentLength > maxBody {
		return "", false, fmt.Errorf("%w: exceeds %d byte limit", ErrFCGIBodyTooLarge, maxBody)
	}

	contentLength := req.ContentLength
	if req.Body == nil || req.Body == http.NoBody {
		contentLength = 0
	}
	params := buildFCGIParams(req, docRoot, scriptFilename, scriptName, pathInfo, contentLength)
	rawParams, err := encodeFCGIParams(params)
	if err != nil {
		return "", false, err
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for attempt := 0; attempt < 2; attempt++ {
		stderr, headersSent, retry, err := c.serveOnce(ctx, w, req, addr, rawParams, maxBody, attempt == 0)
		if retry {
			continue
		}
		return stderr, headersSent, err
	}
	return "", false, errors.New("fastcgi request retries exhausted")
}

func (c *FCGIClient) serveOnce(ctx context.Context, w http.ResponseWriter, req *http.Request, addr string, rawParams []byte, maxBody int64, allowStaleRetry bool) (string, bool, bool, error) {
	conn, reused, err := c.acquireConn(ctx, addr)
	if err != nil {
		return "", false, false, err
	}
	keepConn := false
	defer func() {
		if !keepConn {
			_ = conn.Close()
		}
	}()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
	})

	const reqID uint16 = 1
	begin := make([]byte, 8)
	binary.BigEndian.PutUint16(begin[0:2], fcgiResponder)
	if c.KeepAlive {
		begin[2] = fcgiKeepConn
	}
	if err := EncodeFCGIRecord(conn, FCGIRecord{
		Type:      fcgiBeginRequest,
		RequestID: reqID,
		Content:   begin,
	}); err != nil {
		stopCancel()
		if reused && allowStaleRetry && ctx.Err() == nil {
			return "", false, true, nil
		}
		return "", false, false, err
	}

	if err := writeFCGIStream(conn, fcgiParams, reqID, rawParams); err != nil {
		stopCancel()
		if reused && allowStaleRetry && ctx.Err() == nil {
			return "", false, true, nil
		}
		return "", false, false, err
	}

	sentBytes, err := writeFCGIStreamReader(conn, fcgiStdin, reqID, req.Body, maxBody)
	if err != nil {
		stopCancel()
		if reused && allowStaleRetry && sentBytes == 0 && (req.Body == nil || req.Body == http.NoBody) && ctx.Err() == nil {
			return "", false, true, nil
		}
		return "", false, false, err
	}

	stderr, headersSent, endReceived, err := readFCGIResponse(w, req, conn, reqID)
	stopCancel()
	if err != nil {
		if reused && allowStaleRetry && !headersSent && sentBytes == 0 && (req.Body == nil || req.Body == http.NoBody) && ctx.Err() == nil {
			return "", false, true, nil
		}
		return stderr, headersSent, false, err
	}
	if endReceived && c.KeepAlive && ctx.Err() == nil {
		keepConn = true
		c.releaseConn(addr, conn)
	}
	return stderr, headersSent, false, nil
}

func buildFCGIParams(req *http.Request, docRoot, scriptFilename, scriptName, pathInfo string, contentLength int64) map[string]string {
	remoteAddr, remotePort, _ := net.SplitHostPort(req.RemoteAddr)
	_, serverPort, _ := net.SplitHostPort(req.Host)
	if serverPort == "" {
		if req.TLS != nil {
			serverPort = "443"
		} else {
			serverPort = "80"
		}
	}
	scheme := "http"
	if req.TLS != nil {
		scheme = "https"
	}
	params := map[string]string{
		"GATEWAY_INTERFACE": "CGI/1.1",
		"REQUEST_METHOD":    req.Method,
		"REQUEST_URI":       req.URL.RequestURI(),
		"REQUEST_SCHEME":    scheme,
		"QUERY_STRING":      req.URL.RawQuery,
		"SCRIPT_FILENAME":   scriptFilename,
		"SCRIPT_NAME":       scriptName,
		"DOCUMENT_ROOT":     docRoot,
		"DOCUMENT_URI":      scriptName,
		"SERVER_PROTOCOL":   req.Proto,
		"SERVER_SOFTWARE":   "dev0-native-proxy",
		"SERVER_NAME":       stripHostPort(req.Host),
		"SERVER_PORT":       serverPort,
		"HTTP_HOST":         req.Host,
		"REMOTE_ADDR":       remoteAddr,
		"REMOTE_PORT":       remotePort,
		"REDIRECT_STATUS":   "200",
	}
	if contentLength >= 0 {
		params["CONTENT_LENGTH"] = strconv.FormatInt(contentLength, 10)
	}
	if ct := req.Header.Get("Content-Type"); ct != "" {
		params["CONTENT_TYPE"] = ct
	}
	if pathInfo != "" {
		params["PATH_INFO"] = pathInfo
	}
	if req.TLS != nil {
		params["HTTPS"] = "on"
	}
	for k, vals := range req.Header {
		key := strings.ToUpper(strings.ReplaceAll(k, "-", "_"))
		if key == "HOST" || key == "CONTENT_TYPE" || key == "CONTENT_LENGTH" || key == "PROXY" {
			// Strip HTTP_PROXY to defend against httpoxy.
			continue
		}
		params["HTTP_"+key] = strings.Join(vals, ", ")
	}
	return params
}

func stripHostPort(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

func readFCGIResponse(w http.ResponseWriter, req *http.Request, r io.Reader, reqID uint16) (string, bool, bool, error) {
	var headerBuf bytes.Buffer
	var stderrBuf bytes.Buffer
	headersDone := false
	statusWritten := false
	flusher, canFlush := w.(http.Flusher)

	for {
		rec, err := DecodeFCGIRecord(r)
		if err != nil {
			if errors.Is(err, io.EOF) && statusWritten {
				return stderrBuf.String(), statusWritten, false, nil
			}
			return stderrBuf.String(), statusWritten, false, err
		}
		if rec.RequestID != reqID {
			continue
		}

		switch rec.Type {
		case fcgiStdout:
			if len(rec.Content) == 0 {
				continue
			}
			if !headersDone {
				headerBuf.Write(rec.Content)
				idx, sepLen := findCGIHeaderEnd(headerBuf.Bytes())
				if idx < 0 {
					if headerBuf.Len() > fcgiMaxHeaderBytes {
						return stderrBuf.String(), statusWritten, false, fmt.Errorf("%w: headers exceed %d bytes", ErrFCGIBadResponse, fcgiMaxHeaderBytes)
					}
					continue
				}
				rawHdr := headerBuf.Bytes()[:idx]
				remainder := headerBuf.Bytes()[idx+sepLen:]
				status, hdrs, err := parseCGIHeaders(rawHdr)
				if err != nil {
					return stderrBuf.String(), statusWritten, false, err
				}
				for k, vals := range hdrs {
					for _, v := range vals {
						w.Header().Add(k, v)
					}
				}
				w.WriteHeader(status)
				headersDone = true
				statusWritten = true
				if len(remainder) > 0 && req.Method != http.MethodHead {
					if _, err := w.Write(remainder); err != nil {
						return stderrBuf.String(), statusWritten, false, err
					}
					if canFlush {
						flusher.Flush()
					}
				}
			} else if req.Method != http.MethodHead {
				if _, err := w.Write(rec.Content); err != nil {
					return stderrBuf.String(), statusWritten, false, err
				}
				if canFlush {
					flusher.Flush()
				}
			}

		case fcgiStderr:
			if len(rec.Content) > 0 && stderrBuf.Len() < fcgiMaxStderrBytes {
				remain := fcgiMaxStderrBytes - stderrBuf.Len()
				stderrBuf.Write(rec.Content[:min(len(rec.Content), remain)])
			}

		case fcgiEndRequest:
			if len(rec.Content) < 8 {
				return stderrBuf.String(), statusWritten, false, fmt.Errorf("%w: truncated end request", ErrInvalidFCGIRecord)
			}
			protoStatus := rec.Content[4]
			if protoStatus != fcgiRequestComplete {
				return stderrBuf.String(), statusWritten, false, fmt.Errorf("fastcgi protocol error status %d", protoStatus)
			}
			if !headersDone {
				return stderrBuf.String(), statusWritten, false, fmt.Errorf("%w: missing headers before end request", ErrFCGIBadResponse)
			}
			return stderrBuf.String(), statusWritten, true, nil
		}
	}
}

func findCGIHeaderEnd(b []byte) (idx, sepLen int) {
	i1 := bytes.Index(b, []byte("\r\n\r\n"))
	i2 := bytes.Index(b, []byte("\n\n"))
	if i1 >= 0 && (i2 < 0 || i1 < i2) {
		return i1, 4
	}
	if i2 >= 0 {
		return i2, 2
	}
	return -1, 0
}

func parseCGIHeaders(raw []byte) (int, http.Header, error) {
	status := http.StatusOK
	hdrs := make(http.Header)
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 4096), fcgiMaxHeaderBytes)
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return 0, nil, fmt.Errorf("%w: invalid header line", ErrFCGIBadResponse)
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || strings.ContainsAny(k, "\r\n") || strings.ContainsAny(v, "\r\n") {
			return 0, nil, fmt.Errorf("%w: invalid header characters", ErrFCGIBadResponse)
		}
		if strings.EqualFold(k, "Status") {
			codeStr, _, _ := strings.Cut(v, " ")
			code, err := strconv.Atoi(codeStr)
			if err != nil || code < 100 || code > 599 {
				return 0, nil, fmt.Errorf("%w: invalid status %q", ErrFCGIBadResponse, v)
			}
			status = code
			continue
		}
		if isHopByHopHeader(k) {
			continue
		}
		hdrs.Add(k, v)
	}
	if err := scanner.Err(); err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrFCGIBadResponse, err)
	}
	return status, hdrs, nil
}

func isHopByHopHeader(name string) bool {
	switch strings.ToLower(name) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailer", "transfer-encoding", "upgrade":
		return true
	}
	return false
}
