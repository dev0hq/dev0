package redisx

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

const (
	// SnapshotFormatV1 identifies redacted JSONL Redis keyspace snapshots.
	SnapshotFormatV1     = "dev0-redis-snapshot/v1"
	defaultSnapshotKeys  = 500
	maxSnapshotKeys      = 2000
	maxSnapshotLineBytes = 16 << 10
	maxSnapshotBytes     = 16 << 20
	maxSnapshotPreview   = 256
	defaultDiffCap       = 500
)

// SnapshotOptions configures a bounded, cursor-SCAN Redis keyspace snapshot capture.
type SnapshotOptions struct {
	Pattern   string `json:"pattern,omitempty"`
	ShardAddr string `json:"shardAddr,omitempty"`
	MaxKeys   int    `json:"maxKeys,omitempty"`
}

// SnapshotKeyEntry is one redacted JSONL record inside a Redis keyspace snapshot.
type SnapshotKeyEntry struct {
	Format       string `json:"format,omitempty"`
	Key          string `json:"key"`
	Type         string `json:"type"`
	TTLMs        int64  `json:"ttlMs"`
	SizeBytes    int64  `json:"sizeBytes,omitempty"`
	ValuePreview string `json:"valuePreview,omitempty"`
	ValueHash    string `json:"valueHash,omitempty"`
	Redacted     bool   `json:"redacted,omitempty"`
	Shard        string `json:"shard,omitempty"`
}

// SnapshotResult returns a captured redacted JSONL snapshot and summary stats.
type SnapshotResult struct {
	ConnID     string `json:"connId"`
	Mode       string `json:"mode"`
	ShardAddr  string `json:"shardAddr,omitempty"`
	Format     string `json:"format"`
	CapturedAt string `json:"capturedAt"`
	KeyCount   int    `json:"keyCount"`
	Truncated  bool   `json:"truncated,omitempty"`
	JSONL      string `json:"jsonl"`
}

// SnapshotDiffEntry reports one added, removed, or modified key between two snapshots.
type SnapshotDiffEntry struct {
	Key        string `json:"key"`
	Change     string `json:"change"` // added | removed | changed
	TypeBefore string `json:"typeBefore,omitempty"`
	TypeAfter  string `json:"typeAfter,omitempty"`
	TTLBefore  int64  `json:"ttlBefore,omitempty"`
	TTLAfter   int64  `json:"ttlAfter,omitempty"`
	Note       string `json:"note,omitempty"`
}

// SnapshotDiffResult summarizes keyspace differences between two JSONL snapshots.
type SnapshotDiffResult struct {
	Added          int                 `json:"added"`
	Removed        int                 `json:"removed"`
	Changed        int                 `json:"changed"`
	UnchangedCount int                 `json:"unchangedCount"`
	Truncated      bool                `json:"truncated,omitempty"`
	Summary        string              `json:"summary"`
	Entries        []SnapshotDiffEntry `json:"entries"`
}

func redactSnapshotPreview(key, val string) (preview, hash string, redacted bool) {
	if isSensitiveRedisKey(key) {
		return "[REDACTED]", "", true
	}
	scrubbed := store.Redact(val)
	if scrubbed != val {
		redacted = true
	}
	sum := sha256.Sum256([]byte(scrubbed))
	hash = hex.EncodeToString(sum[:8])
	if len(scrubbed) > maxSnapshotPreview {
		scrubbed = scrubbed[:maxSnapshotPreview] + "…"
	}
	return scrubbed, hash, redacted
}

