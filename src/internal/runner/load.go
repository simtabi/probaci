package runner

import (
	"fmt"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/report"
)

// timedOut says so, and whether the computer had too much else to do. load is how many
// programs wanted a processor in the last minute.
func timedOut(j config.Job, after time.Duration, load float64, processors int) report.Failure {
	f := report.Failure{Job: j.Name, Check: j.Kind, Message: "timed out after " + after.String(), Next: "find the hang, or raise timeout: in .probaci.yml (a human edit)"}
	if load > float64(4*processors) {
		f.Message += fmt.Sprintf("; the computer was busy, with a load of %.0f for %d processors", load, processors)
		f.Next = "run it again when the computer has less to do; if it still takes too long, " + f.Next
	}
	return f
}
