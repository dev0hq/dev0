//go:build !windows

package pty

import "fmt"

func resolvePowerShellPath() string { return "powershell.exe" }

// ShellOption describes a selectable local shell executable.
type ShellOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Path  string `json:"path"`
}

func AvailableShells() []ShellOption {
	return []ShellOption{{ID: "powershell", Label: "PowerShell 5.1", Path: "powershell.exe"}}
}

type StreamManager struct{}

func NewStreamManager() *StreamManager { return &StreamManager{} }
func (s *StreamManager) Start(_, _ string, _ []string, _, _ int, _ func(string), _ func(uint32, error)) error {
	return fmt.Errorf("ConPTY streaming is Windows-only")
}
func (s *StreamManager) StartBytes(_, _ string, _ []string, _, _ int, _ func([]byte), _ func(uint32, error)) error {
	return fmt.Errorf("ConPTY streaming is Windows-only")
}
func (s *StreamManager) StartWithShell(_, _, _ string, _ []string, _, _ int, _ func(string), _ func(uint32, error)) error {
	return fmt.Errorf("ConPTY streaming is Windows-only")
}
func (s *StreamManager) StartWithShellBytes(_, _, _ string, _ []string, _, _ int, _ func([]byte), _ func(uint32, error)) error {
	return fmt.Errorf("ConPTY streaming is Windows-only")
}
func (s *StreamManager) Write(_, _ string) error         { return fmt.Errorf("ConPTY unsupported") }
func (s *StreamManager) Resize(_ string, _, _ int) error { return nil }
func (s *StreamManager) Close(_ string)                  {}
func (s *StreamManager) CloseAll()                       {}
