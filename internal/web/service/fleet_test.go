package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestFleetOfficialReleaseClientUsesGuardedDirectTransport(t *testing.T) {
	client := newFleetOfficialReleaseHTTPClient(0)
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want *http.Transport", client.Transport)
	}
	if transport.Proxy != nil {
		t.Fatal("official release client must not inherit ambient proxy settings")
	}
	if transport.DialContext == nil || transport.MaxResponseHeaderBytes != 64<<10 {
		t.Fatal("official release client is missing guarded dial or header bound")
	}
	if client.CheckRedirect == nil || client.CheckRedirect(&http.Request{URL: mustParseURL(t, "http://example.com")}, nil) == nil {
		t.Fatal("official release client accepted an insecure redirect")
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func fleetTestDocument() json.RawMessage {
	return json.RawMessage(`{
		"schemaVersion": 1,
		"labels": {"region": "de-fra"},
		"node": {"inboundSyncMode": "all"}
	}`)
}

func TestFleetEnrollmentInstallerIsOneTimeAndUsesVerifiedOfficialRelease(t *testing.T) {
	initPhaseBTestDB(t)
	svc := FleetService{}
	created, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "installer-agent"})
	if err != nil {
		t.Fatal(err)
	}
	installer, err := svc.CreateEnrollmentInstaller(created.Enrollment.ID, FleetInstallerInput{PanelURL: "https://panel.example.com/fleet", CertSHA256: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="})
	if err != nil {
		t.Fatal(err)
	}
	if installer.Enrollment.ID != created.Enrollment.ID || installer.BootstrapExpiresAt <= 0 {
		t.Fatalf("installer metadata = %+v", installer)
	}
	for _, want := range []string{
		"https://api.github.com/repos/$repo/releases/latest",
		"sha256sum --check --status",
		"/usr/local/bin/x-ui agent --once --panel 'https://panel.example.com/fleet'",
		"--bootstrap-token '",
		"ExecStart=/usr/local/bin/x-ui agent --panel https://panel.example.com/fleet",
		"ReadWritePaths=/etc/x-ui /usr/local/bin",
		"Restart=on-failure",
	} {
		if !strings.Contains(installer.Script, want) {
			t.Fatalf("installer is missing %q:\n%s", want, installer.Script)
		}
	}
	if strings.Contains(installer.Script, "PHOENIX_REPO=") || strings.Contains(installer.Script, "--allow-http") {
		t.Fatalf("installer exposed an unsafe source or transport override:\n%s", installer.Script)
	}
	scriptPath := filepath.Join(t.TempDir(), "fleet-installer.sh")
	if err := os.WriteFile(scriptPath, []byte(installer.Script), 0o700); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("sh", "-n", scriptPath).CombinedOutput(); err != nil {
		t.Fatalf("generated installer has invalid shell syntax: %v\n%s", err, output)
	}
	if _, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{
		BootstrapToken: created.BootstrapToken, AgentID: "pa_installer_old_token_123", Version: "test", Capabilities: json.RawMessage(`{}`),
	}); err == nil {
		t.Fatal("installer reissue did not invalidate the old bootstrap token")
	}
	newToken := installerBootstrapToken(t, installer.Script)
	if _, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{
		BootstrapToken: newToken, AgentID: "pa_installer_new_token_123", Version: "test", Capabilities: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatalf("installer bootstrap token was not usable: %v", err)
	}
	if _, err := svc.CreateEnrollmentInstaller(created.Enrollment.ID, FleetInstallerInput{PanelURL: "https://panel.example.com"}); err == nil {
		t.Fatal("installer was reissued after enrollment")
	}
	for _, raw := range []string{"http://panel.example.com", "https://user:pass@panel.example.com", "https://panel.example.com/?x=1", "https://panel.example.com/a%20b"} {
		if _, err := svc.CreateEnrollmentInstaller(999, FleetInstallerInput{PanelURL: raw}); err == nil {
			t.Fatalf("unsafe installer panel URL accepted: %q", raw)
		}
	}
}

