// Package config loads and models config.yaml. Field names, defaults and
// semantics are documented in config.sample.yaml.
package config

import (
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ScheduleConfig controls when the scheduler runs transfers.
type ScheduleConfig struct {
	Timezone                string `yaml:"timezone"`
	StartTime               string `yaml:"start_time"`
	EndTime                 string `yaml:"end_time"`
	RunOnStartup            bool   `yaml:"run_on_startup"`
	CatchUpIfMissed         bool   `yaml:"catch_up_if_missed"`
	PauseBetweenRunsMinutes *int   `yaml:"pause_between_runs_minutes"`
}

// JFrogConfig identifies the JFrog CLI and the source/target instances.
type JFrogConfig struct {
	JFrogCLIPath      string `yaml:"jfrog_cli_path"`
	SourceServerID    string `yaml:"source_server_id"`
	TargetServerID    string `yaml:"target_server_id"`
	SourceURL         string `yaml:"source_url"`
	TargetURL         string `yaml:"target_url"`
	SourceAccessToken string `yaml:"source_access_token"`
	TargetAccessToken string `yaml:"target_access_token"`
	VerifySSL         bool   `yaml:"verify_ssl"`
	TimeoutSeconds    int    `yaml:"timeout_seconds"`
}

// TransferConfig controls jf rt transfer-files behavior.
type TransferConfig struct {
	IncludeReposFile     string    `yaml:"include_repos_file"`
	IncludeReposInline   []string  `yaml:"include_repos_inline"`
	Mode                 string    `yaml:"mode"`
	Threads              int       `yaml:"threads"`
	Filestore            bool      `yaml:"filestore"`
	IgnoreState          bool      `yaml:"ignore_state"`
	BatchSize            int       `yaml:"batch_size"`
	MaxTotalThreads      *int      `yaml:"max_total_threads"`
	AdaptiveThreads      bool      `yaml:"adaptive_threads"`
	StuckTimeoutSeconds  int       `yaml:"stuck_timeout_seconds"`
	MaxRestarts          int       `yaml:"max_restarts"` // automatic restarts of a stuck/401-failed transfer; 0 disables
	PollIntervalSeconds  int       `yaml:"poll_interval_seconds"`
	JFrogCLIHomeStrategy string    `yaml:"jfrog_cli_home_strategy"`
	CLILogLevel          string    `yaml:"cli_log_level"`
	SkipPrechecks        bool      `yaml:"skip_prechecks"`
	CreatedAfter         Timestamp `yaml:"created_after"`
	DownloadedAfter      Timestamp `yaml:"downloaded_after"`
}

// ReportConfig controls the comparison report.
type ReportConfig struct {
	Enabled                       bool       `yaml:"enabled"`
	RepoType                      StringList `yaml:"repo_type"`
	OutputDir                     string     `yaml:"output_dir"`
	DetailedComparison            bool       `yaml:"detailed_comparison"`
	ReposFileForComparison        string     `yaml:"repos_file_for_comparison"`
	EnableAQLQueries              bool       `yaml:"enable_aql_queries"`
	StorageCalculationWaitSeconds int        `yaml:"storage_calculation_wait_seconds"`
}

// EmailConfig holds SMTP notification settings.
type EmailConfig struct {
	SMTPHost        string   `yaml:"smtp_host"`
	SMTPPort        int      `yaml:"smtp_port"`
	SMTPUser        string   `yaml:"smtp_user"`
	SMTPPasswordEnv string   `yaml:"smtp_password_env"`
	To              []string `yaml:"to"`
	FromAddress     string   `yaml:"from"`
}

// WebhookConfig holds webhook notification settings.
type WebhookConfig struct {
	URL     string            `yaml:"url"`
	Headers map[string]string `yaml:"headers"`
}

// NotifyConfig selects the notification channel.
type NotifyConfig struct {
	Method  string        `yaml:"method"`
	Email   EmailConfig   `yaml:"email"`
	Webhook WebhookConfig `yaml:"webhook"`
}

// LoggingConfig controls the size-based rotation of run.log.
type LoggingConfig struct {
	MaxSizeMB   int `yaml:"max_size_mb"`  // rotate run.log when it would exceed this many MB (>= 1)
	BackupCount int `yaml:"backup_count"` // rotated copies to keep: run.log.1 .. run.log.N (0 = keep none)
}

// AppConfig is the whole configuration.
type AppConfig struct {
	Schedule ScheduleConfig `yaml:"schedule"`
	JFrog    JFrogConfig    `yaml:"jfrog"`
	Transfer TransferConfig `yaml:"transfer"`
	Report   ReportConfig   `yaml:"report"`
	Notify   NotifyConfig   `yaml:"notify"`
	Logging  LoggingConfig  `yaml:"logging"`

	// Warnings collects non-fatal config problems (e.g. unknown keys).
	Warnings []string `yaml:"-"`
}

// Defaults returns an AppConfig populated with the documented defaults.
func Defaults() *AppConfig {
	return &AppConfig{
		Schedule: ScheduleConfig{Timezone: "America/Los_Angeles"},
		JFrog: JFrogConfig{
			JFrogCLIPath:   "jf",
			VerifySSL:      true,
			TimeoutSeconds: 60,
		},
		Transfer: TransferConfig{
			IncludeReposFile:     "repos.txt",
			Mode:                 "single_command",
			Threads:              8,
			Filestore:            false,
			SkipPrechecks:        false,
			BatchSize:            4,
			StuckTimeoutSeconds:  600,
			MaxRestarts:          3,
			PollIntervalSeconds:  60,
			JFrogCLIHomeStrategy: "default",
			CLILogLevel:          "INFO",
		},
		Report: ReportConfig{
			Enabled:   true,
			RepoType:  StringList{"local"},
			OutputDir: "./runs",
		},
		Logging: LoggingConfig{MaxSizeMB: 10, BackupCount: 5},
		Notify: NotifyConfig{
			Method: "none",
			Email: EmailConfig{
				SMTPPort:        587,
				SMTPPasswordEnv: "SMTP_PASSWORD",
				FromAddress:     "jfrog-automation@example.com",
			},
		},
	}
}

// StringList accepts either a YAML scalar ("local") or a sequence
// (["local", "federated"]), like report.repo_type.
type StringList []string

// UnmarshalYAML implements yaml.Unmarshaler.
func (s *StringList) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.ShortTag() == "!!null" {
			*s = nil
			return nil
		}
		*s = StringList{n.Value}
		return nil
	case yaml.SequenceNode:
		out := make(StringList, 0, len(n.Content))
		for _, c := range n.Content {
			out = append(out, c.Value)
		}
		*s = out
		return nil
	}
	return fmt.Errorf("line %d: expected a string or a list of strings", n.Line)
}

