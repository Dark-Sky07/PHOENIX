package job

import "github.com/Dark-Sky07/phoenix/internal/web/service"

// DirectAccessJob refreshes read-only health evidence for inbound routes that
// already use WireGuard egress. It never changes a route, an outbound, or any
// process; DirectAccessService owns its internal cadence and concurrency cap.
type DirectAccessJob struct {
	directAccessService service.DirectAccessService
}

func NewDirectAccessJob() *DirectAccessJob {
	return &DirectAccessJob{}
}

func (j *DirectAccessJob) Run() {
	j.directAccessService.RunScheduledIfDue()
}