// ListClusterMasterAddrs returns sorted master shard addresses in cluster mode (or the single host:port otherwise).
func (c *Client) ListClusterMasterAddrs(ctx context.Context, conn store.DBConnection, password string) ([]string, error) {
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if cc, ok := rc.(*redis.ClusterClient); ok {
		masters, merr := collectClusterMasters(cctx, cc)
		if merr != nil {
			return nil, merr
		}
		out := make([]string, 0, len(masters))
		for _, m := range masters {
			out = append(out, m.Options().Addr)
		}
		sort.Strings(out)
		return out, nil
	}
	host := strings.TrimSpace(conn.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	port := conn.Port
	if port <= 0 {
		port = 6379
	}
	return []string{net.JoinHostPort(host, strconv.Itoa(port))}, nil
}

// CaptureKeyspaceSnapshot captures a bounded, cursor-SCAN, redacted JSONL keyspace snapshot.
func (c *Client) CaptureKeyspaceSnapshot(ctx context.Context, conn store.DBConnection, password string, opts SnapshotOptions) (SnapshotResult, error) {
	pattern := strings.TrimSpace(opts.Pattern)
	if pattern == "" {
		pattern = "*"
	}
	maxKeys := opts.MaxKeys
	if maxKeys <= 0 {
		maxKeys = defaultSnapshotKeys
	}
	if maxKeys > maxSnapshotKeys {
		maxKeys = maxSnapshotKeys
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return SnapshotResult{}, err
	}
	defer release()

	var targets []*redis.Client
	if cc, ok := rc.(*redis.ClusterClient); ok {
		masters, merr := collectClusterMasters(cctx, cc)
		if merr != nil {
			return SnapshotResult{}, merr
		}
		wantShard := strings.TrimSpace(opts.ShardAddr)
		if wantShard != "" {
			for _, m := range masters {
				if m.Options().Addr == wantShard {
					targets = []*redis.Client{m}
					break
				}
			}
			if len(targets) == 0 {
				return SnapshotResult{}, fmt.Errorf("cluster shard %q not found among discovered masters", wantShard)
			}
		} else {
			targets = masters
		}
	} else if single, ok := rc.(*redis.Client); ok {
		targets = []*redis.Client{single}
	} else {
		return SnapshotResult{}, fmt.Errorf("unsupported Redis client type for snapshot")
	}

	seen := make(map[string]struct{}, maxKeys)
	entries := make([]SnapshotKeyEntry, 0, min(maxKeys, 128))
	truncated := false
	for _, shard := range targets {
		addr := shard.Options().Addr
		var cursor uint64
		for steps := 0; steps < 64 && len(entries) < maxKeys; steps++ {
			batch, next, serr := shard.Scan(cctx, cursor, pattern, 100).Result()
			if serr != nil {
				return SnapshotResult{}, serr
			}
			newKeys := make([]string, 0, len(batch))
			for _, k := range batch {
				if _, dup := seen[k]; dup {
					continue
				}
				seen[k] = struct{}{}
				if len(entries)+len(newKeys) >= maxKeys {
					truncated = true
					break
				}
				newKeys = append(newKeys, k)
			}
			if len(newKeys) > 0 {
				metaPipe := shard.Pipeline()
				typeCmds := make([]*redis.StatusCmd, len(newKeys))
				ttlCmds := make([]*redis.DurationCmd, len(newKeys))
				memCmds := make([]*redis.IntCmd, len(newKeys))
				for i, k := range newKeys {
					typeCmds[i] = metaPipe.Type(cctx, k)
					ttlCmds[i] = metaPipe.PTTL(cctx, k)
					memCmds[i] = metaPipe.MemoryUsage(cctx, k)
				}
				_, _ = metaPipe.Exec(cctx)

				batchEntries := make([]SnapshotKeyEntry, len(newKeys))
				valPipe := shard.Pipeline()
				strCmds := make([]*redis.StringCmd, len(newKeys))
				hashCmds := make([]*redis.ScanCmd, len(newKeys))
				listCmds := make([]*redis.StringSliceCmd, len(newKeys))
				setCmds := make([]*redis.ScanCmd, len(newKeys))
				zsetCmds := make([]*redis.ZSliceCmd, len(newKeys))
				streamCmds := make([]*redis.XMessageSliceCmd, len(newKeys))
				hasValCmd := false
				for i, k := range newKeys {
					typ, _ := typeCmds[i].Result()
					ttl, _ := ttlCmds[i].Result()
					mem, _ := memCmds[i].Result()
					batchEntries[i] = SnapshotKeyEntry{
						Format:    SnapshotFormatV1,
						Key:       k,
						Type:      typ,
						TTLMs:     ttl.Milliseconds(),
						SizeBytes: mem,
						Shard:     addr,
					}
					switch typ {
					case "string":
						strCmds[i] = valPipe.GetRange(cctx, k, 0, maxRedisStringBytes-1)
						hasValCmd = true
					case "hash":
						hashCmds[i] = valPipe.HScan(cctx, k, 0, "*", maxRedisScanItems)
						hasValCmd = true
					case "list":
						listCmds[i] = valPipe.LRange(cctx, k, 0, maxRedisScanItems-1)
						hasValCmd = true
					case "set":
						setCmds[i] = valPipe.SScan(cctx, k, 0, "*", maxRedisScanItems)
						hasValCmd = true
					case "zset":
						zsetCmds[i] = valPipe.ZRangeWithScores(cctx, k, 0, maxRedisScanItems-1)
						hasValCmd = true
					case "stream":
						streamCmds[i] = valPipe.XRangeN(cctx, k, "-", "+", 50)
						hasValCmd = true
					}
				}
				if hasValCmd {
					_, _ = valPipe.Exec(cctx)
				}
				for i, k := range newKeys {
					entry := batchEntries[i]
					switch entry.Type {
					case "string":
						if val, gerr := strCmds[i].Result(); gerr == nil {
							entry.ValuePreview, entry.ValueHash, entry.Redacted = redactSnapshotPreview(k, val)
						}
					case "hash":
						if fields, _, herr := hashCmds[i].Result(); herr == nil {
							m := make(map[string]string, len(fields)/2)
							for j := 0; j+1 < len(fields); j += 2 {
								m[fields[j]] = fields[j+1]
							}
							if b, merr := json.Marshal(m); merr == nil {
								entry.ValuePreview, entry.ValueHash, entry.Redacted = redactSnapshotPreview(k, string(b))
							}
						}
					case "list":
						if items, lerr := listCmds[i].Result(); lerr == nil {
							if b, merr := json.Marshal(items); merr == nil {
								entry.ValuePreview, entry.ValueHash, entry.Redacted = redactSnapshotPreview(k, string(b))
							}
						}
					case "set":
						if members, _, serr := setCmds[i].Result(); serr == nil {
							sort.Strings(members)
							if b, merr := json.Marshal(members); merr == nil {
								entry.ValuePreview, entry.ValueHash, entry.Redacted = redactSnapshotPreview(k, string(b))
							}
						}
					case "zset":
						if z, zerr := zsetCmds[i].Result(); zerr == nil {
							if b, merr := json.Marshal(z); merr == nil {
								entry.ValuePreview, entry.ValueHash, entry.Redacted = redactSnapshotPreview(k, string(b))
							}
						}
					case "stream":
						if msgs, xerr := streamCmds[i].Result(); xerr == nil {
							if b, merr := json.Marshal(convertXMessages(msgs)); merr == nil {
								entry.ValuePreview, entry.ValueHash, entry.Redacted = redactSnapshotPreview(k, string(b))
							}
						}
					}
					entries = append(entries, entry)
				}
			}
			cursor = next
			if cursor == 0 {
				break
			}
			if steps == 63 {
				truncated = true
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	var sb strings.Builder
	for i, e := range entries {
		b, merr := json.Marshal(e)
		if merr != nil {
			continue
		}
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.Write(b)
	}
	return SnapshotResult{
		ConnID:     conn.ID,
		Mode:       normalizeRedisMode(conn.Mode),
		ShardAddr:  strings.TrimSpace(opts.ShardAddr),
		Format:     SnapshotFormatV1,
		CapturedAt: time.Now().UTC().Format(time.RFC3339),
		KeyCount:   len(entries),
		Truncated:  truncated,
		JSONL:      sb.String(),
	}, nil
}

func isDarwinSystemRootSymlink(p string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	if p != "/var" && p != "/tmp" && p != "/etc" {
		return false
	}
	target, err := os.Readlink(p)
	if err != nil {
		return false
	}
	return strings.TrimPrefix(filepath.Clean(target), "/") == "private"+p
}

func validateSnapshotPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", fmt.Errorf("invalid snapshot file path")
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
		return "", fmt.Errorf("refusing UNC snapshot path")
	}
	for _, seg := range strings.FieldsFunc(trimmed, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", fmt.Errorf("refusing path traversal in snapshot path")
		}
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid snapshot file path: %w", err)
	}
	cleanAbs := filepath.Clean(abs)
	cur := cleanAbs
	for {
		if info, lerr := os.Lstat(cur); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			if cur == cleanAbs || !isDarwinSystemRootSymlink(cur) {
				return "", fmt.Errorf("refusing symlink snapshot path %q", cur)
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return cleanAbs, nil
}

// WriteKeyspaceSnapshotFile atomically writes a redacted JSONL snapshot with 0600 permissions.
func WriteKeyspaceSnapshotFile(path, jsonl string) error {
	clean, err := validateSnapshotPath(path)
	if err != nil {
		return err
	}
	if len(jsonl) > maxSnapshotBytes {
		return fmt.Errorf("snapshot exceeds max size (%d bytes)", maxSnapshotBytes)
	}
	return fsutil.WriteAtomicTemp(filepath.Dir(clean), ".dev0-rsnap-*", clean, []byte(jsonl), 0o600)
}

// ReadKeyspaceSnapshotFile reads a JSONL snapshot file safely with symlink refusal and size cap.
func ReadKeyspaceSnapshotFile(path string) (string, error) {
	clean, err := validateSnapshotPath(path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing symlink snapshot path %q", clean)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("snapshot path %q is not a regular file", clean)
	}
	data, err := fsutil.ReadFileCapped(clean, maxSnapshotBytes)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func parseSnapshotJSONL(raw string) (map[string]SnapshotKeyEntry, error) {
	if len(raw) > maxSnapshotBytes {
		return nil, fmt.Errorf("snapshot exceeds %d byte cap", maxSnapshotBytes)
	}
	out := make(map[string]SnapshotKeyEntry)
	sc := bufio.NewScanner(strings.NewReader(raw))
	sc.Buffer(make([]byte, 4096), maxSnapshotLineBytes)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e SnapshotKeyEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("invalid snapshot JSONL at line %d: %w", lineNo, err)
		}
		if e.Key == "" {
			return nil, fmt.Errorf("snapshot JSONL line %d is missing key", lineNo)
		}
		out[e.Key] = e
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan snapshot JSONL: %w", err)
	}
	return out, nil
}

// DiffKeyspaceSnapshots compares two redacted JSONL keyspace snapshots.
func DiffKeyspaceSnapshots(baselineJSONL, candidateJSONL string, ignoreTTLDiff bool) (SnapshotDiffResult, error) {
	base, err := parseSnapshotJSONL(baselineJSONL)
	if err != nil {
		return SnapshotDiffResult{}, fmt.Errorf("baseline snapshot: %w", err)
	}
	cand, err := parseSnapshotJSONL(candidateJSONL)
	if err != nil {
		return SnapshotDiffResult{}, fmt.Errorf("candidate snapshot: %w", err)
	}
	res := SnapshotDiffResult{Entries: make([]SnapshotDiffEntry, 0)}
	keysSet := make(map[string]struct{}, len(base)+len(cand))
	for k := range base {
		keysSet[k] = struct{}{}
	}
	for k := range cand {
		keysSet[k] = struct{}{}
	}
	keys := make([]string, 0, len(keysSet))
	for k := range keysSet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	appendEntry := func(e SnapshotDiffEntry) {
		if len(res.Entries) >= defaultDiffCap {
			res.Truncated = true
			return
		}
		res.Entries = append(res.Entries, e)
	}
	for _, k := range keys {
		b, hb := base[k]
		c, hc := cand[k]
		switch {
		case !hb && hc:
			res.Added++
			appendEntry(SnapshotDiffEntry{Key: k, Change: "added", TypeAfter: c.Type, TTLAfter: c.TTLMs})
		case hb && !hc:
			res.Removed++
			appendEntry(SnapshotDiffEntry{Key: k, Change: "removed", TypeBefore: b.Type, TTLBefore: b.TTLMs})
		default:
			var reasons []string
			if b.Type != c.Type {
				reasons = append(reasons, fmt.Sprintf("type %s->%s", b.Type, c.Type))
			}
			if b.ValueHash != c.ValueHash || b.ValuePreview != c.ValuePreview || b.Redacted != c.Redacted {
				reasons = append(reasons, "value changed")
			}
			if !ignoreTTLDiff && b.TTLMs != c.TTLMs {
				reasons = append(reasons, fmt.Sprintf("ttl %dms->%dms", b.TTLMs, c.TTLMs))
			}
			if len(reasons) > 0 {
				res.Changed++
				appendEntry(SnapshotDiffEntry{
					Key: k, Change: "changed", TypeBefore: b.Type, TypeAfter: c.Type,
					TTLBefore: b.TTLMs, TTLAfter: c.TTLMs, Note: strings.Join(reasons, ", "),
				})
			} else {
				res.UnchangedCount++
			}
		}
	}
	res.Summary = fmt.Sprintf("+%d added · -%d removed · ~%d changed · %d unchanged", res.Added, res.Removed, res.Changed, res.UnchangedCount)
	return res, nil
}

// StartClusterShardMonitor opens a dedicated unpooled MONITOR stream targeting exactly one
// verified cluster master shard (or standalone server). It refuses unlisted shard addresses.
func (c *Client) StartClusterShardMonitor(ctx context.Context, connID string, conn store.DBConnection, password, shardAddr string, onLine func(string)) error {
	id := strings.TrimSpace(connID)
	if id == "" {
		return fmt.Errorf("redis connection id required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if normalizeRedisMode(conn.Mode) != "cluster" {
		return c.StartMonitor(ctx, id, conn, password, onLine)
	}
	want := strings.TrimSpace(shardAddr)
	if want == "" {
		return fmt.Errorf("cluster shard address is required for single-shard MONITOR")
	}
	addrs, err := c.ListClusterMasterAddrs(ctx, conn, password)
	if err != nil {
		return fmt.Errorf("discover cluster shards: %w", err)
	}
	allowed := false
	for _, a := range addrs {
		if a == want {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("refusing MONITOR on unlisted cluster shard %q", want)
	}

	key := monitorKey{client: c, connID: id}
	pkgMonitorMu.Lock()
	if _, exists := pkgMonitors[key]; exists {
		pkgMonitorMu.Unlock()
		return fmt.Errorf("monitor already active for connection %q", id)
	}
	monCtx, cancel := context.WithTimeout(ctx, MonitorAutoStopTTL)
	sess := &monitorSession{cancel: cancel, done: make(chan struct{})}
	pkgMonitors[key] = sess
	pkgMonitorMu.Unlock()

	cleanupKey := func() {
		pkgMonitorMu.Lock()
		if cur, ok := pkgMonitors[key]; ok && cur == sess {
			delete(pkgMonitors, key)
		}
		pkgMonitorMu.Unlock()
	}

	opts := &redis.Options{
		Addr:         want,
		Username:     strings.TrimSpace(conn.Username),
		Password:     password,
		PoolSize:     1,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  -1,
		WriteTimeout: 5 * time.Second,
	}
	if conn.SSHHostID != "" && c.dial != nil {
		sshHostID := conn.SSHHostID
		opts.Dialer = func(dctx context.Context, network, addr string) (net.Conn, error) {
			return c.dial(dctx, sshHostID, network, addr)
		}
	}
	if conn.Protocol == 3 {
		opts.Protocol = 3
	}
	if shardHost, _, herr := net.SplitHostPort(want); herr == nil {
		opts.TLSConfig = resolveRedisTLS(conn, shardHost, false)
	} else {
		opts.TLSConfig = resolveRedisTLS(conn, want, false)
	}
	single := redis.NewClient(opts)
	pingCtx, pingCancel := context.WithTimeout(monCtx, 5*time.Second)
	pingErr := single.Ping(pingCtx).Err()
	pingCancel()
	if pingErr != nil {
		_ = single.Close()
		cancel()
		cleanupKey()
		close(sess.done)
		return fmt.Errorf("shard monitor handshake failed: %w", pingErr)
	}
	ch := make(chan string, monitorChannelCap)
	cmd := single.Monitor(monCtx, ch)
	cmd.Start()

	go func() {
		defer func() {
			cmd.Stop()
			_ = single.Close()
			cancel()
			cleanupKey()
			close(sess.done)
		}()
		for {
			select {
			case <-monCtx.Done():
				return
			case raw, ok := <-ch:
				if !ok {
					return
				}
				if safe := SanitizeMonitorLine(raw); safe != "" && onLine != nil {
					onLine(safe)
				}
			}
		}
	}()
	return nil
}
