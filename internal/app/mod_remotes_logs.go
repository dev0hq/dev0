package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxRemoteLogStreams    = 4
	remoteLogBatchInterval = 250 * time.Millisecond
	remoteLogBatchMaxLines = 64
	remoteLogChanCapacity  = 256
)

// RemoteLogStreamRunner executes a long-lived remote streaming command over SSH and calls onLine
// for each emitted line until ctx is cancelled or the remote command exits.
type RemoteLogStreamRunner func(ctx context.Context, hostID, command string, onLine func(string)) error

// RemoteLogStreamInfo describes an active bounded remote log follow stream.
type RemoteLogStreamInfo struct {
	StreamID string `json:"streamId"`
	DevboxID string `json:"devboxId"`
	Service  string `json:"service"`
	Source   string `json:"source"`
	Active   bool   `json:"active"`
}

// RemoteLogBatchEvent is emitted on EventBus and Wails events every 250ms with redacted lines.
type RemoteLogBatchEvent struct {
	StreamID string   `json:"streamId"`
	DevboxID string   `json:"devboxId"`
	Service  string   `json:"service"`
	Source   string   `json:"source"`
	Lines    []string `json:"lines"`
}

// RemoteLogEndedEvent is emitted when a remote log follow stream stops or errors out.
type RemoteLogEndedEvent struct {
	StreamID string `json:"streamId"`
	DevboxID string `json:"devboxId"`
	Service  string `json:"service"`
	Source   string `json:"source"`
	Error    string `json:"error,omitempty"`
}

type remoteLogStream struct {
	info   RemoteLogStreamInfo
	cancel context.CancelFunc
	done   chan struct{}
}

func remoteLogSource(devboxID, unit string) string {
	return fmt.Sprintf("remote:%s:%s", strings.TrimSpace(devboxID), strings.TrimSpace(unit))
}

func inferRemoteLogLevel(line string) string {
	low := strings.ToLower(line)
	switch {
	case strings.Contains(low, "error") || strings.Contains(low, "fatal") || strings.Contains(low, "panic") || strings.Contains(low, "crit"):
		return "err"
	case strings.Contains(low, "warn"):
		return "warn"
	default:
		return "info"
	}
}

func (m *RemotesModule) runSSHStream(ctx context.Context, deps Deps, hostID, command string, onLine func(string)) error {
	m.mu.RLock()
	runner := m.streamRunner
	m.mu.RUnlock()
	if runner != nil {
		return runner(ctx, hostID, command, onLine)
	}
	if deps.Host == nil {
		return errors.New("SSH module unavailable")
	}
	modAny, ok := deps.Host.Get("ssh")
	if !ok {
		return errors.New("SSH module unavailable")
	}
	sm, ok := modAny.(*SSHModule)
	if !ok {
		return errors.New("SSH module unavailable")
	}
	mgr, _, err := sm.state()
	if err != nil {
		return err
	}
	client, err := mgr.Connect(hostID)
	if err != nil {
		return wrapTOFU(err)
	}
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()

	stdout, err := session.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		return err
	}
	if err := session.Start(command); err != nil {
		return err
	}

	doneWatch := make(chan struct{})
	defer close(doneWatch)
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Close()
		case <-doneWatch:
		}
	}()

	var wg sync.WaitGroup
	scanPipe := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 4096), remote.MaxLogLineBytes*2)
		for sc.Scan() {
			if ctx.Err() != nil {
				return
			}
			onLine(sc.Text())
		}
	}
	wg.Add(2)
	go scanPipe(stdout)
	go scanPipe(stderr)
	wg.Wait()

	waitErr := session.Wait()
	if ctx.Err() != nil {
		return nil
	}
	return waitErr
}

