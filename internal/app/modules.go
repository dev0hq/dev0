package app

import "github.com/dev0hq/dev0/internal/logs"

// builtinModules is the single explicit list of Go modules registered into ModuleHost.
// Adding a new backend module only requires adding its constructor here.
func builtinModules(logBuf *logs.RingBuffer) []Module {
	return []Module{
		NewServicesModule(),
		NewSitesModule(),
		NewLogsModule(logBuf),
		NewSSHModule(),
		NewDBModule(),
		NewRedisModule(),
		NewHTTPModule(),
		NewReviewsModule(),
		NewTerminalModule(),
		NewSettingsModule(),
		NewWorkspacesModule(),
		NewPluginsModule(),
		NewRemotesModule(),
	}
}
