package app

import (
	"fmt"
	"strings"

	"github.com/daussho/video-compress/completions"
)

type Tier struct {
	Name   string
	Height int
	Kbps   int
}

type Config struct {
	Tier                          Tier
	Target                        string
	Autocomplete                  string
	Recursive, Verbose, DryRun    bool
	CheckGPU, Update, ShowVersion bool
}

const usage = "Usage: vcompress [--tier compact|balanced|detail] [--recursive] [--verbose] [--dry-run] <file-or-directory> | --check-gpu | --update | --autocomplete bash|zsh|fish"

func Parse(args []string) (Config, error) {
	c := Config{}
	if len(args) > 0 && (args[0] == "--autocomplete" || strings.HasPrefix(args[0], "--autocomplete=")) {
		if args[0] == "--autocomplete" {
			if len(args) != 2 {
				return c, fmt.Errorf("usage: vcompress --autocomplete bash|zsh|fish")
			}
			c.Autocomplete = args[1]
		} else {
			if len(args) != 1 {
				return c, fmt.Errorf("--autocomplete must be used alone")
			}
			c.Autocomplete = strings.TrimPrefix(args[0], "--autocomplete=")
		}
		if _, err := completions.Script(c.Autocomplete); err != nil {
			return c, err
		}
		return c, nil
	}
	tier := "balanced"
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--tier":
			i++
			if i == len(args) {
				return c, fmt.Errorf("missing value for --tier")
			}
			tier = args[i]
		case strings.HasPrefix(arg, "--tier="):
			tier = strings.TrimPrefix(arg, "--tier=")
		case arg == "--recursive":
			c.Recursive = true
		case arg == "--verbose":
			c.Verbose = true
		case arg == "--dry-run":
			c.DryRun = true
		case arg == "--check-gpu":
			c.CheckGPU = true
		case arg == "--update":
			c.Update = true
		case arg == "--version":
			c.ShowVersion = true
		case arg == "--help" || arg == "-h":
			return c, fmt.Errorf("%s", usage)
		case strings.HasPrefix(arg, "-"):
			return c, fmt.Errorf("unknown option: %s", arg)
		default:
			if c.Target != "" {
				return c, fmt.Errorf("pass one file or directory")
			}
			c.Target = arg
		}
	}
	switch tier {
	case "compact":
		c.Tier = Tier{tier, 480, 450}
	case "balanced":
		c.Tier = Tier{tier, 540, 600}
	case "detail":
		c.Tier = Tier{tier, 720, 1600}
	default:
		return c, fmt.Errorf("unknown tier %q, choose compact, balanced, or detail", tier)
	}
	if c.Update || c.ShowVersion {
		if len(args) != 1 {
			return c, fmt.Errorf("--update and --version must be used alone")
		}
		return c, nil
	}
	if c.CheckGPU {
		if c.Target != "" || c.Recursive || c.Verbose || c.DryRun {
			return c, fmt.Errorf("--check-gpu accepts only --tier")
		}
		return c, nil
	}
	if c.Target == "" {
		return c, fmt.Errorf("%s", usage)
	}
	return c, nil
}
