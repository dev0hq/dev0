//go:build !windows

package pty

import "fmt"

func resolvePowerShellPath() string { return "powershell.exe" }

type StreamManager struct{}

func NewStreamManager() *StreamManager { return &StreamManager{} }
func (s *StreamManager) Start(_, _ string, _ []string, _, _ int, _ func(string), _ func(uint32, error)) error {
	return fmt.Errorf("ConPTY streaming is Windows-only")
}
func (s *StreamManager) Write(_, _ string) error { return fmt.Errorf("ConPTY unsupported") }
func (s *StreamManager) Resize(_ string, _, _ int) error { return nil }
func (s *StreamManager) Close(_ string) {}
func (s *StreamManager) CloseAll() {}
