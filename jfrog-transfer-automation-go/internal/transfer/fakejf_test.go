package transfer

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as a scriptable fake `jf`: when FAKE_JF_ACTIVE=1 is
// in the environment (set by tests, inherited by the processes the runner
// spawns), TestMain behaves like jf instead of running tests.
//
// Behaviour knobs (env):
//
//	FAKE_JF_LOG        file that records one line per invocation
//	FAKE_PRECHECK_RC   exit code of `transfer-files --prechecks` (default 0)
//	FAKE_TRANSFER      ok | fail | hang | auth401_once   (default ok)
//	FAKE_FAIL_REPO     with FAKE_TRANSFER=ok: this repo's transfer exits 1
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_JF_ACTIVE") == "1" {
		os.Exit(fakeJF(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func record(format string, a ...any) {
	p := os.Getenv("FAKE_JF_LOG")
	if p == "" {
		return
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, format+"\n", a...)
}

func fakeJF(args []string) int {
	home := os.Getenv("JFROG_CLI_HOME_DIR")
	cwd, _ := os.Getwd()
	switch {
	case len(args) >= 2 && args[0] == "--version":
		fmt.Println("jf version fake-1.0")
		return 0
	case len(args) >= 2 && args[0] == "rt" && args[1] == "transfer-settings":
		b, _ := io.ReadAll(os.Stdin)
		record("SETTINGS %s home=%s", strings.TrimSpace(string(b)), filepath.Base(home))
		return 0
	case len(args) >= 2 && args[0] == "c" && args[1] == "show":
		if home != "" {
			if _, err := os.Stat(filepath.Join(home, "jfrog-cli.conf.v6")); err != nil {
				return 1
			}
		}
		fmt.Printf("Server ID:\t%s\nJFrog Platform URL:\thttp://x/\nAccess token:\t***\n", args[len(args)-1])
		return 0
	case len(args) >= 2 && args[0] == "c" && args[1] == "export":
		fmt.Println(base64.StdEncoding.EncodeToString([]byte(`{"serverId":"` + args[2] + `","url":"http://x/","accessToken":"t"}`)))
		return 0
	case len(args) >= 2 && args[0] == "c" && args[1] == "import":
		record("IMPORT home=%s", filepath.Base(home))
		_ = os.WriteFile(filepath.Join(home, "jfrog-cli.conf.v6"), []byte("cfg"), 0o644)
		return 0
	case len(args) >= 2 && args[0] == "rt" && args[1] == "transfer-files":
		return fakeTransferFiles(args[2:], home, cwd)
	}
	fmt.Fprintln(os.Stderr, "fake jf: unhandled", args)
	return 99
}

func fakeTransferFiles(args []string, home, cwd string) int {
	has := func(f string) bool {
		for _, a := range args {
			if a == f {
				return true
			}
		}
		return false
	}
	switch {
	case has("--prechecks"):
		record("PRECHECKS args=%s cwd=%s", strings.Join(args, " "), filepath.Base(cwd))
		rc := 0
		fmt.Sscanf(os.Getenv("FAKE_PRECHECK_RC"), "%d", &rc)
		if rc != 0 {
			fmt.Fprintln(os.Stderr, "precheck failed: plugin missing")
		}
		return rc
	case has("--status"):
		fmt.Println("Status: Not running")
		return 0
	case has("--stop"):
		record("STOP")
		fmt.Println("stopped")
		return 0
	}
	// the transfer itself
	var repos []string
	for i, a := range args {
		if a == "--include-repos" && i+1 < len(args) {
			repos = strings.Split(args[i+1], ";")
		}
	}
	record("TRANSFER repos=%s home=%s env=%s", strings.Join(repos, ";"), filepath.Base(home), os.Getenv("JFROG_CLI_LOG_LEVEL"))
	switch os.Getenv("FAKE_TRANSFER") {
	case "fail":
		fmt.Println("[Error] something broke")
		return 1
	case "hang":
		fmt.Println("[Info] starting then hanging")
		time.Sleep(120 * time.Second)
		return 0
	case "auth401_once":
		marker := filepath.Join(home, "auth-failed-once")
		if _, err := os.Stat(marker); err != nil {
			_ = os.WriteFile(marker, nil, 0o644)
			fmt.Println("[Error] 401 Unauthorized: Authentication Token failed verification")
			return 1
		}
	}
	w := bufio.NewWriter(os.Stdout)
	fmt.Fprintln(w, "[Info] JFrog CLI preamble line before any repo marker")
	failRepo := os.Getenv("FAKE_FAIL_REPO")
	for _, r := range repos {
		fmt.Fprintf(w, "[Info] ========== Running 'Files Diff Handling Phase' for repo '%s'... ==========\n", r)
		fmt.Fprintf(w, "[Info] working on %s\n", r)
		w.Flush()
		time.Sleep(20 * time.Millisecond)
		if r == failRepo {
			fmt.Fprintf(w, "[Error] %s failed\n", r)
			w.Flush()
			return 1
		}
	}
	w.Flush()
	return 0
}
