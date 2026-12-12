// Package cli implements the jfrog-transfer-automation command line.
package cli

import (
	"fmt"
	"strconv"
	"strings"
)

// Options are the parsed command line.
type Options struct {
	Command    string
	ConfigPath string
	Verbose    bool
	DryRun     bool
	Background bool

	Interval int  // monitor --interval (default 10)
	DaysAgo  int  // simulate-missed --days-ago (default 2)
	Threads  *int // update-threads --threads

	Help    bool
	Version bool
}

var commands = map[string]bool{
	"validate": true, "run-once": true, "status": true, "stop": true, "resume": true,
	"monitor": true, "report": true, "scheduler": true, "simulate-missed": true,
	"update-threads": true, "clear-lock": true, "version": true,
}

// usageError is returned for command-line mistakes (exit code 2, like argparse).
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// ParseArgs parses args (without the program name). Global flags
// (--config/--verbose/--dry-run/--background) are accepted before OR after the
// subcommand, as with the Python argparse parent-parser setup.
func ParseArgs(args []string) (*Options, error) {
	o := &Options{Interval: 10, DaysAgo: 2}
	i := 0
	next := func(flag string) (string, error) {
		i++
		if i >= len(args) {
			return "", &usageError{fmt.Sprintf("argument %s: expected one argument", flag)}
		}
		return args[i], nil
	}
	intFlag := func(flag, v string) (int, error) {
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, &usageError{fmt.Sprintf("argument %s: invalid int value: '%s'", flag, v)}
		}
		return n, nil
	}

	for ; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := a, "", false
		if strings.HasPrefix(a, "--") {
			if eq := strings.Index(a, "="); eq > 0 {
				name, val, hasVal = a[:eq], a[eq+1:], true
			}
		}
		value := func() (string, error) {
			if hasVal {
				return val, nil
			}
			return next(name)
		}
		switch name {
		case "-h", "--help":
			o.Help = true
		case "--version":
			o.Version = true
		case "--config":
			v, err := value()
			if err != nil {
				return nil, err
			}
			o.ConfigPath = v
		case "--verbose":
			o.Verbose = true
		case "--dry-run":
			o.DryRun = true
		case "--background":
			o.Background = true
		case "--interval":
			v, err := value()
			if err != nil {
				return nil, err
			}
			if o.Interval, err = intFlag(name, v); err != nil {
				return nil, err
			}
		case "--days-ago":
			v, err := value()
			if err != nil {
				return nil, err
			}
			if o.DaysAgo, err = intFlag(name, v); err != nil {
				return nil, err
			}
		case "--threads":
			v, err := value()
			if err != nil {
				return nil, err
			}
			n, err := intFlag(name, v)
			if err != nil {
				return nil, err
			}
			o.Threads = &n
		default:
			if strings.HasPrefix(a, "-") {
				return nil, &usageError{fmt.Sprintf("unrecognized arguments: %s", a)}
			}
			if o.Command != "" {
				return nil, &usageError{fmt.Sprintf("unrecognized arguments: %s", a)}
			}
			if !commands[a] {
				return nil, &usageError{fmt.Sprintf("argument command: invalid choice: '%s'", a)}
			}
			o.Command = a
		}
	}

	if o.Help || o.Version {
		return o, nil
	}
	if o.Command == "" {
		return nil, &usageError{"the following arguments are required: command"}
	}
	// Flags that only make sense for particular commands.
	if o.Command != "version" && o.ConfigPath == "" {
		return nil, &usageError{"the following arguments are required: --config"}
	}
	return o, nil
}

const usageText = `usage: jfrog-transfer-automation [--config CONFIG] [--verbose] [--dry-run] [--background] <command> [options]

Automate JFrog transfer-files delta syncs and comparison reports.

commands:
  validate          Validate configuration and JFrog CLI setup
  run-once          Run transfer and report once
  status            Check transfer status
  stop              Stop running transfer
  resume            Resume a stopped transfer
  monitor           Continuously monitor transfer progress   [--interval SECONDS, default 10]
  report            Generate comparison report only
  scheduler         Run scheduled transfers (daily window or continuous)
  simulate-missed   Simulate a missed schedule to test catch_up_if_missed   [--days-ago N, default 2]
  update-threads    Update transfer thread count              [--threads N, default: transfer.threads]
  clear-lock        Remove stale lock file and reset run state after a crash
  version           Print version information

options (accepted before or after the command):
  --config CONFIG   Path to config file (required for every command except version)
  --verbose         Enable verbose (DEBUG) console logging
  --dry-run         Show what would be executed without running (run-once, resume)
  --background      Run detached from the terminal (run-once, resume, scheduler)
  --version         Print version information
  -h, --help        Show this help
`
