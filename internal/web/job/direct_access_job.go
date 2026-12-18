package job

import "github.com/Dark-Sky07/phoenix/internal/web/service"

// DirectAccessJob refreshes health evidence for inbound routes that already
// use WireGuard egress. It is read-only unless an administrator explicitly
// activated a proven same-location group; only then may it move that group's
// running balancer to a country-verified backup, without touching WireGuard,
// kariz, firewall settings, or a persisted route template.
type DirectAccessJob struct {
	directAccessService service.DirectAccessService
}

func NewDirectAccessJob() *DirectAccessJob {
	return &DirectAccessJob{}
}

func (j *DirectAccessJob) Run() {
	j.directAccessService.RunScheduledIfDue()
}