// Timestamp is a transfer-files date filter normalised to
// YYYY-MM-DDTHH:mm:ss.sssZ. YAML parsers turn unquoted ISO timestamps into
// datetime/date values; this type accepts a YAML timestamp, a bare date, or an already formatted string.
type Timestamp string

var yamlTimestampLayouts = []string{
	"2006-1-2T15:4:5.999999999Z07:00",
	"2006-1-2t15:4:5.999999999Z07:00",
	"2006-1-2 15:4:5.999999999 Z07:00",
	"2006-1-2 15:4:5.999999999",
	"2006-1-2T15:4:5.999999999",
	"2006-1-2",
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (t *Timestamp) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: expected a timestamp or string", n.Line)
	}
	tag := n.ShortTag()
	if tag == "!!null" {
		*t = ""
		return nil
	}
	if tag == "!!timestamp" {
		if s, ok := formatYAMLTimestamp(n.Value); ok {
			*t = Timestamp(s)
			return nil
		}
	}
	*t = Timestamp(strings.TrimSpace(n.Value))
	return nil
}

func formatYAMLTimestamp(v string) (string, bool) {
	v = strings.TrimSpace(v)
	for _, layout := range yamlTimestampLayouts {
		tm, err := time.Parse(layout, v)
		if err != nil {
			continue
		}
		if layout == "2006-1-2" {
			return tm.Format("2006-01-02") + "T00:00:00.000Z", true
		}
		return ToCLIUTCTimestamp(tm), true
	}
	return "", false
}

// ToCLIUTCTimestamp formats a time as YYYY-MM-DDTHH:mm:ss.sssZ in UTC.
func ToCLIUTCTimestamp(tm time.Time) string {
	u := tm.UTC()
	return fmt.Sprintf("%s.%03dZ", u.Format("2006-01-02T15:04:05"), u.Nanosecond()/1_000_000)
}
