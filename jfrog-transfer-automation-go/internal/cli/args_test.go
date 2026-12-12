package cli

import "testing"

func TestGlobalFlagsBeforeOrAfterCommand(t *testing.T) {
	for _, args := range [][]string{
		{"--config", "c.yaml", "--verbose", "run-once", "--dry-run"},
		{"run-once", "--config", "c.yaml", "--verbose", "--dry-run"},
		{"run-once", "--dry-run", "--verbose", "--config=c.yaml"},
		{"--dry-run", "run-once", "--config", "c.yaml", "--verbose"},
	} {
		o, err := ParseArgs(args)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if o.Command != "run-once" || o.ConfigPath != "c.yaml" || !o.Verbose || !o.DryRun || o.Background {
			t.Errorf("%v => %+v", args, o)
		}
	}
}

func TestCommandSpecificFlagsAndDefaults(t *testing.T) {
	o, _ := ParseArgs([]string{"monitor", "--config", "c", "--interval", "3"})
	if o.Interval != 3 {
		t.Fatalf("%+v", o)
	}
	o, _ = ParseArgs([]string{"monitor", "--config", "c"})
	if o.Interval != 10 {
		t.Fatalf("default interval %d", o.Interval)
	}
	o, _ = ParseArgs([]string{"simulate-missed", "--config", "c"})
	if o.DaysAgo != 2 {
		t.Fatalf("default days-ago %d", o.DaysAgo)
	}
	o, _ = ParseArgs([]string{"update-threads", "--config", "c", "--threads=64"})
	if o.Threads == nil || *o.Threads != 64 {
		t.Fatalf("%+v", o)
	}
	o, _ = ParseArgs([]string{"update-threads", "--config", "c"})
	if o.Threads != nil {
		t.Fatal("threads override should be unset")
	}
	o, _ = ParseArgs([]string{"scheduler", "--config", "c", "--background"})
	if !o.Background {
		t.Fatal("background not parsed")
	}
}

func TestParseErrors(t *testing.T) {
	bad := [][]string{
		{},                                 // no command
		{"run-once"},                       // no --config
		{"bogus", "--config", "c"},         // unknown command
		{"run-once", "--config"},           // missing value
		{"run-once", "--config", "c", "x"}, // extra positional
		{"run-once", "--config", "c", "--nope"},
		{"monitor", "--config", "c", "--interval", "abc"},
	}
	for _, args := range bad {
		if _, err := ParseArgs(args); err == nil {
			t.Errorf("%v should fail", args)
		} else if _, ok := err.(*usageError); !ok {
			t.Errorf("%v: expected usageError, got %T", args, err)
		}
	}
}

func TestVersionNeedsNoConfig(t *testing.T) {
	if o, err := ParseArgs([]string{"version"}); err != nil || o.Command != "version" {
		t.Fatal(o, err)
	}
	if o, err := ParseArgs([]string{"--version"}); err != nil || !o.Version {
		t.Fatal(o, err)
	}
	if o, err := ParseArgs([]string{"-h"}); err != nil || !o.Help {
		t.Fatal(o, err)
	}
}
