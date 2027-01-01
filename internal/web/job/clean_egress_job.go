package job

import "github.com/Dark-Sky07/phoenix/internal/web/service"

// CleanEgressJob runs conservative periodic egress reputation checks when enabled.
type CleanEgressJob struct {
	cleanEgressService service.CleanEgressService
}

func NewCleanEgressJob() *CleanEgressJob {
	return &CleanEgressJob{}
}

func (j *CleanEgressJob) Run() {
	j.cleanEgressService.RunScheduledIfDue()
}
