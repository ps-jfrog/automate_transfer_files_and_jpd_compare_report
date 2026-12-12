// Command jfrog-transfer-automation automates daily JFrog transfer-files delta
// syncs and the source-vs-target comparison report.
package main

import (
	"os"
	_ "time/tzdata" // embed the tz database so Windows needs no extra tzdata

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
