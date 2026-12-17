package agentaccess

// Delegated execution is opened stage by stage. Batch three (AA-10) opened the
// trial stages: results are trial runs and can never be publication evidence.
// Batch four (AA-11) opens validate: its result is a kind=evidence submission
// checked against a job Whippet froze first. release_run (a published version
// run) is opened by the follow-up: it uses the same evidence path but is never publication proof.
var TrialStages = []Stage{"explore", "login_check", "script_trial", "module_trial", "usecase_integration", "repair"}
var FormalStages = []Stage{"validate", "release_run"}
var OpenStages = append(append([]Stage{}, TrialStages...), FormalStages...)

const ReasonStageNotOpen = "stage_not_open"

// StageOpen reports whether a stage may be delegated to a Bridge at all,
// whatever the execution policy lists.
func StageOpen(s Stage) bool { return stageIn(OpenStages, s) }

// FormalStage reports whether the stage ends in a kind=evidence submission (validate, release_run).
func FormalStage(s Stage) bool { return stageIn(FormalStages, s) }

// TrialStage reports whether results of the stage are trials (never evidence).
func TrialStage(s Stage) bool { return stageIn(TrialStages, s) }

func stageIn(list []Stage, s Stage) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// openStagesSQL is the same list as a SQL tuple for the claim query.
const openStagesSQL = `('explore','login_check','script_trial','module_trial','usecase_integration','repair','validate','release_run')`
