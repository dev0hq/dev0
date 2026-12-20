//go:build !windows

package nodemgr

import (
	"os"
	"path/filepath"
)

func platformNodeCandidates(_ string) []nodeCandidate {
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

	home, _ := os.UserHomeDir()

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
