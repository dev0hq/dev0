//go:build !windows

package tray

type Callbacks struct {
	OnShow     func()
	OnStartAll func()
	OnStopAll  func()
	OnOpenDir  func()
	OnExit     func()
}

type Tray struct{}

func Start(_ string, _ Callbacks) *Tray { return &Tray{} }
func (t *Tray) Stop()                   {}
