// Package completions embeds the shell scripts shipped with each binary.
package completions

import (
	"embed"
	"fmt"
)

//go:embed vcompress.bash vcompress.zsh vcompress.fish
var scripts embed.FS

func Script(shell string) ([]byte, error) {
	switch shell {
	case "bash", "zsh", "fish":
		return scripts.ReadFile("vcompress." + shell)
	default:
		return nil, fmt.Errorf("unsupported shell %q, choose bash, zsh, or fish", shell)
	}
}
