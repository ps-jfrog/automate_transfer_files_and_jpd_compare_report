// Package util holds small shared strings.
package util

const troubleshootingBase = "See docs/TROUBLESHOOTING.md > 'Collecting Logs for JFrog Professional Services'"

// HintScenarioA is appended to partial-transfer errors.
const HintScenarioA = troubleshootingBase + " > " +
	"'Scenario A: Transfer completes partially' " +
	"for what to collect and send to JFrog Professional Services."

// HintScenarioB is appended to storage-calculation / 401 errors.
const HintScenarioB = troubleshootingBase + " > " +
	"'Scenario B: Storage calculation fails with 401 Unauthorized' " +
	"for next steps."

// HintGeneral is appended to generic failures.
const HintGeneral = troubleshootingBase + " for guidance on collecting logs."
