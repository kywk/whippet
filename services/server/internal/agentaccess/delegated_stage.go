package agentaccess

// Delegated execution is opened stage by stage. Batch three (AA-10) opens the
// trial stages: results are trial runs and can never be publication evidence.
// validate and release_run stay closed until the formal-evidence batch.
var OpenStages = []Stage{"explore", "login_check", "script_trial", "module_trial", "usecase_integration", "repair"}

const ReasonStageNotOpen = "stage_not_open"

// StageOpen reports whether a stage may be delegated to a Bridge at all,
// whatever the execution policy lists.
func StageOpen(s Stage) bool {
	for _, v := range OpenStages {
		if v == s {
			return true
		}
	}
	return false
}

// openStagesSQL is the same list as a SQL tuple for the claim query.
const openStagesSQL = `('explore','login_check','script_trial','module_trial','usecase_integration','repair')`