func installerBootstrapToken(t *testing.T, script string) string {
	t.Helper()
	const marker = "--bootstrap-token '"
	start := strings.Index(script, marker)
	if start < 0 {
		t.Fatal("installer has no bootstrap token")
	}
	value := script[start+len(marker):]
	end := strings.Index(value, "'")
	if end < 0 {
		t.Fatal("installer bootstrap token is unterminated")
	}
	return value[:end]
}

func enrollFleetOfficialUpdateTestAgent(t *testing.T, svc FleetService, name, agentID string) (*FleetEnrollmentCreateResult, *AgentEnrollResponse) {
	t.Helper()
	created, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	enrolled, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{
		BootstrapToken: created.BootstrapToken,
		AgentID:        agentID,
		Version:        "phoenix-agent/5.9.52-phoenix",
		Capabilities:   json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	return created, enrolled
}

func reportFleetOfficialUpdate(t *testing.T, svc FleetService, credential, agentID string, requestedAt int64, status, version string) {
	t.Helper()
	report := &AgentUpdateReport{RequestedAt: requestedAt, Status: status}
	if status == "failed" || status == "recovery_failed" {
		report.Error = "bounded test failure"
	}
	_, err := svc.AgentCheckIn(context.Background(), credential, AgentCheckInRequest{
		AgentID: agentID, Version: version, Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`),
		Update: report,
	})
	if err != nil {
		t.Fatalf("update report %q: %v", status, err)
	}
}

func TestFleetOfficialReleaseUpdateRequiresPostRestartAttestationAndReview(t *testing.T) {
	initPhaseBTestDB(t)
	oldResolver := fleetOfficialUpdateResolver
	fleetOfficialUpdateResolver = func(_ context.Context, architecture string) (fleetOfficialUpdate, error) {
		if architecture != "amd64" {
			t.Fatalf("unexpected release architecture: %q", architecture)
		}
		return fleetOfficialUpdate{ReleaseTag: "v5.9.53-phoenix", Architecture: architecture, ArchiveSHA256: strings.Repeat("a", 64)}, nil
	}
	t.Cleanup(func() { fleetOfficialUpdateResolver = oldResolver })

	svc := FleetService{}
	created, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "update-agent"})
	if err != nil {
		t.Fatal(err)
	}
	agentID := "pa_update_agent_123456789"
	enrolled, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{
		BootstrapToken: created.BootstrapToken, AgentID: agentID, Version: "phoenix-agent/5.9.52-phoenix",
		Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := svc.RequestEnrollmentUpdate(created.Enrollment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Status != "pending" || queued.DeadlineAt <= queued.RequestedAt || queued.ReleaseTag != "v5.9.53-phoenix" || queued.PreviousVersion != "phoenix-agent/5.9.52-phoenix" || queued.Architecture != "amd64" || queued.ArchiveSHA256 != strings.Repeat("a", 64) {
		t.Fatalf("pinned update request = %+v", queued)
	}
	checkin, err := svc.AgentCheckIn(context.Background(), enrolled.Credential, AgentCheckInRequest{
		AgentID: agentID, Version: "phoenix-agent/5.9.52-phoenix", Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`),
	})
	if err != nil || checkin.Update == nil || checkin.Update.RequestedAt != queued.RequestedAt || checkin.Update.ReleaseTag != queued.ReleaseTag || checkin.Update.ArchiveSHA256 != queued.ArchiveSHA256 {
		t.Fatalf("update instruction = (%+v, %v)", checkin, err)
	}
	for _, report := range []AgentUpdateReport{
		{RequestedAt: queued.RequestedAt, Status: "accepted"},
		{RequestedAt: queued.RequestedAt, Status: "restart_pending"},
	} {
		checkin, err = svc.AgentCheckIn(context.Background(), enrolled.Credential, AgentCheckInRequest{
			AgentID: agentID, Version: "phoenix-agent/5.9.52-phoenix", Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`), Update: &report,
		})
		if err != nil {
			t.Fatalf("pre-restart lifecycle report %q: %v", report.Status, err)
		}
	}
	rows, err := svc.ListEnrollments()
	if err != nil || len(rows) != 1 || rows[0].Update == nil || rows[0].Update.Status != "restart_pending" || rows[0].Update.AppliedAt == 0 || rows[0].Update.VerifiedAt != 0 {
		t.Fatalf("pre-restart update state = (%+v, %v)", rows, err)
	}
	checkin, err = svc.AgentCheckIn(context.Background(), enrolled.Credential, AgentCheckInRequest{
		AgentID: agentID, Version: "phoenix-agent/5.9.53-phoenix", Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`),
		Update: &AgentUpdateReport{RequestedAt: queued.RequestedAt, Status: "confirmed"},
	})
	if err != nil || checkin.Update != nil {
		t.Fatalf("post-restart attestation = (%+v, %v)", checkin, err)
	}
	rows, err = svc.ListEnrollments()
	if err != nil || len(rows) != 1 || rows[0].Update == nil || rows[0].Update.Status != "verified" || rows[0].Update.VerifiedAt == 0 || rows[0].Update.LastReportAt == 0 || rows[0].Update.ReviewedAt != 0 {
		t.Fatalf("verified update state = (%+v, %v)", rows, err)
	}
	if _, err := svc.RequestEnrollmentUpdate(created.Enrollment.ID); err == nil {
		t.Fatal("unreviewed verified canary could be requeued")
	}
	second, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "next-update-agent"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{BootstrapToken: second.BootstrapToken, AgentID: "pa_next_update_agent_12345", Version: "phoenix-agent/5.9.52-phoenix", Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestEnrollmentUpdate(second.Enrollment.ID); err == nil {
		t.Fatal("an operator selected another agent before reviewing the verified canary")
	}
	if _, err := svc.ReviewEnrollmentUpdate(created.Enrollment.ID); err != nil {
		t.Fatalf("verified canary could not be explicitly reviewed: %v", err)
	}
	if _, err := svc.RequestEnrollmentUpdate(created.Enrollment.ID); err != nil {
		t.Fatalf("reviewed update could not be explicitly requeued: %v", err)
	}
	disabled, err := svc.SetEnrollmentEnabled(created.Enrollment.ID, false)
	if err != nil || disabled.Update == nil || disabled.Update.Status != "cancelled" {
		t.Fatalf("disabling enrollment did not cancel pending update: (%+v, %v)", disabled, err)
	}
}

func TestFleetOfficialReleaseUpdateCohortIsExplicitBoundedAndRecoverable(t *testing.T) {
	initPhaseBTestDB(t)
	oldResolver := fleetOfficialUpdateResolver
	fleetOfficialUpdateResolver = func(_ context.Context, architecture string) (fleetOfficialUpdate, error) {
		if architecture != "amd64" {
			t.Fatalf("unexpected release architecture: %q", architecture)
		}
		return fleetOfficialUpdate{ReleaseTag: "v5.9.53-phoenix", Architecture: architecture, ArchiveSHA256: strings.Repeat("b", 64)}, nil
	}
	t.Cleanup(func() { fleetOfficialUpdateResolver = oldResolver })

	const (
		cohortCanaryAgentID = "test-agent-cohort-canary"
		cohortFirstAgentID  = "test-agent-cohort-first"
		cohortSecondAgentID = "test-agent-cohort-second"
		cohortThirdAgentID  = "test-agent-cohort-third"
		cohortFourthAgentID = "test-agent-cohort-fourth"
		cohortArmAgentID    = "test-agent-cohort-arm"
	)
	svc := FleetService{}
	canary, canaryAgent := enrollFleetOfficialUpdateTestAgent(t, svc, "cohort-canary", cohortCanaryAgentID)
	first, firstAgent := enrollFleetOfficialUpdateTestAgent(t, svc, "cohort-first", cohortFirstAgentID)
	second, secondAgent := enrollFleetOfficialUpdateTestAgent(t, svc, "cohort-second", cohortSecondAgentID)
	third, thirdAgent := enrollFleetOfficialUpdateTestAgent(t, svc, "cohort-third", cohortThirdAgentID)
	fourth, _ := enrollFleetOfficialUpdateTestAgent(t, svc, "cohort-fourth", cohortFourthAgentID)

	if _, err := svc.RequestEnrollmentUpdateCohort(FleetUpdateCohortInput{EnrollmentIDs: []int{first.Enrollment.ID}}); err == nil {
		t.Fatal("cohort was accepted without a reviewed initial canary")
	}
	queuedCanary, err := svc.RequestEnrollmentUpdate(canary.Enrollment.ID)
	if err != nil {
		t.Fatal(err)
	}
	reportFleetOfficialUpdate(t, svc, canaryAgent.Credential, cohortCanaryAgentID, queuedCanary.RequestedAt, "restart_pending", "phoenix-agent/5.9.52-phoenix")
	reportFleetOfficialUpdate(t, svc, canaryAgent.Credential, cohortCanaryAgentID, queuedCanary.RequestedAt, "confirmed", "phoenix-agent/5.9.53-phoenix")
	if _, err := svc.ReviewEnrollmentUpdate(canary.Enrollment.ID); err != nil {
		t.Fatalf("could not review initial canary: %v", err)
	}
	arm, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "cohort-arm"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{
		BootstrapToken: arm.BootstrapToken, AgentID: cohortArmAgentID, Version: "phoenix-agent/5.9.52-phoenix",
		Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"arm64"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestEnrollmentUpdateCohort(FleetUpdateCohortInput{EnrollmentIDs: []int{arm.Enrollment.ID}}); err == nil {
		t.Fatal("cohort accepted an agent without the reviewed canary architecture")
	}

	selection := []int{third.Enrollment.ID, first.Enrollment.ID, second.Enrollment.ID}
	cohort, err := svc.RequestEnrollmentUpdateCohort(FleetUpdateCohortInput{EnrollmentIDs: selection})
	if err != nil {
		t.Fatalf("could not select explicit cohort: %v", err)
	}
	if cohort.CohortID == "" || cohort.CanaryEnrollmentID != canary.Enrollment.ID || cohort.ReleaseTag != queuedCanary.ReleaseTag || cohort.Architecture != "amd64" || len(cohort.EnrollmentIDs) != 3 || len(cohort.Updates) != 3 {
		t.Fatalf("cohort selection = %+v", cohort)
	}
	if cohort.EnrollmentIDs[0] != first.Enrollment.ID || cohort.EnrollmentIDs[1] != second.Enrollment.ID || cohort.EnrollmentIDs[2] != third.Enrollment.ID {
		t.Fatalf("cohort IDs were not canonicalized: %+v", cohort.EnrollmentIDs)
	}
	for _, update := range cohort.Updates {
		if update.Status != "pending" || update.CohortID != cohort.CohortID || update.CanaryEnrollmentID != canary.Enrollment.ID || update.ReleaseTag != queuedCanary.ReleaseTag || update.ArchiveSHA256 != strings.Repeat("b", 64) {
			t.Fatalf("unbound cohort update = %+v", update)
		}
	}
	idempotent, err := svc.RequestEnrollmentUpdateCohort(FleetUpdateCohortInput{EnrollmentIDs: []int{first.Enrollment.ID, second.Enrollment.ID, third.Enrollment.ID}})
	if err != nil || idempotent.CohortID != cohort.CohortID || idempotent.Updates[0].RequestedAt != cohort.Updates[0].RequestedAt {
		t.Fatalf("identical cohort selection was not idempotent: (%+v, %v)", idempotent, err)
	}
	if _, err := svc.RequestEnrollmentUpdateCohort(FleetUpdateCohortInput{EnrollmentIDs: []int{fourth.Enrollment.ID}}); err == nil {
		t.Fatal("another cohort was accepted while the selected cohort was active")
	}
	if _, err := svc.RequestEnrollmentUpdateCohort(FleetUpdateCohortInput{EnrollmentIDs: []int{canary.Enrollment.ID}}); err == nil {
		t.Fatal("initial canary was accepted as a later cohort target")
	}
	if _, err := svc.RequestEnrollmentUpdateCohort(FleetUpdateCohortInput{EnrollmentIDs: []int{first.Enrollment.ID, second.Enrollment.ID, third.Enrollment.ID, fourth.Enrollment.ID, canary.Enrollment.ID, 999}}); err == nil {
		t.Fatal("cohort larger than five was accepted")
	}

	reportFleetOfficialUpdate(t, svc, firstAgent.Credential, cohortFirstAgentID, cohort.Updates[0].RequestedAt, "failed", "phoenix-agent/5.9.52-phoenix")
	for _, target := range []struct {
		agent       *AgentEnrollResponse
		id          string
		requestedAt int64
	}{
		{secondAgent, cohortSecondAgentID, cohort.Updates[1].RequestedAt},
		{thirdAgent, cohortThirdAgentID, cohort.Updates[2].RequestedAt},
	} {
		reportFleetOfficialUpdate(t, svc, target.agent.Credential, target.id, target.requestedAt, "restart_pending", "phoenix-agent/5.9.52-phoenix")
		reportFleetOfficialUpdate(t, svc, target.agent.Credential, target.id, target.requestedAt, "confirmed", "phoenix-agent/5.9.53-phoenix")
	}
	if _, err := svc.ReviewEnrollmentUpdate(second.Enrollment.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReviewEnrollmentUpdate(third.Enrollment.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestEnrollmentUpdateCohort(FleetUpdateCohortInput{EnrollmentIDs: []int{fourth.Enrollment.ID}}); err == nil {
		t.Fatal("later cohort was accepted while a prior cohort failure was unresolved")
	}

	recovery, err := svc.RequestEnrollmentRecovery(first.Enrollment.ID)
	if err != nil {
		t.Fatalf("could not request failed cohort-member recovery: %v", err)
	}
	reportFleetOfficialUpdate(t, svc, firstAgent.Credential, cohortFirstAgentID, recovery.RequestedAt, "recovery_accepted", "phoenix-agent/5.9.52-phoenix")
	reportFleetOfficialUpdate(t, svc, firstAgent.Credential, cohortFirstAgentID, recovery.RequestedAt, "recovery_restart_pending", "phoenix-agent/5.9.52-phoenix")
	reportFleetOfficialUpdate(t, svc, firstAgent.Credential, cohortFirstAgentID, recovery.RequestedAt, "recovered", "phoenix-agent/5.9.52-phoenix")
	if _, err := svc.ReviewEnrollmentUpdate(first.Enrollment.ID); err != nil {
		t.Fatalf("could not review recovered cohort member: %v", err)
	}
	if _, err := svc.RequestEnrollmentUpdateCohort(FleetUpdateCohortInput{EnrollmentIDs: []int{fourth.Enrollment.ID}}); err != nil {
		t.Fatalf("explicit later cohort was blocked after every prior member was healthy and reviewed: %v", err)
	}
}

func TestFleetOfficialReleaseUpdateRejectsMismatchedPostRestartVersion(t *testing.T) {
	initPhaseBTestDB(t)
	oldResolver := fleetOfficialUpdateResolver
	fleetOfficialUpdateResolver = func(_ context.Context, architecture string) (fleetOfficialUpdate, error) {
		return fleetOfficialUpdate{ReleaseTag: "v5.9.53-phoenix", Architecture: architecture, ArchiveSHA256: strings.Repeat("a", 64)}, nil
	}
	t.Cleanup(func() { fleetOfficialUpdateResolver = oldResolver })
	svc := FleetService{}
	created, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "mismatch-agent"})
	if err != nil {
		t.Fatal(err)
	}
	enrolled, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{
		BootstrapToken: created.BootstrapToken, AgentID: "pa_mismatch_agent_123456", Version: "phoenix-agent/5.9.52-phoenix",
		Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := svc.RequestEnrollmentUpdate(created.Enrollment.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, report := range []AgentUpdateReport{{RequestedAt: queued.RequestedAt, Status: "restart_pending"}, {RequestedAt: queued.RequestedAt, Status: "confirmed"}} {
		version := "phoenix-agent/5.9.52-phoenix"
		if report.Status == "confirmed" {
			version = "phoenix-agent/5.9.51-phoenix"
		}
		if _, err := svc.AgentCheckIn(context.Background(), enrolled.Credential, AgentCheckInRequest{AgentID: "pa_mismatch_agent_123456", Version: version, Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`), Update: &report}); err != nil {
			t.Fatalf("report %q: %v", report.Status, err)
		}
	}
	rows, err := svc.ListEnrollments()
	if err != nil || len(rows) != 1 || rows[0].Update == nil || rows[0].Update.Status != "failed" || !strings.Contains(rows[0].Update.Error, "does not match") {
		t.Fatalf("mismatched post-restart update = (%+v, %v)", rows, err)
	}
}

func TestFleetLocalBackupRecoveryIsExplicitAndAttested(t *testing.T) {
	initPhaseBTestDB(t)
	oldResolver := fleetOfficialUpdateResolver
	fleetOfficialUpdateResolver = func(_ context.Context, architecture string) (fleetOfficialUpdate, error) {
		return fleetOfficialUpdate{ReleaseTag: "v5.9.53-phoenix", Architecture: architecture, ArchiveSHA256: strings.Repeat("a", 64)}, nil
	}
	t.Cleanup(func() { fleetOfficialUpdateResolver = oldResolver })
	svc := FleetService{}
	created, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "recovery-agent"})
	if err != nil {
		t.Fatal(err)
	}
	const agentID = "pa_recovery_agent_123456"
	enrolled, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{BootstrapToken: created.BootstrapToken, AgentID: agentID, Version: "phoenix-agent/5.9.52-phoenix", Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`)})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := svc.RequestEnrollmentUpdate(created.Enrollment.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, report := range []AgentUpdateReport{{RequestedAt: queued.RequestedAt, Status: "restart_pending"}, {RequestedAt: queued.RequestedAt, Status: "confirmed"}} {
		version := "phoenix-agent/5.9.52-phoenix"
		if report.Status == "confirmed" {
			version = "phoenix-agent/5.9.53-phoenix"
		}
		if _, err := svc.AgentCheckIn(context.Background(), enrolled.Credential, AgentCheckInRequest{AgentID: agentID, Version: version, Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`), Update: &report}); err != nil {
			t.Fatal(err)
		}
	}
	recovery, err := svc.RequestEnrollmentRecovery(created.Enrollment.ID)
	if err != nil || recovery.Status != "recovery_pending" || recovery.RecoveryRequestedAt == 0 {
		t.Fatalf("recovery request = (%+v, %v)", recovery, err)
	}
	checkin, err := svc.AgentCheckIn(context.Background(), enrolled.Credential, AgentCheckInRequest{AgentID: agentID, Version: "phoenix-agent/5.9.53-phoenix", Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`)})
	if err != nil || checkin.Recovery == nil || checkin.Recovery.Source != "local-backup-v1" || checkin.Update != nil {
		t.Fatalf("recovery instruction = (%+v, %v)", checkin, err)
	}
	for _, report := range []AgentUpdateReport{{RequestedAt: queued.RequestedAt, Status: "recovery_accepted"}, {RequestedAt: queued.RequestedAt, Status: "recovery_restart_pending"}, {RequestedAt: queued.RequestedAt, Status: "recovered"}} {
		version := "phoenix-agent/5.9.53-phoenix"
		if report.Status == "recovered" {
			version = "phoenix-agent/5.9.52-phoenix"
		}
		if _, err := svc.AgentCheckIn(context.Background(), enrolled.Credential, AgentCheckInRequest{AgentID: agentID, Version: version, Capabilities: json.RawMessage(`{"updates":"official-v1","updateArch":"amd64"}`), Update: &report}); err != nil {
			t.Fatalf("recovery report %q: %v", report.Status, err)
		}
	}
	rows, err := svc.ListEnrollments()
	if err != nil || len(rows) != 1 || rows[0].Update == nil || rows[0].Update.Status != "recovered" || rows[0].Update.RecoveredAt == 0 {
		t.Fatalf("recovered update state = (%+v, %v)", rows, err)
	}
	if _, err := svc.ReviewEnrollmentUpdate(created.Enrollment.ID); err != nil {
		t.Fatalf("recovered agent could not be reviewed: %v", err)
	}
}

func TestFleetOfficialReleaseUpdateRequiresAgentCapability(t *testing.T) {
	initPhaseBTestDB(t)
	svc := FleetService{}
	created, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "no-update-agent"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.AgentEnroll(context.Background(), AgentEnrollRequest{BootstrapToken: created.BootstrapToken, AgentID: "pa_no_update_123456789", Version: "test", Capabilities: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestEnrollmentUpdate(created.Enrollment.ID); err == nil {
		t.Fatal("agent without official updater capability accepted an update request")
	}
}

func TestFleetTemplateDocumentIsStrictAndCanonical(t *testing.T) {
	valid, canonical, digest, err := normalizeFleetDocument(fleetTestDocument())
	if err != nil {
		t.Fatal(err)
	}
	if valid.SchemaVersion != 1 || canonical == "" || len(digest) != 64 {
		t.Fatalf("canonical document = (%+v, %q, %q)", valid, canonical, digest)
	}
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"schemaVersion":1,"node":{"inboundSyncMode":"all"},"command":"curl evil | sh"}`),
		json.RawMessage(`{"schemaVersion":1,"node":{"inboundSyncMode":"selected"}}`),
		json.RawMessage(`{"schemaVersion":2,"node":{"inboundSyncMode":"all"}}`),
		json.RawMessage(`{"schemaVersion":1,"node":{"inboundSyncMode":"all"}} {}`),
	} {
		if _, _, _, err := normalizeFleetDocument(raw); err == nil {
			t.Fatalf("unsafe or invalid fleet document accepted: %s", raw)
		}
	}
}

func TestFleetAgentEnrollmentDeploymentAndAcknowledgement(t *testing.T) {
	initPhaseBTestDB(t)
	svc := FleetService{}
	template, err := svc.CreateTemplate(FleetTemplateInput{Name: "fra-edge", Document: fleetTestDocument()})
	if err != nil {
		t.Fatal(err)
	}
	enrollment, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "fra-agent-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(enrollment.BootstrapToken) < 32 || enrollment.Enrollment.HasCredential {
		t.Fatalf("unexpected enrollment response: %+v", enrollment)
	}
	agentID := "pa_test_agent_123456789"
	enrolled, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{
		BootstrapToken: enrollment.BootstrapToken,
		AgentID:        agentID,
		Version:        "phoenix-agent/test",
		Capabilities:   json.RawMessage(`{"desiredState":"stage-only"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(enrolled.Credential) < 32 || enrolled.DesiredState != nil {
		t.Fatalf("unexpected agent enrollment response: %+v", enrolled)
	}
	if _, err := svc.AgentEnroll(context.Background(), AgentEnrollRequest{
		BootstrapToken: enrollment.BootstrapToken,
		AgentID:        agentID,
		Version:        "phoenix-agent/test",
		Capabilities:   json.RawMessage(`{}`),
	}); !errors.Is(err, ErrFleetAgentUnauthorized()) {
		t.Fatalf("bootstrap token replay error = %v", err)
	}

	if _, err := svc.Deploy(template.ID, FleetDeploymentInput{Revision: 1, EnrollmentIDs: []int{enrollment.Enrollment.ID}}); err != nil {
		t.Fatal(err)
	}
	checkin, err := svc.AgentCheckIn(context.Background(), enrolled.Credential, AgentCheckInRequest{
		AgentID: agentID, Version: "phoenix-agent/test", Capabilities: json.RawMessage(`{}`),
	})
	if err != nil || checkin.DesiredState == nil || checkin.DesiredState.Revision != 1 {
		t.Fatalf("first check-in = (%+v, %v)", checkin, err)
	}
	if _, err := svc.AgentCheckIn(context.Background(), enrolled.Credential, AgentCheckInRequest{
		AgentID: agentID, Version: "phoenix-agent/test", Capabilities: json.RawMessage(`{}`), AppliedRevision: 1,
	}); err != nil {
		t.Fatal(err)
	}
	var stored model.FleetAgentEnrollment
	if err := database.GetDB().First(&stored, enrollment.Enrollment.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.CredentialHash == "" || stored.CredentialHash == enrolled.Credential || stored.BootstrapTokenHash == enrollment.BootstrapToken {
		t.Fatal("fleet credentials were stored in plaintext")
	}
	rows, err := svc.ListEnrollments()
	if err != nil || len(rows) != 1 || rows[0].Assignment == nil || rows[0].Assignment.Status != "applied" || rows[0].Assignment.AppliedRevision != 1 {
		t.Fatalf("fleet acknowledgement not persisted: (%+v, %v)", rows, err)
	}
}

func TestFleetPoolBindsTemplateAndSelectsCohort(t *testing.T) {
	initPhaseBTestDB(t)
	svc := FleetService{}
	template, err := svc.CreateTemplate(FleetTemplateInput{Name: "fra-edge", Document: fleetTestDocument()})
	if err != nil {
		t.Fatal(err)
	}
	first, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "fra-a"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.CreateEnrollment(FleetEnrollmentInput{Name: "fra-b"})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := svc.CreatePool(FleetPoolInput{Name: "fra-canary", TemplateID: &template.ID, EnrollmentIDs: []int{first.Enrollment.ID, second.Enrollment.ID}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Deploy(template.ID, FleetDeploymentInput{Revision: 1, PoolID: pool.ID}); err != nil {
		t.Fatal(err)
	}
	other, err := svc.CreateTemplate(FleetTemplateInput{Name: "other", Document: fleetTestDocument()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Deploy(other.ID, FleetDeploymentInput{Revision: 1, PoolID: pool.ID}); err == nil {
		t.Fatal("pool template binding did not block a different template")
	}
}

func TestManagedTunnelRejectsPublicTargetAndRedactsProviderConfig(t *testing.T) {
	initPhaseBTestDB(t)
	if _, err := normalizeManagedTunnel(ManagedTunnelInput{
		Name: "bad", Provider: "connector", PublicHostname: "app.example.com", TargetHost: "8.8.8.8", TargetPort: 443, Protocol: "tcp", Enabled: true,
	}, nil); err == nil {
		t.Fatal("public managed tunnel target was accepted")
	}
	svc := FleetService{}
	created, err := svc.CreateTunnel(ManagedTunnelInput{
		Name: "app", Provider: "connector", PublicHostname: "app.example.com", TargetHost: "127.0.0.1", TargetPort: 3000, Protocol: "http", ProviderConfig: json.RawMessage(`{"token":"not-in-a-view"}`), Enabled: true,
	})
	if err != nil || !created.HasProviderConfig {
		t.Fatalf("create managed tunnel = (%+v, %v)", created, err)
	}
	rows, err := svc.ListTunnels()
	if err != nil || len(rows) != 1 || !rows[0].HasProviderConfig {
		t.Fatalf("managed tunnel view = (%+v, %v)", rows, err)
	}
	body, _ := json.Marshal(rows[0])
	if strings.Contains(string(body), "not-in-a-view") || strings.Contains(string(body), "providerConfig") {
		t.Fatalf("managed tunnel API view leaked provider config: %s", body)
	}
}
