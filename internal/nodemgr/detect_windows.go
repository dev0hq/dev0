//go:build windows

package nodemgr

import (
	"os"
	"path/filepath"
)

func platformNodeCandidates(runtimesDir string) []nodeCandidate {
	var cands []nodeCandidate

	addGlob := func(pattern, source string) {
		if pattern == "" {
			return
		}
		if matches, err := filepath.Glob(pattern); err == nil {
			for _, m := range matches {
				cands = append(cands, nodeCandidate{dir: m, source: source})
			}
		}
	}

	// nvm-windows
	if nvmHome := os.Getenv("NVM_HOME"); nvmHome != "" {
		addGlob(filepath.Join(nvmHome, "v*"), "nvm-windows")
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		addGlob(filepath.Join(appData, "nvm", "v*"), "nvm-windows")
	}

	// fnm
	if fnmDir := os.Getenv("FNM_DIR"); fnmDir != "" {
		addGlob(filepath.Join(fnmDir, "node-versions", "v*", "installation"), "fnm")
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		addGlob(filepath.Join(appData, "fnm", "node-versions", "v*", "installation"), "fnm")
	}
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		addGlob(filepath.Join(localAppData, "fnm", "node-versions", "v*", "installation"), "fnm")
	}

	// Volta
	if voltaHome := os.Getenv("VOLTA_HOME"); voltaHome != "" {
		addGlob(filepath.Join(voltaHome, "tools", "image", "node", "*"), "volta")
	}
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		addGlob(filepath.Join(localAppData, "Volta", "tools", "image", "node", "*"), "volta")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		addGlob(filepath.Join(home, ".volta", "tools", "image", "node", "*"), "volta")
	}

	// Common system install location
	if progFiles := os.Getenv("ProgramFiles"); progFiles != "" {
		cands = append(cands, nodeCandidate{dir: filepath.Join(progFiles, "nodejs"), source: "system"})
	}

	return cands
}

func nodeBinaryNames() []string {
	return []string{"node.exe"}
}

func npmBinaryNames() []string {
	return []string{"npm.cmd", "npm.exe", "npm"}
}

func composerPathBinaryNames() []string {
	return []string{"composer.bat", "composer.cmd", "composer.exe", "composer", "composer.phar"}
}

func writeComposerShim(composerDir string) error {
	shimPath := filepath.Join(composerDir, "composer.bat")
	content := "@echo off\r\nphp \"%~dp0composer.phar\" %*\r\n"
	return writeFileAtomic(composerDir, "composer-bat-*.tmp", shimPath, []byte(content), 0o755)
}