// StreamRemoteLogs starts a bounded, cancellable, secret-redacted follow stream for a declared
// service on a trusted remote devbox and multiplexes lines into logs:live under remote:<id>:<unit>.
func (api *RemotesAPI) StreamRemoteLogs(id, service string, lines int) (RemoteLogStreamInfo, error) {
	deps, err := api.m.state()
	if err != nil {
		return RemoteLogStreamInfo{}, err
	}
	box, _, err := api.m.RequireTrusted(id)
	if err != nil {
		return RemoteLogStreamInfo{}, err
	}
	unit, err := remote.ValidateServiceName(service)
	if err != nil {
		return RemoteLogStreamInfo{}, err
	}
	if err := ensureDeclaredService(box, unit); err != nil {
		return RemoteLogStreamInfo{}, err
	}
	if strings.TrimSpace(box.SSHHostID) == "" {
		return RemoteLogStreamInfo{}, fmt.Errorf("remote devbox %q has no sshHostId configured", box.ID)
	}
	cmd, err := remote.BuildFollowLogsCommand(box.Supervisor, unit, lines)
	if err != nil {
		return RemoteLogStreamInfo{}, err
	}

	source := remoteLogSource(box.ID, unit)
	info := RemoteLogStreamInfo{
		StreamID: source,
		DevboxID: box.ID,
		Service:  unit,
		Source:   source,
		Active:   true,
	}

	api.m.mu.Lock()
	if api.m.logStreams == nil {
		api.m.logStreams = make(map[string]*remoteLogStream)
	}
	if existing, ok := api.m.logStreams[source]; ok {
		out := existing.info
		api.m.mu.Unlock()
		return out, nil
	}
	if len(api.m.logStreams) >= maxRemoteLogStreams {
		api.m.mu.Unlock()
		return RemoteLogStreamInfo{}, fmt.Errorf("maximum concurrent remote log streams (%d) reached; stop an active stream first", maxRemoteLogStreams)
	}
	ctx, cancel := context.WithCancel(nonNilContext(deps.StopCtx))
	entry := &remoteLogStream{
		info:   info,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	api.m.logStreams[source] = entry
	api.m.mu.Unlock()

	go api.m.driveRemoteLogStream(ctx, deps, box.SSHHostID, cmd, entry)
	return info, nil
}

func (m *RemotesModule) driveRemoteLogStream(ctx context.Context, deps Deps, hostID, cmd string, entry *remoteLogStream) {
	defer close(entry.done)
	defer func() {
		m.mu.Lock()
		if cur, ok := m.logStreams[entry.info.StreamID]; ok && cur == entry {
			delete(m.logStreams, entry.info.StreamID)
		}
		m.mu.Unlock()
	}()

	lineCh := make(chan string, remoteLogChanCapacity)
	flushDone := make(chan struct{})
	go func() {
		defer close(flushDone)
		ticker := time.NewTicker(remoteLogBatchInterval)
		defer ticker.Stop()

		batch := make([]string, 0, remoteLogBatchMaxLines)
		flush := func() {
			if len(batch) == 0 {
				return
			}
			out := append([]string(nil), batch...)
			batch = batch[:0]
			for _, line := range out {
				if deps.Log != nil {
					deps.Log(entry.info.Source, inferRemoteLogLevel(line), line)
				}
			}
			ev := RemoteLogBatchEvent{
				StreamID: entry.info.StreamID,
				DevboxID: entry.info.DevboxID,
				Service:  entry.info.Service,
				Source:   entry.info.Source,
				Lines:    out,
			}
			Publish(deps.Bus, "remotes:log-batch", ev)
			if deps.EventsEmit != nil {
				deps.EventsEmit("remotes:log-batch", ev)
			}
		}

		for {
			select {
			case line, ok := <-lineCh:
				if !ok {
					flush()
					return
				}
				batch = append(batch, line)
				if len(batch) >= remoteLogBatchMaxLines {
					flush()
				}
			case <-ticker.C:
				flush()
			}
		}
	}()

	runErr := m.runSSHStream(ctx, deps, hostID, cmd, func(rawLine string) {
		clean, _ := remote.SanitizeLogLine(rawLine, store.Redact)
		select {
		case lineCh <- clean:
		default:
			// Drop under flood to keep SSH reader non-blocking.
		}
	})
	close(lineCh)
	<-flushDone

	ended := RemoteLogEndedEvent{
		StreamID: entry.info.StreamID,
		DevboxID: entry.info.DevboxID,
		Service:  entry.info.Service,
		Source:   entry.info.Source,
	}
	if runErr != nil && ctx.Err() == nil {
		ended.Error = store.Redact(runErr.Error())
		m.logEvent(deps, "warn", fmt.Sprintf("remote log stream %s ended: %s", entry.info.Source, ended.Error))
	}
	Publish(deps.Bus, "remotes:log-ended", ended)
	if deps.EventsEmit != nil {
		deps.EventsEmit("remotes:log-ended", ended)
	}
}

// StopRemoteLogStream cancels an active remote log follow stream (idempotent if already stopped).
func (api *RemotesAPI) StopRemoteLogStream(streamID string) error {
	if _, err := api.m.state(); err != nil {
		return err
	}
	clean := strings.TrimSpace(streamID)
	if clean == "" {
		return nil
	}
	api.m.mu.Lock()
	entry, ok := api.m.logStreams[clean]
	if ok {
		delete(api.m.logStreams, clean)
	}
	api.m.mu.Unlock()
	if ok && entry != nil {
		entry.cancel()
		select {
		case <-entry.done:
		case <-time.After(2 * time.Second):
		}
	}
	return nil
}

// ListRemoteLogStreams returns all currently active remote log follow streams.
func (api *RemotesAPI) ListRemoteLogStreams() []RemoteLogStreamInfo {
	if _, err := api.m.state(); err != nil {
		return []RemoteLogStreamInfo{}
	}
	api.m.mu.RLock()
	out := make([]RemoteLogStreamInfo, 0, len(api.m.logStreams))
	for _, st := range api.m.logStreams {
		out = append(out, st.info)
	}
	api.m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].StreamID < out[j].StreamID
	})
	return out
}
