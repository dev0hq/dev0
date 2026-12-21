//go:build !windows

package nodemgr

import (
	"os"
	"path/filepath"
)

func platformNodeCandidates(_ string) []nodeCandidate {
	var cands []nodeCandidate

	addDir := func(dir, source string) {
		if dir == "" {
			return
		}
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			cands = append(cands, nodeCandidate{dir: dir, source: source})
		}
	}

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

	home, _ := os.UserHomeDir()

	// Homebrew (Apple Silicon & Intel) and standard system prefix
	addDir("/opt/homebrew/bin", "homebrew")
	addGlob("/opt/homebrew/opt/node*/bin", "homebrew")
	addGlob("/usr/local/opt/node*/bin", "homebrew")
	addDir("/usr/local/bin", "system")

	// nvm
	if nvmDir := os.Getenv("NVM_DIR"); nvmDir != "" {
		addGlob(filepath.Join(nvmDir, "versions", "node", "v*", "bin"), "nvm")
	}
	if home != "" {
		addGlob(filepath.Join(home, ".nvm", "versions", "node", "v*", "bin"), "nvm")
	}

	// fnm
	if fnmDir := os.Getenv("FNM_DIR"); fnmDir != "" {
		addGlob(filepath.Join(fnmDir, "node-versions", "v*", "installation", "bin"), "fnm")
	}
	if home != "" {
		addGlob(filepath.Join(home, ".local", "share", "fnm", "node-versions", "v*", "installation", "bin"), "fnm")
	}

	// Volta
	if voltaHome := os.Getenv("VOLTA_HOME"); voltaHome != "" {
		addGlob(filepath.Join(voltaHome, "tools", "image", "node", "*", "bin"), "volta")
	}
	if home != "" {
		addGlob(filepath.Join(home, ".volta", "tools", "image", "node", "*", "bin"), "volta")
	}

	// asdf
	if asdfDir := os.Getenv("ASDF_DATA_DIR"); asdfDir != "" {
		addGlob(filepath.Join(asdfDir, "installs", "nodejs", "*", "bin"), "asdf")
	}
	if home != "" {
		addGlob(filepath.Join(home, ".asdf", "installs", "nodejs", "*", "bin"), "asdf")
	}

	// mise
	if miseDir := os.Getenv("MISE_DATA_DIR"); miseDir != "" {
		addGlob(filepath.Join(miseDir, "installs", "node", "*", "bin"), "mise")
	}
	if xdgData := os.Getenv("XDG_DATA_HOME"); xdgData != "" {
		addGlob(filepath.Join(xdgData, "mise", "installs", "node", "*", "bin"), "mise")
	}
	if home != "" {
		addGlob(filepath.Join(home, ".local", "share", "mise", "installs", "node", "*", "bin"), "mise")
	}

	// Laravel Herd / Valet (macOS)
	if home != "" {
		herdRoot := filepath.Join(home, "Library", "Application Support", "Herd")
		addDir(filepath.Join(herdRoot, "bin"), "herd")
		addGlob(filepath.Join(herdRoot, "config", "nvm", "versions", "node", "v*", "bin"), "herd")
	}

	return cands
}

func nodeBinaryNames() []string {
	return []string{"node"}
}

func npmBinaryNames() []string {
	return []string{"npm"}
}

func composerPathBinaryNames() []string {
	return []string{"composer", "composer.phar"}
}

func writeComposerShim(_ string) error {
	return nil
}
