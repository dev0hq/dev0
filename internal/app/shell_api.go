package app

import "github.com/dev0hq/dev0/internal/config"

// ShellAPI exposes only the safe shell RPC surface consumed by the frontend,
// keeping internal App lifecycle/wiring methods out of Wails bindings.
type ShellAPI struct {
	a *App
}

func (s *ShellAPI) Bootstrap() BootstrapPayload { return s.a.Bootstrap() }
func (s *ShellAPI) SaveConfig(next config.Config) (config.Config, error) {
	return s.a.SaveConfig(next)
}
func (s *ShellAPI) SaveLastView(view string) error { return s.a.SaveLastView(view) }
func (s *ShellAPI) OpenPath(target string) error   { return s.a.OpenPath(target) }
func (s *ShellAPI) OpenAbsoluteDir(dir string) error {
	return s.a.OpenAbsoluteDir(dir)
}
func (s *ShellAPI) PickDirectory(title, defaultDir string) (string, error) {
	return s.a.PickDirectory(title, defaultDir)
}
func (s *ShellAPI) PickFile(title, filterName, pattern string) (string, error) {
	return s.a.PickFile(title, filterName, pattern)
}
func (s *ShellAPI) ReadKnownHosts() string { return s.a.ReadKnownHosts() }
func (s *ShellAPI) RemoveKnownHost(targetLine string) (string, error) {
	return s.a.RemoveKnownHost(targetLine)
}
func (s *ShellAPI) GetSecretsHealth() string { return s.a.GetSecretsHealth() }
func (s *ShellAPI) WindowMinimize()          { s.a.WindowMinimize() }
func (s *ShellAPI) WindowToggleMaximize()    { s.a.WindowToggleMaximize() }
func (s *ShellAPI) WindowHideToTray()        { s.a.WindowHideToTray() }
func (s *ShellAPI) WindowClose()             { s.a.WindowClose() }
func (s *ShellAPI) WindowControl(windowName, action string) error {
	return s.a.WindowControl(windowName, action)
}
func (s *ShellAPI) RestoreWindow()                    { s.a.RestoreWindow() }
func (s *ShellAPI) QuitApp()                          { s.a.QuitApp() }
func (s *ShellAPI) QuitGUIOnly()                      { s.a.QuitGUIOnly() }
func (s *ShellAPI) QuitAndStopStack()                 { s.a.QuitAndStopStack() }
func (s *ShellAPI) GetAutostartStatus() (bool, error) { return s.a.GetAutostartStatus() }
func (s *ShellAPI) SaveFileWithDialog(title, defaultFilename, filterName, pattern, content string) (string, error) {
	return s.a.SaveFileWithDialog(title, defaultFilename, filterName, pattern, content)
}
func (s *ShellAPI) PickSavePath(title, defaultFilename string) (string, error) {
	return s.a.PickSavePath(title, defaultFilename)
}
func (s *ShellAPI) OpenModuleWindow(moduleId, targetId string) error {
	return s.a.OpenModuleWindow(moduleId, targetId)
}
func (s *ShellAPI) GetUpdateStatus() UpdateStatus          { return s.a.GetUpdateStatus() }
func (s *ShellAPI) CheckForUpdates() (UpdateStatus, error) { return s.a.CheckForUpdates() }
func (s *ShellAPI) InstallUpdate() error                   { return s.a.InstallUpdate() }
func (s *ShellAPI) RestartToUpdate() error                 { return s.a.RestartToUpdate() }
func (s *ShellAPI) SendTestNotification() error            { return s.a.SendTestNotification() }
func (s *ShellAPI) OpenSSHHostContextMenu(hostID, windowName string, x, y int) error {
	return s.a.OpenSSHHostContextMenu(hostID, windowName, x, y)
}
func (s *ShellAPI) SetClipboardText(text string) bool { return s.a.SetClipboardText(text) }
func (s *ShellAPI) GetClipboardText() string          { return s.a.GetClipboardText() }
func (s *ShellAPI) OpenURL(rawURL string)             { s.a.OpenURL(rawURL) }
