package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/daussho/video-compress/completions"
)

type Tier struct {
	Name   string
	Height int
	Kbps   int
}

type Config struct {
	SegmentDuration                   time.Duration
	Tier                              Tier
	Target                            string
	Autocomplete                      string
	Recursive, Verbose, DryRun, Remux bool
	CheckGPU, Update, ShowVersion     bool
	Fast                              bool
}

const usage = "Usage: vcompress [--tier compact|balanced|detail] [--fast] [--recursive] [--verbose] [--dry-run] [--multi-gpu[=duration] | --multigpu duration] <file-or-directory> | --remux [--recursive] [--verbose] [--dry-run] <.ts-file-or-directory> | --check-gpu | --update | --autocomplete bash|zsh|fish"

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
	tier := "compact"
	tierSet := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--tier":
			i++
			if i == len(args) {
				return c, fmt.Errorf("missing value for --tier")
			}
			tier = args[i]
			tierSet = true
		case strings.HasPrefix(arg, "--tier="):
			tier = strings.TrimPrefix(arg, "--tier=")
			tierSet = true
		case arg == "--multi-gpu":
			c.SegmentDuration = 20 * time.Second
		case arg == "--multigpu" || strings.HasPrefix(arg, "--multi-gpu=") || strings.HasPrefix(arg, "--multigpu="):
			_, value, explicit := strings.Cut(arg, "=")
			if !explicit {
				i++
				if i == len(args) {
					return c, fmt.Errorf("--multigpu requires a duration, for example 10s")
				}
				value = args[i]
			}
			duration, err := time.ParseDuration(value)
			if err != nil || duration < time.Second || duration%time.Second != 0 {
				return c, fmt.Errorf("segment duration must be a positive whole number of seconds, for example 10s")
			}
			c.SegmentDuration = duration
		case arg == "--recursive":
			c.Recursive = true
		case arg == "--fast":
			c.Fast = true
		case arg == "--verbose":
			c.Verbose = true
		case arg == "--dry-run":
			c.DryRun = true
		case arg == "--remux":
			c.Remux = true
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
	if c.Remux && c.Fast {
		return c, fmt.Errorf("--remux cannot be combined with --fast")
	}
	if c.Remux && (tierSet || c.SegmentDuration != 0) {
		return c, fmt.Errorf("--remux cannot be combined with --tier or multi-GPU options")
	}
	switch tier {
	case "compact":
		c.Tier = Tier{tier, 480, 800}
	case "balanced":
		c.Tier = Tier{tier, 540, 1100}
	case "detail":
		c.Tier = Tier{tier, 720, 2200}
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
		if c.Target != "" || c.Recursive || c.Verbose || c.DryRun || c.Remux || c.Fast || c.SegmentDuration != 0 {
			return c, fmt.Errorf("--check-gpu accepts only --tier")
		}
		return c, nil
	}
	if c.Target == "" {
		return c, fmt.Errorf("%s", usage)
	}
	return c, nil
}
