package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/logx"
	"gopkg.in/yaml.v3"
)

// Load reads path (a missing file yields all defaults plus a warning) and applies the path-resolution rules.
func Load(path string) (*AppConfig, error) {
	configPath, err := resolve(expandUser(path))
	if err != nil {
		return nil, err
	}
	logx.Debugf("Loading config from: %s", configPath)

	cfg := Defaults()
	raw := map[string]any{}
	data, readErr := os.ReadFile(configPath)
	switch {
	case readErr == nil:
		if err := yaml.Unmarshal(data, &raw); err != nil {
			return nil, fmt.Errorf("parsing %s: %w", configPath, err)
		}
		if raw == nil {
			raw = map[string]any{}
		}
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parsing %s: %w", configPath, err)
		}
	case os.IsNotExist(readErr):
		logx.Warnf("Config file not found: %s", configPath)
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("config file not found: %s (using defaults)", configPath))
	default:
		return nil, fmt.Errorf("reading %s: %w", configPath, readErr)
	}

	cfg.Warnings = append(cfg.Warnings, unknownKeyWarnings(raw)...)
	cfg.Warnings = append(cfg.Warnings, validateLogging(&cfg.Logging)...)
	if cfg.Transfer.MaxRestarts < 0 {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("transfer.max_restarts must not be negative (got %d); using 3", cfg.Transfer.MaxRestarts))
		cfg.Transfer.MaxRestarts = 3
	}

	configDir := filepath.Dir(configPath)

	// transfer.include_repos_file is resolved against the config directory
	// ONLY when it was set explicitly AND is either "./something" or a bare
	// filename. A relative path with directory components (lists/repos.txt)
	// is deliberately left alone so it resolves against the CWD.
	if transferRaw, ok := raw["transfer"].(map[string]any); ok {
		if v, present := transferRaw["include_repos_file"]; present && cfg.Transfer.IncludeReposFile != "" {
			_ = v
			f := cfg.Transfer.IncludeReposFile
			if !filepath.IsAbs(f) {
				if strings.HasPrefix(f, "./") || !strings.Contains(f, "/") {
					r, err := resolve(filepath.Join(configDir, f))
					if err != nil {
						return nil, err
					}
					cfg.Transfer.IncludeReposFile = r
				}
			}
		}
	}

	// report.output_dir: relative -> relative to the config dir; absolute -> as is.
	od := cfg.Report.OutputDir
	if od == "" {
		od = "./runs"
	}
	var resolvedOD string
	if filepath.IsAbs(od) {
		resolvedOD, err = resolve(expandUser(od))
	} else {
		resolvedOD, err = resolve(filepath.Join(configDir, od))
	}
	if err != nil {
		return nil, err
	}
	cfg.Report.OutputDir = resolvedOD

	// report.repos_file_for_comparison: relative -> relative to the config dir.
	if r := cfg.Report.ReposFileForComparison; r != "" && !filepath.IsAbs(r) {
		cfg.Report.ReposFileForComparison, err = resolve(filepath.Join(configDir, r))
		if err != nil {
			return nil, err
		}
	}

	return cfg, nil
}

// ApplyEnvOverrides lets restricted environments inject tokens.
func ApplyEnvOverrides(cfg *AppConfig) *AppConfig {
	if v := os.Getenv("JFROG_SOURCE_ACCESS_TOKEN"); v != "" {
		cfg.JFrog.SourceAccessToken = v
	}
	if v := os.Getenv("JFROG_TARGET_ACCESS_TOKEN"); v != "" {
		cfg.JFrog.TargetAccessToken = v
	}
	return cfg
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func expandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// resolve makes p absolute and follows symlinks on the longest existing
// prefix (like filepath.EvalSymlinks, but tolerant of paths that do not exist yet).
func resolve(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	head, tail := abs, ""
	for {
		if r, err := filepath.EvalSymlinks(head); err == nil {
			return filepath.Join(r, tail), nil
		}
		parent := filepath.Dir(head)
		if parent == head {
			return abs, nil
		}
		tail = filepath.Join(filepath.Base(head), tail)
		head = parent
	}
}

// ExpandUser is exported for other packages that accept ~ paths.
func ExpandUser(p string) string { return expandUser(p) }

// validateLogging replaces out-of-range logging values with the defaults and
// reports each correction as a warning.
func validateLogging(l *LoggingConfig) []string {
	var out []string
	if l.MaxSizeMB < 1 {
		out = append(out, fmt.Sprintf("logging.max_size_mb must be at least 1 (got %d); using 10", l.MaxSizeMB))
		l.MaxSizeMB = 10
	}
	if l.BackupCount < 0 {
		out = append(out, fmt.Sprintf("logging.backup_count must not be negative (got %d); using 5", l.BackupCount))
		l.BackupCount = 5
	}
	return out
}

// unknownKeyWarnings reports keys the loader does not recognise. Unknown keys
// only produce a warning and never fail the load.
func unknownKeyWarnings(raw map[string]any) []string {
	var out []string
	top := yamlKeys(reflect.TypeOf(AppConfig{}))
	for _, k := range sortedKeys(raw) {
		if !top[k] {
			out = append(out, fmt.Sprintf("unknown top-level config key %q ignored", k))
		}
	}
	sections := map[string]reflect.Type{
		"schedule": reflect.TypeOf(ScheduleConfig{}),
		"jfrog":    reflect.TypeOf(JFrogConfig{}),
		"transfer": reflect.TypeOf(TransferConfig{}),
		"report":   reflect.TypeOf(ReportConfig{}),
		"notify":   reflect.TypeOf(NotifyConfig{}),
		"logging":  reflect.TypeOf(LoggingConfig{}),
	}
	for name, typ := range sections {
		m, ok := raw[name].(map[string]any)
		if !ok {
			continue
		}
		known := yamlKeys(typ)
		for _, k := range sortedKeys(m) {
			if !known[k] {
				out = append(out, fmt.Sprintf("unknown config key %q in section %q ignored", k, name))
			}
		}
	}
	sort.Strings(out)
	return out
}

func yamlKeys(t reflect.Type) map[string]bool {
	keys := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("yaml")
		name := strings.Split(tag, ",")[0]
		if name != "" && name != "-" {
			keys[name] = true
		}
	}
	return keys
}

func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
