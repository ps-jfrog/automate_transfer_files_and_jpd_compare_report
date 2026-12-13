// Package jfrog wraps the JFrog CLI (jf) and the Artifactory REST API.
package jfrog

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/logx"
)

// CLI runs jf commands.
type CLI struct {
	Path string
}

// NewCLI returns a wrapper for the given executable ("" -> "jf").
func NewCLI(path string) *CLI {
	if path == "" {
		path = "jf"
	}
	return &CLI{Path: path}
}

// Result is the outcome of a synchronous command.
type Result struct {
	ReturnCode int
	Stdout     string
	Stderr     string
}

// RunOptions tweaks a synchronous invocation.
type RunOptions struct {
	// Env entries are added to (and override) the inherited environment.
	Env map[string]string
	// Dir is the working directory ("" = inherit).
	Dir string
	// Stdin, when non-empty, is fed to the process (replaces `echo N | jf ...`).
	Stdin string
}

// MergeEnv returns the process environment plus overrides. A nil/empty
// override map yields nil, meaning "inherit" (inherit the process environment).
func MergeEnv(overrides map[string]string) []string {
	if len(overrides) == 0 {
		return nil
	}
	env := os.Environ()
	for k, v := range overrides {
		env = append(env, k+"="+v)
	}
	return env // later duplicates win in os/exec
}

func (c *CLI) notFoundErr(err error) error {
	var ee *exec.Error
	if errors.As(err, &ee) || errors.Is(err, exec.ErrNotFound) || os.IsNotExist(err) {
		return fmt.Errorf("JFrog CLI executable %q was not found: install it from https://jfrog.com/getcli/ "+
			"or set jfrog.jfrog_cli_path in config.yaml (%v)", c.Path, err)
	}
	return err
}

func (c *CLI) describe(args []string, dir string) {
	logx.Debugf("Command: %s %s", c.Path, strings.Join(args, " "))
	logx.Debugf("Working directory: %s", dir)
}

// Run executes jf synchronously. A non-zero exit is reported in Result, not as
// an error; errors mean the process could not be started at all.
func (c *CLI) Run(args []string, o RunOptions) (Result, error) {
	c.describe(args, o.Dir)
	cmd := exec.Command(c.Path, args...)
	cmd.Env = MergeEnv(o.Env)
	cmd.Dir = o.Dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if o.Stdin != "" {
		cmd.Stdin = strings.NewReader(o.Stdin)
	}
	start := time.Now()
	err := cmd.Run()
	rc := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			rc = exitErr.ExitCode()
		} else {
			logx.Errorf("Command failed after %.2fs with exception: %v", time.Since(start).Seconds(), err)
			return Result{}, c.notFoundErr(err)
		}
	}
	logx.Debugf("Command completed in %.2fs. Return code: %d", time.Since(start).Seconds(), rc)
	return Result{
		ReturnCode: rc,
		Stdout:     strings.TrimSpace(stdout.String()),
		Stderr:     strings.TrimSpace(stderr.String()),
	}, nil
}

// StartOptions tweaks a background invocation. Stdout/Stderr may be nil
// (discarded) or any *os.File; to capture merged output use the Pipe helpers.
type StartOptions struct {
	Env    map[string]string
	Dir    string
	Stdout io.Writer
	Stderr io.Writer
}

// Proc is a monitored background process.
type Proc struct {
	Pid  int
	cmd  *exec.Cmd
	done chan struct{}

	mu sync.Mutex
	rc int
}

// Start launches jf without waiting for it. Poll/Kill/Wait observe it.
func (c *CLI) Start(args []string, o StartOptions) (*Proc, error) {
	c.describe(args, o.Dir)
	cmd := exec.Command(c.Path, args...)
	cmd.Env = MergeEnv(o.Env)
	cmd.Dir = o.Dir
	cmd.Stdout = o.Stdout
	cmd.Stderr = o.Stderr
	if err := cmd.Start(); err != nil {
		return nil, c.notFoundErr(err)
	}
	p := &Proc{Pid: cmd.Process.Pid, cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		rc := 0
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				rc = exitErr.ExitCode()
			} else {
				rc = -1
			}
		}
		p.mu.Lock()
		p.rc = rc
		p.mu.Unlock()
		close(p.done)
	}()
	logx.Debugf("Background process launched: PID=%d", p.Pid)
	return p, nil
}

// Poll returns (exitCode, true) once the process has exited, else (0, false).
// A process terminated by a signal reports -1 (like a negative exit code).
func (p *Proc) Poll() (int, bool) {
	select {
	case <-p.done:
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.rc, true
	default:
		return 0, false
	}
}

// Exited reports whether the process has finished.
func (p *Proc) Exited() bool {
	_, done := p.Poll()
	return done
}

// Kill terminates the process (if still running) and waits up to 5s.
func (p *Proc) Kill() {
	if p == nil {
		return
	}
	if !p.Exited() {
		_ = p.cmd.Process.Kill()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
		}
	}
}

// Wait blocks until the process exits.
func (p *Proc) Wait() int {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rc
}
