package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"github.com/Dark-Sky07/phoenix/internal/util/netsafe"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	fleetTemplateSchemaVersion = 1
	fleetBootstrapLifetime     = 15 * time.Minute
	fleetCredentialLifetime    = 90 * 24 * time.Hour
	fleetCredentialRotateAhead = 7 * 24 * time.Hour
	fleetUpdateAckDeadline     = 30 * time.Minute
	managedTunnelSecretPurpose = "managed-tunnel-provider-v1"
	maxAgentDesiredStateBytes  = 96 * 1024
	maxOfficialReleaseResponse = 128 * 1024
	maxOfficialChecksumSidecar = 4 * 1024
)

var (
	fleetIdentifierRE           = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	fleetInstallerPanelURLRE    = regexp.MustCompile(`^https://[A-Za-z0-9._:/\[\]-]+$`)
	fleetOfficialReleaseTagRE   = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+-phoenix$`)
	fleetOfficialUpdateResolver = resolveFleetOfficialUpdate
)

// FleetTemplateDocument is intentionally a small declarative contract. There
// is no command, URL, filesystem path, or arbitrary execution surface here.
type FleetTemplateDocument struct {
	SchemaVersion    int               `json:"schemaVersion"`
	Labels           map[string]string `json:"labels,omitempty"`
	Node             FleetNodePolicy   `json:"node"`
	ManagedTunnelIDs []int             `json:"managedTunnelIds,omitempty"`
}

type FleetNodePolicy struct {
	InboundSyncMode string   `json:"inboundSyncMode"`
	InboundTags     []string `json:"inboundTags,omitempty"`
}

type FleetTemplateInput struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Document    json.RawMessage `json:"document"`
}

type FleetTemplateRevisionInput struct {
	Document json.RawMessage `json:"document"`
}

type FleetTemplateView struct {
	ID              int                         `json:"id"`
	Name            string                      `json:"name"`
	Description     string                      `json:"description"`
	CurrentRevision int                         `json:"currentRevision"`
	Enabled         bool                        `json:"enabled"`
	CreatedAt       int64                       `json:"createdAt"`
	UpdatedAt       int64                       `json:"updatedAt"`
	Revisions       []FleetTemplateRevisionView `json:"revisions,omitempty"`
}

type FleetTemplateRevisionView struct {
	Revision  int                   `json:"revision"`
	Document  FleetTemplateDocument `json:"document"`
	SHA256    string                `json:"sha256"`
	CreatedAt int64                 `json:"createdAt"`
}

type FleetEnrollmentInput struct {
	Name   string `json:"name"`
	NodeID *int   `json:"nodeId,omitempty"`
}

type FleetEnrollmentView struct {
	ID                  int                          `json:"id"`
	Name                string                       `json:"name"`
	NodeID              *int                         `json:"nodeId,omitempty"`
	AgentID             string                       `json:"agentId,omitempty"`
	BootstrapExpiresAt  int64                        `json:"bootstrapExpiresAt,omitempty"`
	BootstrapUsedAt     int64                        `json:"bootstrapUsedAt,omitempty"`
	CredentialExpiresAt int64                        `json:"credentialExpiresAt,omitempty"`
	CredentialRotatedAt int64                        `json:"credentialRotatedAt,omitempty"`
	HasCredential       bool                         `json:"hasCredential"`
	Enabled             bool                         `json:"enabled"`
	Capabilities        any                          `json:"capabilities,omitempty"`
	Version             string                       `json:"version,omitempty"`
	Status              string                       `json:"status"`
	LastCheckInAt       int64                        `json:"lastCheckInAt,omitempty"`
	LastError           string                       `json:"lastError,omitempty"`
	Assignment          *FleetAssignmentView         `json:"assignment,omitempty"`
	TunnelStatuses      []FleetAgentTunnelStatusView `json:"tunnelStatuses,omitempty"`
	Update              *FleetAgentUpdateView        `json:"update,omitempty"`
	CreatedAt           int64                        `json:"createdAt"`
	UpdatedAt           int64                        `json:"updatedAt"`
}

type FleetAgentUpdateView struct {
	RequestedAt         int64  `json:"requestedAt"`
	DeadlineAt          int64  `json:"deadlineAt"`
	Status              string `json:"status"`
	ReleaseTag          string `json:"releaseTag,omitempty"`
	PreviousVersion     string `json:"previousVersion,omitempty"`
	Architecture        string `json:"architecture,omitempty"`
	ArchiveSHA256       string `json:"archiveSha256,omitempty"`
	Error               string `json:"error,omitempty"`
	AttemptedAt         int64  `json:"attemptedAt,omitempty"`
	AppliedAt           int64  `json:"appliedAt,omitempty"`
	LastReportAt        int64  `json:"lastReportAt,omitempty"`
	VerifiedAt          int64  `json:"verifiedAt,omitempty"`
	ReviewedAt          int64  `json:"reviewedAt,omitempty"`
	RecoveryRequestedAt int64  `json:"recoveryRequestedAt,omitempty"`
	RecoveryAttemptedAt int64  `json:"recoveryAttemptedAt,omitempty"`
	RecoveredAt         int64  `json:"recoveredAt,omitempty"`
	CohortID            string `json:"cohortId,omitempty"`
	CanaryEnrollmentID  int    `json:"canaryEnrollmentId,omitempty"`
}

// FleetUpdateCohortInput accepts only the explicit agents an operator selected
// for one later rollout stage. It has no release, URL, binary, path, command,
// script, argument, environment, or artifact field: those are inherited only
// from a previously reviewed healthy initial canary.
type FleetUpdateCohortInput struct {
	EnrollmentIDs []int `json:"enrollmentIds"`
}

// FleetUpdateCohortResult is durable selection evidence for one bounded later
// stage. Each update remains independently attested and reviewed.
type FleetUpdateCohortResult struct {
	CohortID           string                 `json:"cohortId"`
	CanaryEnrollmentID int                    `json:"canaryEnrollmentId"`
	ReleaseTag         string                 `json:"releaseTag"`
	Architecture       string                 `json:"architecture"`
	EnrollmentIDs      []int                  `json:"enrollmentIds"`
	Updates            []FleetAgentUpdateView `json:"updates"`
}

type FleetAssignmentView struct {
	TemplateID      int    `json:"templateId"`
	TemplateName    string `json:"templateName,omitempty"`
	DesiredRevision int    `json:"desiredRevision"`
	AppliedRevision int    `json:"appliedRevision"`
	Status          string `json:"status"`
	LastError       string `json:"lastError,omitempty"`
	LastAttemptAt   int64  `json:"lastAttemptAt,omitempty"`
	AppliedAt       int64  `json:"appliedAt,omitempty"`
}

type FleetAgentTunnelStatusView struct {
	TunnelID   int    `json:"tunnelId"`
	Provider   string `json:"provider"`
	Status     string `json:"status"`
	PID        int    `json:"pid,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	ObservedAt int64  `json:"observedAt,omitempty"`
	UpdatedAt  int64  `json:"updatedAt,omitempty"`
}

type FleetEnrollmentCreateResult struct {
	Enrollment     FleetEnrollmentView `json:"enrollment"`
	BootstrapToken string              `json:"bootstrapToken"`
}

// FleetInstallerInput describes only the central-panel endpoint that the
// operator wants placed in a one-time local bootstrap script. It is not an
// execution request: the administrator explicitly copies the resulting script
// to a node and runs it locally as root.
type FleetInstallerInput struct {
	PanelURL   string `json:"panelUrl"`
	CertSHA256 string `json:"certSha256,omitempty"`
}

// FleetInstallerResult contains a newly issued bootstrap token only within the
// generated shell script. Neither it nor the script is stored by the panel.
type FleetInstallerResult struct {
	Enrollment         FleetEnrollmentView `json:"enrollment"`
	BootstrapExpiresAt int64               `json:"bootstrapExpiresAt"`
	Script             string              `json:"script"`
}

type FleetCredentialRotateResult struct {
	Enrollment FleetEnrollmentView `json:"enrollment"`
	Credential string              `json:"credential"`
}

type FleetDeploymentInput struct {
	Revision      int   `json:"revision"`
	PoolID        int   `json:"poolId,omitempty"`
	EnrollmentIDs []int `json:"enrollmentIds,omitempty"`
}

type FleetPoolInput struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	TemplateID    *int   `json:"templateId,omitempty"`
	EnrollmentIDs []int  `json:"enrollmentIds"`
	Enabled       bool   `json:"enabled"`
}

type FleetPoolView struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	TemplateID    *int   `json:"templateId,omitempty"`
	Enabled       bool   `json:"enabled"`
	EnrollmentIDs []int  `json:"enrollmentIds"`
	CreatedAt     int64  `json:"createdAt"`
	UpdatedAt     int64  `json:"updatedAt"`
}

type ManagedTunnelInput struct {
	Name           string          `json:"name"`
	Provider       string          `json:"provider"`
	PublicHostname string          `json:"publicHostname"`
	TargetHost     string          `json:"targetHost"`
	TargetPort     int             `json:"targetPort"`
	Protocol       string          `json:"protocol"`
	ProviderConfig json.RawMessage `json:"providerConfig,omitempty"`
	Enabled        bool            `json:"enabled"`
}

type ManagedTunnelView struct {
	ID                int    `json:"id"`
	Name              string `json:"name"`
	Provider          string `json:"provider"`
	PublicHostname    string `json:"publicHostname"`
	TargetHost        string `json:"targetHost"`
	TargetPort        int    `json:"targetPort"`
	Protocol          string `json:"protocol"`
	HasProviderConfig bool   `json:"hasProviderConfig"`
	Enabled           bool   `json:"enabled"`
	CreatedAt         int64  `json:"createdAt"`
	UpdatedAt         int64  `json:"updatedAt"`
}

// AgentEnrollRequest and AgentCheckInRequest are separate from operator API
// shapes. In particular, only the one-time bootstrap endpoint receives the
// bootstrap value and it is never included in a loggable URL.
type AgentEnrollRequest struct {
	BootstrapToken string          `json:"bootstrapToken"`
	AgentID        string          `json:"agentId"`
	Version        string          `json:"version"`
	Capabilities   json.RawMessage `json:"capabilities,omitempty"`
}

type AgentCheckInRequest struct {
	AgentID         string              `json:"agentId"`
	Version         string              `json:"version"`
	Capabilities    json.RawMessage     `json:"capabilities,omitempty"`
	AppliedRevision int                 `json:"appliedRevision"`
	ApplyError      string              `json:"applyError,omitempty"`
	Tunnels         []AgentTunnelReport `json:"tunnels,omitempty"`
	Update          *AgentUpdateReport  `json:"update,omitempty"`
}

// AgentUpdateReport acknowledges only a panel-issued official-release update
// request. There is deliberately no URL, binary, argument, or script field.
type AgentUpdateReport struct {
	RequestedAt int64  `json:"requestedAt"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
}

type AgentUpdateInstruction struct {
	RequestedAt   int64  `json:"requestedAt"`
	Source        string `json:"source"`
	ReleaseTag    string `json:"releaseTag"`
	Architecture  string `json:"architecture"`
	ArchiveSHA256 string `json:"archiveSha256"`
}

// AgentRecoveryInstruction is a closed enum that binds a recovery request to
// the agent's already-local backup for one specific update. It carries no
// artifact, URL, path, command, argument, or operator-controlled data.
type AgentRecoveryInstruction struct {
	RequestedAt int64  `json:"requestedAt"`
	Source      string `json:"source"`
}

type fleetOfficialUpdate struct {
	ReleaseTag    string
	Architecture  string
	ArchiveSHA256 string
}

// AgentTunnelReport is bounded operational status, not connector output. It
// lets the panel expose a failed/stopped tunnel without receiving a secret,
// command line, or unbounded provider log.
type AgentTunnelReport struct {
	TunnelID   int    `json:"tunnelId"`
	Provider   string `json:"provider"`
	Status     string `json:"status"`
	PID        int    `json:"pid,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	ObservedAt int64  `json:"observedAt,omitempty"`
}

type AgentTunnelDelivery struct {
	ID             int             `json:"id"`
	Name           string          `json:"name"`
	Provider       string          `json:"provider"`
	PublicHostname string          `json:"publicHostname"`
	TargetHost     string          `json:"targetHost"`
	TargetPort     int             `json:"targetPort"`
	Protocol       string          `json:"protocol"`
	ProviderConfig json.RawMessage `json:"providerConfig,omitempty"`
}

type AgentDesiredState struct {
	TemplateID int                   `json:"templateId"`
	Revision   int                   `json:"revision"`
	Document   FleetTemplateDocument `json:"document"`
	Tunnels    []AgentTunnelDelivery `json:"tunnels,omitempty"`
}

type AgentEnrollResponse struct {
	Credential          string             `json:"credential"`
	CredentialExpiresAt int64              `json:"credentialExpiresAt"`
	DesiredState        *AgentDesiredState `json:"desiredState,omitempty"`
}

type AgentCheckInResponse struct {
	Credential          string                    `json:"credential,omitempty"`
	CredentialExpiresAt int64                     `json:"credentialExpiresAt"`
	DesiredState        *AgentDesiredState        `json:"desiredState,omitempty"`
	Update              *AgentUpdateInstruction   `json:"update,omitempty"`
	Recovery            *AgentRecoveryInstruction `json:"recovery,omitempty"`
	Disabled            bool                      `json:"disabled,omitempty"`
}

type FleetService struct{}

func (FleetService) ListTemplates() ([]FleetTemplateView, error) {
	var rows []model.FleetTemplate
	if err := database.GetDB().Order("name asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]FleetTemplateView, 0, len(rows))
	for i := range rows {
		out = append(out, fleetTemplateView(&rows[i]))
	}
	return out, nil
}

func (FleetService) GetTemplate(id int) (*FleetTemplateView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet template id")
	}
	var row model.FleetTemplate
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	view := fleetTemplateView(&row)
	var revisions []model.FleetTemplateRevision
	if err := database.GetDB().Where("template_id = ?", id).Order("revision asc").Find(&revisions).Error; err != nil {
		return nil, err
	}
	view.Revisions = make([]FleetTemplateRevisionView, 0, len(revisions))
	for i := range revisions {
		doc, err := decodeFleetDocument(revisions[i].Document)
		if err != nil {
			return nil, fmt.Errorf("stored fleet template revision %d is invalid: %w", revisions[i].Revision, err)
		}
		view.Revisions = append(view.Revisions, FleetTemplateRevisionView{
			Revision: revisions[i].Revision, Document: doc, SHA256: revisions[i].SHA256, CreatedAt: revisions[i].CreatedAt,
		})
	}
	return &view, nil
}

func (FleetService) CreateTemplate(in FleetTemplateInput) (*FleetTemplateView, error) {
	name, description, doc, canonical, digest, err := normalizeFleetTemplateInput(in)
	if err != nil {
		return nil, err
	}
	row := model.FleetTemplate{Name: name, Description: description, CurrentRevision: 1, Enabled: true}
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return tx.Create(&model.FleetTemplateRevision{TemplateID: row.ID, Revision: 1, Document: canonical, SHA256: digest}).Error
	}); err != nil {
		return nil, err
	}
	return &FleetTemplateView{ID: row.ID, Name: row.Name, Description: row.Description, CurrentRevision: 1, Enabled: row.Enabled, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		Revisions: []FleetTemplateRevisionView{{Revision: 1, Document: doc, SHA256: digest}}}, nil
}

func (FleetService) SetTemplateEnabled(id int, enabled bool) (*FleetTemplateView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet template id")
	}
	var row model.FleetTemplate
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	if err := database.GetDB().Model(&row).Update("enabled", enabled).Error; err != nil {
		return nil, err
	}
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	view := fleetTemplateView(&row)
	return &view, nil
}

func (FleetService) CreateRevision(id int, in FleetTemplateRevisionInput) (*FleetTemplateView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet template id")
	}
	doc, canonical, digest, err := normalizeFleetDocument(in.Document)
	if err != nil {
		return nil, err
	}
	if err := validateManagedTunnelReferences(doc.ManagedTunnelIDs); err != nil {
		return nil, err
	}
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var tmpl model.FleetTemplate
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&tmpl, id).Error; err != nil {
			return err
		}
		next := tmpl.CurrentRevision + 1
		if err := tx.Create(&model.FleetTemplateRevision{TemplateID: id, Revision: next, Document: canonical, SHA256: digest}).Error; err != nil {
			return err
		}
		return tx.Model(&tmpl).Update("current_revision", next).Error
	}); err != nil {
		return nil, err
	}
	return (FleetService{}).GetTemplate(id)
}

func (FleetService) ListEnrollments() ([]FleetEnrollmentView, error) {
	var rows []model.FleetAgentEnrollment
	if err := database.GetDB().Order("name asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	assignments, err := fleetAssignmentsByEnrollment()
	if err != nil {
		return nil, err
	}
	tunnelStatuses, err := fleetTunnelStatusesByEnrollment()
	if err != nil {
		return nil, err
	}
	out := make([]FleetEnrollmentView, 0, len(rows))
	for i := range rows {
		view := fleetEnrollmentView(&rows[i])
		view.Assignment = assignments[rows[i].ID]
		view.TunnelStatuses = tunnelStatuses[rows[i].ID]
		out = append(out, view)
	}
	return out, nil
}

func (FleetService) ListPools() ([]FleetPoolView, error) {
	var rows []model.FleetPool
	if err := database.GetDB().Order("name asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	members, err := fleetPoolMembers()
	if err != nil {
		return nil, err
	}
	out := make([]FleetPoolView, 0, len(rows))
	for i := range rows {
		out = append(out, fleetPoolView(&rows[i], members[rows[i].ID]))
	}
	return out, nil
}

func (FleetService) CreatePool(in FleetPoolInput) (*FleetPoolView, error) {
	name, description, templateID, members, err := normalizeFleetPoolInput(in)
	if err != nil {
		return nil, err
	}
	row := model.FleetPool{Name: name, Description: description, TemplateID: templateID, Enabled: in.Enabled}
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return replaceFleetPoolMembers(tx, row.ID, members)
	}); err != nil {
		return nil, err
	}
	return &FleetPoolView{ID: row.ID, Name: row.Name, Description: row.Description, TemplateID: row.TemplateID, Enabled: row.Enabled, EnrollmentIDs: members, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}, nil
}

func (FleetService) UpdatePool(id int, in FleetPoolInput) (*FleetPoolView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet pool id")
	}
	name, description, templateID, members, err := normalizeFleetPoolInput(in)
	if err != nil {
		return nil, err
	}
	var row model.FleetPool
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&row, id).Error; err != nil {
			return err
		}
		if err := tx.Model(&row).Updates(map[string]any{"name": name, "description": description, "template_id": templateID, "enabled": in.Enabled}).Error; err != nil {
			return err
		}
		return replaceFleetPoolMembers(tx, id, members)
	}); err != nil {
		return nil, err
	}
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	view := fleetPoolView(&row, members)
	return &view, nil
}

func (FleetService) DeletePool(id int) error {
	if id <= 0 {
		return common.NewError("invalid fleet pool id")
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("pool_id = ?", id).Delete(&model.FleetPoolMember{}).Error; err != nil {
			return err
		}
		result := tx.Delete(&model.FleetPool{}, id)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

func (FleetService) CreateEnrollment(in FleetEnrollmentInput) (*FleetEnrollmentCreateResult, error) {
	name, err := normalizeFleetName(in.Name, "agent enrollment")
	if err != nil {
		return nil, err
	}
	if in.NodeID != nil {
		if *in.NodeID <= 0 {
			return nil, common.NewError("invalid legacy node id")
		}
		var count int64
		if err := database.GetDB().Model(&model.Node{}).Where("id = ?", *in.NodeID).Count(&count).Error; err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, common.NewError("legacy node does not exist")
		}
	}
	bootstrap, err := fleetRandomToken()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	row := model.FleetAgentEnrollment{
		Name: name, NodeID: in.NodeID, BootstrapTokenHash: fleetTokenHash(bootstrap),
		BootstrapExpiresAt: now.Add(fleetBootstrapLifetime).UnixMilli(), Enabled: true, Status: "pending",
	}
	if err := database.GetDB().Create(&row).Error; err != nil {
		return nil, err
	}
	return &FleetEnrollmentCreateResult{Enrollment: fleetEnrollmentView(&row), BootstrapToken: bootstrap}, nil
}

// CreateEnrollmentInstaller issues a replacement one-time bootstrap token for
// a pending enrollment and renders a script for an administrator to run on the
// target node. The panel never contacts that node, stores SSH credentials, or
// executes this script. Reissuing invalidates any earlier unconsumed bootstrap
// token for the same enrollment.
func (FleetService) CreateEnrollmentInstaller(id int, in FleetInstallerInput) (*FleetInstallerResult, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet enrollment id")
	}
	panelURL, err := normalizeFleetInstallerPanelURL(in.PanelURL)
	if err != nil {
		return nil, err
	}
	certPin, err := normalizeFleetInstallerCertPin(in.CertSHA256)
	if err != nil {
		return nil, err
	}
	bootstrap, err := fleetRandomToken()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	expiresAt := now.Add(fleetBootstrapLifetime).UnixMilli()
	var row model.FleetAgentEnrollment
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&row, id).Error; err != nil {
			return err
		}
		if !row.Enabled {
			return common.NewError("disabled fleet enrollment cannot receive an installer")
		}
		if row.AgentID != nil || row.BootstrapUsedAt != 0 {
			return common.NewError("agent has already enrolled; rotate its credential instead")
		}
		result := tx.Model(&row).Where("id = ? AND bootstrap_used_at = ? AND enabled = ?", row.ID, 0, true).Updates(map[string]any{
			"bootstrap_token_hash": fleetTokenHash(bootstrap),
			"bootstrap_expires_at": expiresAt,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return common.NewError("fleet enrollment changed while issuing installer; try again")
		}
		return tx.First(&row, id).Error
	}); err != nil {
		return nil, err
	}
	return &FleetInstallerResult{
		Enrollment:         fleetEnrollmentView(&row),
		BootstrapExpiresAt: expiresAt,
		Script:             renderFleetEnrollmentInstaller(panelURL, certPin, bootstrap),
	}, nil
}

// RequestEnrollmentUpdate schedules exactly one enrolled agent to install the
// latest official PHOENIX release. The global canary gate requires any earlier
// canary to reach post-restart attestation and receive explicit operator review
// before another enrollment may be selected. It is an enum-only request:
// neither an operator nor a panel response can select a URL, binary, argument
// list, script, filesystem target, or rollback artifact.
func (FleetService) RequestEnrollmentUpdate(id int) (*FleetAgentUpdateView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet enrollment id")
	}
	var current model.FleetAgentEnrollment
	if err := database.GetDB().First(&current, id).Error; err != nil {
		return nil, err
	}
	architecture, ok := agentOfficialUpdateArchitecture(current.Capabilities)
	if !current.Enabled || current.AgentID == nil || *current.AgentID == "" {
		return nil, common.NewError("fleet agent must be enrolled and enabled before it can be updated")
	}
	if !ok {
		return nil, common.NewError("fleet agent does not support verified official-release updates")
	}
	release, err := fleetOfficialUpdateResolver(context.Background(), architecture)
	if err != nil {
		return nil, fmt.Errorf("resolve official PHOENIX release: %w", err)
	}
	if release.Architecture != architecture || !fleetOfficialReleaseTagRE.MatchString(release.ReleaseTag) || len(release.ArchiveSHA256) != sha256.Size*2 {
		return nil, common.NewError("official PHOENIX release metadata is invalid")
	}
	if digest, err := hex.DecodeString(release.ArchiveSHA256); err != nil || len(digest) != sha256.Size {
		return nil, common.NewError("official PHOENIX release metadata is invalid")
	}
	now := time.Now()
	deadline := now.Add(fleetUpdateAckDeadline)
	var row model.FleetAgentEnrollment
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		rows, err := lockFleetEnrollmentRows(tx)
		if err != nil {
			return err
		}
		selected := findFleetEnrollment(rows, id)
		if selected == nil {
			return gorm.ErrRecordNotFound
		}
		row = *selected
		if !row.Enabled || row.AgentID == nil || *row.AgentID == "" {
			return common.NewError("fleet agent must be enrolled and enabled before it can be updated")
		}
		if currentArchitecture, supported := agentOfficialUpdateArchitecture(row.Capabilities); !supported || currentArchitecture != architecture {
			return common.NewError("fleet agent update capability changed; refresh and try again")
		}
		if row.UpdateStatus == "verified" || row.UpdateStatus == "recovered" {
			if row.UpdateReviewedAt == 0 {
				return common.NewError("operator must review the verified canary before another update")
			}
		}
		if fleetUpdateActive(row.UpdateStatus) {
			return common.NewError("fleet agent already has an update in progress")
		}
		if err := requireReviewedFleetCanary(rows, map[int]struct{}{row.ID: {}}); err != nil {
			return err
		}
		return tx.Model(&row).Updates(map[string]any{
			"update_requested_at":          now.UnixMilli(),
			"update_deadline_at":           deadline.UnixMilli(),
			"update_status":                "pending",
			"update_release_tag":           release.ReleaseTag,
			"update_previous_version":      trimBounded(row.Version, 128),
			"update_architecture":          release.Architecture,
			"update_archive_sha256":        release.ArchiveSHA256,
			"update_error":                 "",
			"update_attempted_at":          0,
			"update_applied_at":            0,
			"update_last_report_at":        0,
			"update_verified_at":           0,
			"update_reviewed_at":           0,
			"update_recovery_requested_at": 0,
			"update_recovery_attempted_at": 0,
			"update_recovered_at":          0,
			"update_cohort_id":             "",
			"update_canary_enrollment_id":  row.ID,
		}).Error
	}); err != nil {
		return nil, err
	}
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	view := fleetAgentUpdateView(&row)
	return &view, nil
}

// RequestEnrollmentUpdateCohort queues one explicit later cohort of at most
// five agents. The only accepted input is the selected enrollment IDs. Its
// pinned release identity and digest are copied from a reviewed healthy initial
// canary with the same declared architecture; this method never resolves a new
// release or accepts any artifact, URL, path, command, arguments, or script.
func (FleetService) RequestEnrollmentUpdateCohort(in FleetUpdateCohortInput) (*FleetUpdateCohortResult, error) {
	ids, err := normalizeFleetUpdateCohortIDs(in.EnrollmentIDs)
	if err != nil {
		return nil, err
	}
	cohortID, err := fleetRandomToken()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	deadline := now.Add(fleetUpdateAckDeadline)
	var result FleetUpdateCohortResult
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		rows, err := lockFleetEnrollmentRows(tx)
		if err != nil {
			return err
		}
		selected := make(map[int]*model.FleetAgentEnrollment, len(ids))
		for _, id := range ids {
			row := findFleetEnrollment(rows, id)
			if row == nil {
				return common.NewError("one or more fleet enrollments do not exist")
			}
			selected[id] = row
		}

		architecture, err := cohortUpdateArchitecture(selected, ids)
		if err != nil {
			return err
		}
		canary := reviewedFleetUpdateCanary(rows, selected, architecture)
		if canary == nil {
			return common.NewError("a reviewed healthy initial canary with the same pinned architecture is required before selecting a cohort")
		}
		if err := validateFleetPinnedUpdate(canary.UpdateReleaseTag, canary.UpdateArchitecture, canary.UpdateArchiveSHA256); err != nil {
			return common.NewError("reviewed canary has invalid pinned official-release evidence")
		}

		// A browser or network retry of the exact selection is safe: it returns
		// the already persisted cohort rather than creating another rollout.
		if existing, ok := existingFleetUpdateCohort(rows, ids, canary); ok {
			result = existing
			return nil
		}
		if err := requireReviewedFleetCanary(rows, mapFromFleetIDs(ids)); err != nil {
			return err
		}
		for _, id := range ids {
			row := selected[id]
			if fleetUpdateActive(row.UpdateStatus) {
				return common.NewError("one or more selected fleet agents already has an update in progress")
			}
			if (row.UpdateStatus == "verified" || row.UpdateStatus == "recovered") && row.UpdateReviewedAt > 0 && row.UpdateReleaseTag == canary.UpdateReleaseTag {
				return common.NewError("a selected fleet agent already has a reviewed healthy update for this pinned release")
			}
		}

		updates := make([]FleetAgentUpdateView, 0, len(ids))
		for _, id := range ids {
			row := selected[id]
			values := map[string]any{
				"update_requested_at":          now.UnixMilli(),
				"update_deadline_at":           deadline.UnixMilli(),
				"update_status":                "pending",
				"update_release_tag":           canary.UpdateReleaseTag,
				"update_previous_version":      trimBounded(row.Version, 128),
				"update_architecture":          canary.UpdateArchitecture,
				"update_archive_sha256":        canary.UpdateArchiveSHA256,
				"update_error":                 "",
				"update_attempted_at":          0,
				"update_applied_at":            0,
				"update_last_report_at":        0,
				"update_verified_at":           0,
				"update_reviewed_at":           0,
				"update_recovery_requested_at": 0,
				"update_recovery_attempted_at": 0,
				"update_recovered_at":          0,
				"update_cohort_id":             cohortID,
				"update_canary_enrollment_id":  canary.ID,
			}
			update := tx.Model(row).Where("id = ?", row.ID).Updates(values)
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected != 1 {
				return common.NewError("fleet enrollment changed while selecting update cohort; try again")
			}
			row.UpdateRequestedAt = now.UnixMilli()
			row.UpdateDeadlineAt = deadline.UnixMilli()
			row.UpdateStatus = "pending"
			row.UpdateReleaseTag = canary.UpdateReleaseTag
			row.UpdatePreviousVersion = trimBounded(row.Version, 128)
			row.UpdateArchitecture = canary.UpdateArchitecture
			row.UpdateArchiveSHA256 = canary.UpdateArchiveSHA256
			row.UpdateError = ""
			row.UpdateAttemptedAt = 0
			row.UpdateAppliedAt = 0
			row.UpdateLastReportAt = 0
			row.UpdateVerifiedAt = 0
			row.UpdateReviewedAt = 0
			row.UpdateRecoveryRequestedAt = 0
			row.UpdateRecoveryAttemptedAt = 0
			row.UpdateRecoveredAt = 0
			row.UpdateCohortID = cohortID
			row.UpdateCanaryEnrollmentID = canary.ID
			updates = append(updates, fleetAgentUpdateView(row))
		}
		result = FleetUpdateCohortResult{
			CohortID: cohortID, CanaryEnrollmentID: canary.ID, ReleaseTag: canary.UpdateReleaseTag,
			Architecture: canary.UpdateArchitecture, EnrollmentIDs: append([]int(nil), ids...), Updates: updates,
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return &result, nil
}

// RequestEnrollmentRecovery queues a local-backup-only recovery for the same
// one agent. It is deliberately not a new update: the panel never provides an
// older release, binary, checksum, URL, script, path, or command. A node that
// cannot check in must be recovered locally by its operator.
func (FleetService) RequestEnrollmentRecovery(id int) (*FleetAgentUpdateView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet enrollment id")
	}
	now := time.Now()
	var row model.FleetAgentEnrollment
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, id).Error; err != nil {
			return err
		}
		if !row.Enabled || row.AgentID == nil || *row.AgentID == "" {
			return common.NewError("fleet agent must be enrolled and enabled before it can be recovered")
		}
		if row.UpdateRequestedAt <= 0 || row.UpdateReleaseTag == "" || row.UpdatePreviousVersion == "" {
			return common.NewError("fleet agent has no recoverable verified-update lifecycle")
		}
		switch row.UpdateStatus {
		case "restart_pending", "verified", "failed", "recovery_failed":
		default:
			return common.NewError("fleet agent update is not eligible for local recovery")
		}
		return tx.Model(&row).Updates(map[string]any{
			"update_status":                "recovery_pending",
			"update_error":                 "",
			"update_recovery_requested_at": now.UnixMilli(),
			"update_recovery_attempted_at": 0,
			"update_recovered_at":          0,
			"update_reviewed_at":           0,
		}).Error
	}); err != nil {
		return nil, err
	}
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	view := fleetAgentUpdateView(&row)
	return &view, nil
}

// ReviewEnrollmentUpdate records that a recent superadmin explicitly reviewed
// a healthy post-restart canary. Only this action opens the canary gate for the
// next selected enrollment; there is no implicit fleet-wide continuation.
func (FleetService) ReviewEnrollmentUpdate(id int) (*FleetAgentUpdateView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet enrollment id")
	}
	var row model.FleetAgentEnrollment
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	if row.UpdateStatus != "verified" && row.UpdateStatus != "recovered" {
		return nil, common.NewError("only a verified or locally recovered update can be reviewed")
	}
	if row.UpdateVerifiedAt == 0 && row.UpdateRecoveredAt == 0 {
		return nil, common.NewError("fleet agent has no healthy post-restart attestation")
	}
	if err := database.GetDB().Model(&row).Update("update_reviewed_at", time.Now().UnixMilli()).Error; err != nil {
		return nil, err
	}
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	view := fleetAgentUpdateView(&row)
	return &view, nil
}

func fleetUpdateActive(status string) bool {
	switch status {
	case "pending", "accepted", "restart_pending", "recovery_pending", "recovery_accepted", "recovery_restart_pending":
		return true
	default:
		return false
	}
}

// lockFleetEnrollmentRows acquires one stable lock order for every mutation
// that selects update targets. This prevents two concurrent operator actions
// from both passing the global canary gate before either has stored its choice.
func lockFleetEnrollmentRows(tx *gorm.DB) ([]model.FleetAgentEnrollment, error) {
	var rows []model.FleetAgentEnrollment
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Order("id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func findFleetEnrollment(rows []model.FleetAgentEnrollment, id int) *model.FleetAgentEnrollment {
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i]
		}
	}
	return nil
}

func mapFromFleetIDs(ids []int) map[int]struct{} {
	out := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out
}

// requireReviewedFleetCanary blocks selection when a different rollout has
// unfinished, failed, legacy-unverified, or unreviewed healthy evidence.
// Excluded IDs are the explicitly selected retry targets only; they never
// cause another agent to be auto-selected or updated.
func requireReviewedFleetCanary(rows []model.FleetAgentEnrollment, excluded map[int]struct{}) error {
	for _, row := range rows {
		if _, selecting := excluded[row.ID]; selecting || row.UpdateRequestedAt == 0 {
			continue
		}
		if fleetUpdateActive(row.UpdateStatus) {
			return common.NewError("another fleet update canary is still active")
		}
		switch row.UpdateStatus {
		case "verified", "recovered":
			if row.UpdateReviewedAt == 0 {
				return common.NewError("operator must review the previous healthy fleet canary before selecting another agent")
			}
		case "failed", "recovery_failed", "installed", "cancelled":
			return common.NewError("the previous fleet canary must be retried or locally recovered before selecting another agent")
		}
	}
	return nil
}

func normalizeFleetUpdateCohortIDs(raw []int) ([]int, error) {
	if len(raw) < 1 || len(raw) > 5 {
		return nil, common.NewError("select between 1 and 5 fleet enrollments for an update cohort")
	}
	return uniquePositiveIDs(raw)
}

func cohortUpdateArchitecture(selected map[int]*model.FleetAgentEnrollment, ids []int) (string, error) {
	architecture := ""
	for _, id := range ids {
		row := selected[id]
		if !row.Enabled || row.AgentID == nil || *row.AgentID == "" {
			return "", common.NewError("every selected fleet agent must be enrolled and enabled")
		}
		candidate, supported := agentOfficialUpdateArchitecture(row.Capabilities)
		if !supported {
			return "", common.NewError("every selected fleet agent must support verified official-release updates")
		}
		if architecture == "" {
			architecture = candidate
		} else if architecture != candidate {
			return "", common.NewError("a cohort must contain agents with the same pinned update architecture")
		}
	}
	return architecture, nil
}

func reviewedFleetUpdateCanary(rows []model.FleetAgentEnrollment, selected map[int]*model.FleetAgentEnrollment, architecture string) *model.FleetAgentEnrollment {
	var chosen *model.FleetAgentEnrollment
	for i := range rows {
		row := &rows[i]
		if _, isTarget := selected[row.ID]; isTarget || (row.UpdateStatus != "verified" && row.UpdateStatus != "recovered") || row.UpdateReviewedAt == 0 || (row.UpdateVerifiedAt == 0 && row.UpdateRecoveredAt == 0) || (row.UpdateCanaryEnrollmentID != 0 && row.UpdateCanaryEnrollmentID != row.ID) || row.UpdateArchitecture != architecture {
			continue
		}
		if validateFleetPinnedUpdate(row.UpdateReleaseTag, row.UpdateArchitecture, row.UpdateArchiveSHA256) != nil {
			continue
		}
		if chosen == nil || row.UpdateReviewedAt > chosen.UpdateReviewedAt || row.UpdateReviewedAt == chosen.UpdateReviewedAt && row.ID > chosen.ID {
			chosen = row
		}
	}
	return chosen
}

func existingFleetUpdateCohort(rows []model.FleetAgentEnrollment, ids []int, canary *model.FleetAgentEnrollment) (FleetUpdateCohortResult, bool) {
	if canary == nil || len(ids) == 0 {
		return FleetUpdateCohortResult{}, false
	}
	cohortID := ""
	updates := make([]FleetAgentUpdateView, 0, len(ids))
	for _, id := range ids {
		row := findFleetEnrollment(rows, id)
		if row == nil || row.UpdateCohortID == "" || row.UpdateCanaryEnrollmentID != canary.ID || row.UpdateReleaseTag != canary.UpdateReleaseTag || row.UpdateArchitecture != canary.UpdateArchitecture || row.UpdateArchiveSHA256 != canary.UpdateArchiveSHA256 {
			return FleetUpdateCohortResult{}, false
		}
		if cohortID == "" {
			cohortID = row.UpdateCohortID
		} else if cohortID != row.UpdateCohortID {
			return FleetUpdateCohortResult{}, false
		}
		updates = append(updates, fleetAgentUpdateView(row))
	}
	members := make([]int, 0, len(ids))
	for _, row := range rows {
		if row.UpdateCohortID == cohortID {
			members = append(members, row.ID)
		}
	}
	if len(members) != len(ids) {
		return FleetUpdateCohortResult{}, false
	}
	sort.Ints(members)
	for i := range ids {
		if members[i] != ids[i] {
			return FleetUpdateCohortResult{}, false
		}
	}
	return FleetUpdateCohortResult{CohortID: cohortID, CanaryEnrollmentID: canary.ID, ReleaseTag: canary.UpdateReleaseTag, Architecture: canary.UpdateArchitecture, EnrollmentIDs: append([]int(nil), ids...), Updates: updates}, true
}

func validateFleetPinnedUpdate(releaseTag, architecture, archiveSHA256 string) error {
	if !fleetOfficialReleaseTagRE.MatchString(releaseTag) || !validFleetOfficialArchitecture(architecture) || len(archiveSHA256) != sha256.Size*2 {
		return common.NewError("invalid pinned official-release update")
	}
	digest, err := hex.DecodeString(archiveSHA256)
	if err != nil || len(digest) != sha256.Size {
		return common.NewError("invalid pinned official-release update")
	}
	return nil
}

func (FleetService) RotateEnrollmentCredential(id int) (*FleetCredentialRotateResult, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet enrollment id")
	}
	credential, err := fleetRandomToken()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var row model.FleetAgentEnrollment
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	if row.AgentID == nil || *row.AgentID == "" {
		return nil, common.NewError("agent has not enrolled; create a new bootstrap enrollment instead")
	}
	updates := map[string]any{
		"credential_hash":       fleetTokenHash(credential),
		"credential_expires_at": now.Add(fleetCredentialLifetime).UnixMilli(),
		"credential_rotated_at": now.UnixMilli(),
	}
	if err := database.GetDB().Model(&row).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	return &FleetCredentialRotateResult{Enrollment: fleetEnrollmentView(&row), Credential: credential}, nil
}

func (FleetService) SetEnrollmentEnabled(id int, enabled bool) (*FleetEnrollmentView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid fleet enrollment id")
	}
	var row model.FleetAgentEnrollment
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	status := row.Status
	if !enabled {
		status = "disabled"
	} else if status == "disabled" {
		status = "pending"
	}
	updates := map[string]any{"enabled": enabled, "status": status}
	if !enabled && fleetUpdateActive(row.UpdateStatus) {
		updates["update_status"] = "cancelled"
		updates["update_error"] = "enrollment disabled before update lifecycle completed"
		updates["update_last_report_at"] = time.Now().UnixMilli()
	}
	if err := database.GetDB().Model(&row).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	view := fleetEnrollmentView(&row)
	assignments, err := fleetAssignmentsByEnrollment()
	if err == nil {
		view.Assignment = assignments[id]
	}
	return &view, err
}

// Deploy changes only explicit enrollment targets. It is intentionally not an
// implicit "all nodes following this template" action, which lets operators
// stage a canary rollout before selecting the next cohort.
func (FleetService) Deploy(templateID int, in FleetDeploymentInput) ([]FleetAssignmentView, error) {
	if templateID <= 0 || in.Revision <= 0 || len(in.EnrollmentIDs) > 500 || (in.PoolID <= 0 && len(in.EnrollmentIDs) == 0) || (in.PoolID > 0 && len(in.EnrollmentIDs) > 0) {
		return nil, common.NewError("a revision and either a fleet pool or 1-500 enrollment ids are required")
	}
	var result []FleetAssignmentView
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var revision model.FleetTemplateRevision
		if err := tx.Where("template_id = ? AND revision = ?", templateID, in.Revision).First(&revision).Error; err != nil {
			return common.NewError("fleet template revision does not exist")
		}
		ids, err := deploymentEnrollmentIDs(tx, templateID, in)
		if err != nil {
			return err
		}
		var enrollments []model.FleetAgentEnrollment
		if err := tx.Where("id IN ?", ids).Find(&enrollments).Error; err != nil {
			return err
		}
		if len(enrollments) != len(ids) {
			return common.NewError("one or more fleet enrollments do not exist")
		}
		for i := range enrollments {
			if !enrollments[i].Enabled {
				return common.NewError("disabled fleet enrollment cannot receive a rollout")
			}
		}
		for _, enrollmentID := range ids {
			var assignment model.FleetAssignment
			err := tx.Where("enrollment_id = ?", enrollmentID).First(&assignment).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				assignment = model.FleetAssignment{EnrollmentID: enrollmentID, TemplateID: templateID, DesiredRevision: in.Revision, Status: "pending"}
				if err := tx.Create(&assignment).Error; err != nil {
					return err
				}
			} else if err != nil {
				return err
			} else if err := tx.Model(&assignment).Updates(map[string]any{
				"template_id": templateID, "desired_revision": in.Revision, "status": "pending", "last_error": "", "last_attempt_at": int64(0),
			}).Error; err != nil {
				return err
			}
			result = append(result, FleetAssignmentView{TemplateID: templateID, DesiredRevision: in.Revision, AppliedRevision: assignment.AppliedRevision, Status: "pending"})
		}
		return nil
	})
	return result, err
}

func (FleetService) ListTunnels() ([]ManagedTunnelView, error) {
	var rows []model.ManagedTunnel
	if err := database.GetDB().Order("name asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ManagedTunnelView, 0, len(rows))
	for i := range rows {
		out = append(out, managedTunnelView(&rows[i]))
	}
	return out, nil
}

func (FleetService) CreateTunnel(in ManagedTunnelInput) (*ManagedTunnelView, error) {
	row, err := normalizeManagedTunnel(in, nil)
	if err != nil {
		return nil, err
	}
	if err := database.GetDB().Create(row).Error; err != nil {
		return nil, err
	}
	view := managedTunnelView(row)
	return &view, nil
}

func (FleetService) UpdateTunnel(id int, in ManagedTunnelInput) (*ManagedTunnelView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid managed tunnel id")
	}
	var current model.ManagedTunnel
	if err := database.GetDB().First(&current, id).Error; err != nil {
		return nil, err
	}
	row, err := normalizeManagedTunnel(in, &current)
	if err != nil {
		return nil, err
	}
	row.ID, row.CreatedAt = current.ID, current.CreatedAt
	if err := database.GetDB().Save(row).Error; err != nil {
		return nil, err
	}
	view := managedTunnelView(row)
	return &view, nil
}

func (FleetService) DeleteTunnel(id int) error {
	if id <= 0 {
		return common.NewError("invalid managed tunnel id")
	}
	var row model.ManagedTunnel
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return err
	}
	// Revisions are immutable, so deletion would make a historical rollout
	// impossible to reconstruct. Operators disable a referenced tunnel instead;
	// it then disappears from desired state without rewriting history.
	var revisions []model.FleetTemplateRevision
	if err := database.GetDB().Select("document").Find(&revisions).Error; err != nil {
		return err
	}
	for _, revision := range revisions {
		doc, err := decodeFleetDocument(revision.Document)
		if err != nil {
			return fmt.Errorf("inspect fleet template revision: %w", err)
		}
		for _, tunnelID := range doc.ManagedTunnelIDs {
			if tunnelID == id {
				return common.NewError("managed tunnel is referenced by an immutable fleet template revision; disable it instead")
			}
		}
	}
	return database.GetDB().Delete(&row).Error
}

// AgentEnroll atomically consumes a one-time bootstrap credential and mints a
// rotating agent credential. A lost enrollment response is intentionally not
// replayable; the operator can issue a new enrollment rather than exposing a
// retrievable credential in the database.
func (FleetService) AgentEnroll(ctx context.Context, in AgentEnrollRequest) (*AgentEnrollResponse, error) {
	_ = ctx
	if len(in.BootstrapToken) < 32 || !validAgentID(in.AgentID) {
		return nil, errFleetAgentUnauthorized
	}
	capabilities, err := normalizeAgentCapabilities(in.Capabilities)
	if err != nil {
		return nil, errFleetAgentUnauthorized
	}
	version := trimBounded(in.Version, 128)
	if version == "" {
		return nil, errFleetAgentUnauthorized
	}
	bootstrapHash := fleetTokenHash(in.BootstrapToken)
	credential, err := fleetRandomToken()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var enrollment model.FleetAgentEnrollment
	if err := database.GetDB().Where("bootstrap_token_hash = ?", bootstrapHash).First(&enrollment).Error; err != nil {
		return nil, errFleetAgentUnauthorized
	}
	if !enrollment.Enabled || enrollment.BootstrapUsedAt != 0 || enrollment.BootstrapExpiresAt <= now.UnixMilli() || (enrollment.AgentID != nil && *enrollment.AgentID != in.AgentID) || !constantHashEqual(enrollment.BootstrapTokenHash, bootstrapHash) {
		return nil, errFleetAgentUnauthorized
	}
	updates := map[string]any{
		"agent_id": in.AgentID, "bootstrap_used_at": now.UnixMilli(), "credential_hash": fleetTokenHash(credential),
		"credential_expires_at": now.Add(fleetCredentialLifetime).UnixMilli(), "credential_rotated_at": now.UnixMilli(),
		"capabilities": capabilities, "version": version, "status": "online", "last_check_in_at": now.UnixMilli(), "last_error": "",
	}
	res := database.GetDB().Model(&model.FleetAgentEnrollment{}).Where("id = ? AND bootstrap_token_hash = ? AND bootstrap_used_at = ? AND enabled = ?", enrollment.ID, bootstrapHash, 0, true).Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, errFleetAgentUnauthorized
	}
	if err := database.GetDB().First(&enrollment, enrollment.ID).Error; err != nil {
		return nil, err
	}
	desired, err := (FleetService{}).desiredStateForEnrollment(&enrollment)
	if err != nil {
		return nil, err
	}
	return &AgentEnrollResponse{Credential: credential, CredentialExpiresAt: enrollment.CredentialExpiresAt, DesiredState: desired}, nil
}

func (FleetService) AgentCheckIn(ctx context.Context, credential string, in AgentCheckInRequest) (*AgentCheckInResponse, error) {
	_ = ctx
	enrollment, err := authenticateFleetAgent(credential)
	if err != nil {
		return nil, err
	}
	if enrollment.AgentID == nil || in.AgentID != *enrollment.AgentID || !validAgentID(in.AgentID) {
		return nil, errFleetAgentUnauthorized
	}
	// A disabled enrollment is permitted to receive this terminal response so a
	// reachable outbound-only agent can stop local connectors. It receives no
	// desired state and cannot update fleet health or mutate assignments.
	if !enrollment.Enabled {
		return &AgentCheckInResponse{CredentialExpiresAt: enrollment.CredentialExpiresAt, Disabled: true}, nil
	}
	capabilities, capErr := normalizeAgentCapabilities(in.Capabilities)
	if capErr != nil {
		return nil, common.NewError("invalid agent capabilities")
	}
	if in.AppliedRevision < 0 || len(in.ApplyError) > 512 || len(in.Tunnels) > 64 {
		return nil, common.NewError("invalid agent acknowledgement")
	}
	if err := validateAgentUpdateReport(in.Update); err != nil {
		return nil, err
	}
	if err := validateAgentTunnelReports(enrollment.ID, in.AppliedRevision, in.Tunnels); err != nil {
		return nil, err
	}
	now := time.Now()
	if err := expireFleetUpdate(enrollment, now); err != nil {
		return nil, err
	}
	version := trimBounded(in.Version, 128)
	updates := map[string]any{"status": "online", "last_check_in_at": now.UnixMilli(), "capabilities": capabilities}
	if version != "" {
		updates["version"] = version
	}
	if err := database.GetDB().Model(enrollment).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := updateAssignmentAcknowledgement(enrollment.ID, in.AppliedRevision, in.ApplyError, now); err != nil {
		return nil, err
	}
	if err := updateAgentTunnelStatuses(enrollment.ID, in.AppliedRevision, in.Tunnels, now); err != nil {
		return nil, err
	}
	if err := recordAgentUpdateReport(enrollment.ID, in.Update, version, now); err != nil {
		return nil, err
	}
	if err := database.GetDB().First(enrollment, enrollment.ID).Error; err != nil {
		return nil, err
	}
	desired, err := (FleetService{}).desiredStateForEnrollment(enrollment)
	if err != nil {
		_ = database.GetDB().Model(enrollment).Updates(map[string]any{"last_error": trimBounded(err.Error(), 512)}).Error
		return nil, err
	}
	response := &AgentCheckInResponse{CredentialExpiresAt: enrollment.CredentialExpiresAt, DesiredState: desired}
	if architecture, supported := agentOfficialUpdateArchitecture(capabilities); supported && (enrollment.UpdateStatus == "pending" || enrollment.UpdateStatus == "accepted") && enrollment.UpdateRequestedAt > 0 && enrollment.UpdateDeadlineAt > now.UnixMilli() && enrollment.UpdateArchitecture == architecture {
		response.Update = &AgentUpdateInstruction{RequestedAt: enrollment.UpdateRequestedAt, Source: "official-release-v1", ReleaseTag: enrollment.UpdateReleaseTag, Architecture: enrollment.UpdateArchitecture, ArchiveSHA256: enrollment.UpdateArchiveSHA256}
	}
	if enrollment.UpdateRequestedAt > 0 && (enrollment.UpdateStatus == "recovery_pending" || enrollment.UpdateStatus == "recovery_accepted") {
		response.Recovery = &AgentRecoveryInstruction{RequestedAt: enrollment.UpdateRequestedAt, Source: "local-backup-v1"}
	}
	if time.UnixMilli(enrollment.CredentialExpiresAt).Before(now.Add(fleetCredentialRotateAhead)) {
		next, rotateErr := rotateFleetAgentCredential(enrollment)
		if rotateErr != nil {
			return nil, rotateErr
		}
		response.Credential = next
		response.CredentialExpiresAt = now.Add(fleetCredentialLifetime).UnixMilli()
	}
	return response, nil
}

func (FleetService) desiredStateForEnrollment(enrollment *model.FleetAgentEnrollment) (*AgentDesiredState, error) {
	if enrollment == nil || !enrollment.Enabled {
		return nil, nil
	}
	var assignment model.FleetAssignment
	if err := database.GetDB().Where("enrollment_id = ?", enrollment.ID).First(&assignment).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var template model.FleetTemplate
	if err := database.GetDB().First(&template, assignment.TemplateID).Error; err != nil {
		return nil, err
	}
	if !template.Enabled {
		return nil, nil
	}
	var revision model.FleetTemplateRevision
	if err := database.GetDB().Where("template_id = ? AND revision = ?", assignment.TemplateID, assignment.DesiredRevision).First(&revision).Error; err != nil {
		return nil, err
	}
	doc, err := decodeFleetDocument(revision.Document)
	if err != nil {
		return nil, err
	}
	state := &AgentDesiredState{TemplateID: assignment.TemplateID, Revision: assignment.DesiredRevision, Document: doc}
	for _, id := range doc.ManagedTunnelIDs {
		var tunnel model.ManagedTunnel
		if err := database.GetDB().First(&tunnel, id).Error; err != nil {
			return nil, fmt.Errorf("managed tunnel %d required by template is unavailable", id)
		}
		if !tunnel.Enabled {
			continue
		}
		config, err := decryptPanelSecret(managedTunnelSecretPurpose, tunnel.ProviderConfigEncrypted)
		if err != nil {
			return nil, fmt.Errorf("decrypt managed tunnel %q: %w", tunnel.Name, err)
		}
		item := AgentTunnelDelivery{ID: tunnel.ID, Name: tunnel.Name, Provider: tunnel.Provider, PublicHostname: tunnel.PublicHostname, TargetHost: tunnel.TargetHost, TargetPort: tunnel.TargetPort, Protocol: tunnel.Protocol}
		if config != "" {
			item.ProviderConfig = json.RawMessage(config)
		}
		state.Tunnels = append(state.Tunnels, item)
	}
	encoded, err := json.Marshal(state)
	if err != nil || len(encoded) > maxAgentDesiredStateBytes {
		return nil, common.NewError("fleet desired state is too large")
	}
	return state, nil
}

func deploymentEnrollmentIDs(tx *gorm.DB, templateID int, in FleetDeploymentInput) ([]int, error) {
	if in.PoolID <= 0 {
		return uniquePositiveIDs(in.EnrollmentIDs)
	}
	var pool model.FleetPool
	if err := tx.First(&pool, in.PoolID).Error; err != nil {
		return nil, err
	}
	if !pool.Enabled {
		return nil, common.NewError("fleet pool is disabled")
	}
	if pool.TemplateID != nil && *pool.TemplateID != templateID {
		return nil, common.NewError("fleet pool is bound to a different template")
	}
	var members []model.FleetPoolMember
	if err := tx.Where("pool_id = ?", pool.ID).Order("enrollment_id asc").Find(&members).Error; err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(members))
	for _, member := range members {
		ids = append(ids, member.EnrollmentID)
	}
	if len(ids) == 0 {
		return nil, common.NewError("fleet pool has no enrollments")
	}
	return uniquePositiveIDs(ids)
}

func normalizeFleetPoolInput(in FleetPoolInput) (string, string, *int, []int, error) {
	name, err := normalizeFleetName(in.Name, "fleet pool")
	if err != nil {
		return "", "", nil, nil, err
	}
	members, err := uniquePositiveIDs(in.EnrollmentIDs)
	if err != nil {
		return "", "", nil, nil, err
	}
	if len(members) > 500 {
		return "", "", nil, nil, common.NewError("fleet pool can contain at most 500 enrollments")
	}
	if in.TemplateID != nil {
		if *in.TemplateID <= 0 {
			return "", "", nil, nil, common.NewError("invalid fleet pool template id")
		}
		var count int64
		if err := database.GetDB().Model(&model.FleetTemplate{}).Where("id = ?", *in.TemplateID).Count(&count).Error; err != nil {
			return "", "", nil, nil, err
		}
		if count != 1 {
			return "", "", nil, nil, common.NewError("fleet pool template does not exist")
		}
	}
	if err := validateFleetEnrollmentIDs(database.GetDB(), members); err != nil {
		return "", "", nil, nil, err
	}
	return name, trimBounded(in.Description, 512), in.TemplateID, members, nil
}

func replaceFleetPoolMembers(tx *gorm.DB, poolID int, enrollmentIDs []int) error {
	if err := validateFleetEnrollmentIDs(tx, enrollmentIDs); err != nil {
		return err
	}
	if err := tx.Where("pool_id = ?", poolID).Delete(&model.FleetPoolMember{}).Error; err != nil {
		return err
	}
	for _, enrollmentID := range enrollmentIDs {
		if err := tx.Create(&model.FleetPoolMember{PoolID: poolID, EnrollmentID: enrollmentID}).Error; err != nil {
			return err
		}
	}
	return nil
}

func validateFleetEnrollmentIDs(db *gorm.DB, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	var count int64
	if err := db.Model(&model.FleetAgentEnrollment{}).Where("id IN ?", ids).Count(&count).Error; err != nil {
		return err
	}
	if int(count) != len(ids) {
		return common.NewError("one or more fleet enrollments do not exist")
	}
	return nil
}

func fleetPoolMembers() (map[int][]int, error) {
	var rows []model.FleetPoolMember
	if err := database.GetDB().Order("pool_id asc, enrollment_id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int][]int)
	for _, row := range rows {
		out[row.PoolID] = append(out[row.PoolID], row.EnrollmentID)
	}
	return out, nil
}

func fleetPoolView(row *model.FleetPool, members []int) FleetPoolView {
	return FleetPoolView{ID: row.ID, Name: row.Name, Description: row.Description, TemplateID: row.TemplateID, Enabled: row.Enabled, EnrollmentIDs: members, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
}

func normalizeFleetTemplateInput(in FleetTemplateInput) (string, string, FleetTemplateDocument, string, string, error) {
	name, err := normalizeFleetName(in.Name, "fleet template")
	if err != nil {
		return "", "", FleetTemplateDocument{}, "", "", err
	}
	doc, canonical, digest, err := normalizeFleetDocument(in.Document)
	if err != nil {
		return "", "", FleetTemplateDocument{}, "", "", err
	}
	if err := validateManagedTunnelReferences(doc.ManagedTunnelIDs); err != nil {
		return "", "", FleetTemplateDocument{}, "", "", err
	}
	return name, trimBounded(in.Description, 512), doc, canonical, digest, nil
}

func normalizeFleetDocument(raw json.RawMessage) (FleetTemplateDocument, string, string, error) {
	if len(raw) == 0 || len(raw) > 64*1024 {
		return FleetTemplateDocument{}, "", "", common.NewError("fleet template document must be 1-65536 bytes")
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	var doc FleetTemplateDocument
	if err := decoder.Decode(&doc); err != nil {
		return FleetTemplateDocument{}, "", "", common.NewError("invalid fleet template document")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return FleetTemplateDocument{}, "", "", common.NewError("invalid fleet template document")
	}
	if doc.SchemaVersion != fleetTemplateSchemaVersion {
		return FleetTemplateDocument{}, "", "", common.NewError("unsupported fleet template schemaVersion")
	}
	if len(doc.Labels) > 32 || len(doc.ManagedTunnelIDs) > 64 || len(doc.Node.InboundTags) > 512 {
		return FleetTemplateDocument{}, "", "", common.NewError("fleet template contains too many entries")
	}
	for key, value := range doc.Labels {
		if !fleetIdentifierRE.MatchString(key) || trimBounded(value, 128) != value || value == "" {
			return FleetTemplateDocument{}, "", "", common.NewError("invalid fleet template label")
		}
	}
	if doc.Node.InboundSyncMode != "all" && doc.Node.InboundSyncMode != "selected" {
		return FleetTemplateDocument{}, "", "", common.NewError("node.inboundSyncMode must be all or selected")
	}
	if doc.Node.InboundSyncMode == "all" && len(doc.Node.InboundTags) > 0 {
		return FleetTemplateDocument{}, "", "", common.NewError("node.inboundTags requires selected sync mode")
	}
	tags := make(map[string]struct{}, len(doc.Node.InboundTags))
	normalizedTags := make([]string, 0, len(doc.Node.InboundTags))
	for _, rawTag := range doc.Node.InboundTags {
		tag := strings.TrimSpace(rawTag)
		if tag == "" || len(tag) > 128 {
			return FleetTemplateDocument{}, "", "", common.NewError("invalid node inbound tag")
		}
		if _, duplicate := tags[tag]; duplicate {
			return FleetTemplateDocument{}, "", "", common.NewError("duplicate node inbound tag")
		}
		tags[tag] = struct{}{}
		normalizedTags = append(normalizedTags, tag)
	}
	if doc.Node.InboundSyncMode == "selected" && len(tags) == 0 {
		return FleetTemplateDocument{}, "", "", common.NewError("selected sync mode requires inbound tags")
	}
	ids, err := uniquePositiveIDs(doc.ManagedTunnelIDs)
	if err != nil {
		return FleetTemplateDocument{}, "", "", err
	}
	doc.ManagedTunnelIDs = ids
	doc.Node.InboundTags = normalizedTags
	sort.Strings(doc.Node.InboundTags)
	canonical, err := json.Marshal(doc)
	if err != nil {
		return FleetTemplateDocument{}, "", "", err
	}
	sum := sha256.Sum256(canonical)
	return doc, string(canonical), hex.EncodeToString(sum[:]), nil
}

func decodeFleetDocument(raw string) (FleetTemplateDocument, error) {
	doc, _, _, err := normalizeFleetDocument(json.RawMessage(raw))
	return doc, err
}

func validateManagedTunnelReferences(ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	var count int64
	if err := database.GetDB().Model(&model.ManagedTunnel{}).Where("id IN ?", ids).Count(&count).Error; err != nil {
		return err
	}
	if int(count) != len(ids) {
		return common.NewError("one or more managed tunnel ids do not exist")
	}
	return nil
}

func normalizeManagedTunnel(in ManagedTunnelInput, current *model.ManagedTunnel) (*model.ManagedTunnel, error) {
	name, err := normalizeFleetName(in.Name, "managed tunnel")
	if err != nil {
		return nil, err
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if !fleetIdentifierRE.MatchString(provider) {
		return nil, common.NewError("invalid managed tunnel provider")
	}
	hostname := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.PublicHostname), "."))
	if !validPublicHostname(hostname) {
		return nil, common.NewError("invalid managed tunnel public hostname")
	}
	target := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.TargetHost), "."))
	if !validManagedTunnelTarget(target) {
		return nil, common.NewError("managed tunnel target must be localhost or a private IP")
	}
	if in.TargetPort < 1 || in.TargetPort > 65535 {
		return nil, common.NewError("managed tunnel target port must be 1-65535")
	}
	protocol := strings.ToLower(strings.TrimSpace(in.Protocol))
	if protocol != "http" && protocol != "https" && protocol != "tcp" && protocol != "udp" {
		return nil, common.NewError("managed tunnel protocol must be http, https, tcp, or udp")
	}
	row := &model.ManagedTunnel{Name: name, Provider: provider, PublicHostname: hostname, TargetHost: target, TargetPort: in.TargetPort, Protocol: protocol, Enabled: in.Enabled}
	if current != nil {
		row.ProviderConfigEncrypted = current.ProviderConfigEncrypted
	}
	if in.ProviderConfig != nil {
		config, err := normalizeProviderConfig(in.ProviderConfig)
		if err != nil {
			return nil, err
		}
		ciphertext, err := encryptPanelSecret(managedTunnelSecretPurpose, config)
		if err != nil {
			return nil, err
		}
		row.ProviderConfigEncrypted = ciphertext
	}
	return row, nil
}

func normalizeProviderConfig(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	if len(raw) > 16*1024 || !json.Valid(raw) {
		return "", common.NewError("managed tunnel providerConfig must be valid JSON up to 16384 bytes")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return "", common.NewError("managed tunnel providerConfig must be a JSON object")
	}
	canonical, err := json.Marshal(object)
	if err != nil {
		return "", err
	}
	return string(canonical), nil
}

func validPublicHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 || net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r == '-' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
				return false
			}
		}
	}
	return true
}

func validManagedTunnelTarget(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate())
}

func updateAgentTunnelStatuses(enrollmentID, appliedRevision int, reports []AgentTunnelReport, observed time.Time) error {
	if len(reports) == 0 {
		return nil
	}
	if err := validateAgentTunnelReports(enrollmentID, appliedRevision, reports); err != nil {
		return err
	}
	for _, report := range reports {
		row := model.FleetAgentTunnelStatus{
			EnrollmentID: enrollmentID,
			TunnelID:     report.TunnelID,
			Provider:     report.Provider,
			Status:       report.Status,
			PID:          report.PID,
			LastError:    trimBounded(report.LastError, 512),
			ObservedAt:   observed.UnixMilli(),
		}
		if err := database.GetDB().Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "enrollment_id"}, {Name: "tunnel_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"provider", "status", "pid", "last_error", "observed_at", "updated_at"}),
		}).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func validateAgentTunnelReports(enrollmentID, appliedRevision int, reports []AgentTunnelReport) error {
	if len(reports) == 0 {
		return nil
	}
	allowed, err := reportableTunnelProvidersForEnrollment(enrollmentID, appliedRevision)
	if err != nil {
		return err
	}
	seen := make(map[int]struct{}, len(reports))
	for _, report := range reports {
		_, exists := allowed[report.TunnelID]
		if !exists || !fleetIdentifierRE.MatchString(report.Provider) || report.PID < 0 || report.PID > 10_000_000 || len(report.LastError) > 512 {
			return common.NewError("invalid managed tunnel report")
		}
		if _, duplicate := seen[report.TunnelID]; duplicate {
			return common.NewError("duplicate managed tunnel report")
		}
		seen[report.TunnelID] = struct{}{}
		switch report.Status {
		case "starting", "running", "stopping", "stopped", "error", "unsupported":
		default:
			return common.NewError("invalid managed tunnel status")
		}
	}
	return nil
}

// reportableTunnelProvidersForEnrollment accepts bounded status for the
// assignment's desired revision and its last applied revision. During a
// rollout an agent can have a partially reconciled desired contract while it
// still reports the prior revision, so both tunnel sets are valid evidence.
// Reports for any other historical revision are rejected.
func reportableTunnelProvidersForEnrollment(enrollmentID, appliedRevision int) (map[int]string, error) {
	var assignment model.FleetAssignment
	if err := database.GetDB().Where("enrollment_id = ?", enrollmentID).First(&assignment).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return map[int]string{}, nil
	} else if err != nil {
		return nil, err
	}
	if appliedRevision != 0 && appliedRevision != assignment.DesiredRevision && appliedRevision != assignment.AppliedRevision {
		return map[int]string{}, nil
	}
	revisions := map[int]struct{}{assignment.DesiredRevision: struct{}{}}
	if assignment.AppliedRevision > 0 {
		revisions[assignment.AppliedRevision] = struct{}{}
	}
	out := make(map[int]string)
	for revisionNumber := range revisions {
		var revision model.FleetTemplateRevision
		if err := database.GetDB().Where("template_id = ? AND revision = ?", assignment.TemplateID, revisionNumber).First(&revision).Error; err != nil {
			return nil, err
		}
		doc, err := decodeFleetDocument(revision.Document)
		if err != nil {
			return nil, err
		}
		for _, id := range doc.ManagedTunnelIDs {
			var tunnel model.ManagedTunnel
			if err := database.GetDB().First(&tunnel, id).Error; err != nil {
				return nil, err
			}
			// A disabled/changed tunnel can still be reported by an agent that has
			// not received its withdrawal. The operator view filters it below.
			out[id] = tunnel.Provider
		}
	}
	return out, nil
}

// fleetTunnelStatusesByEnrollment returns current desired tunnel telemetry.
// Historical rows are intentionally retained for diagnostics, but a status for
// a removed, disabled, or superseded contract is not shown as current health.
func fleetTunnelStatusesByEnrollment() (map[int][]FleetAgentTunnelStatusView, error) {
	visible, err := visibleTunnelProvidersByEnrollment()
	if err != nil {
		return nil, err
	}
	var rows []model.FleetAgentTunnelStatus
	if err := database.GetDB().Order("enrollment_id asc, tunnel_id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int][]FleetAgentTunnelStatusView)
	for _, row := range rows {
		if provider := visible[row.EnrollmentID][row.TunnelID]; provider == "" || provider != row.Provider {
			continue
		}
		out[row.EnrollmentID] = append(out[row.EnrollmentID], FleetAgentTunnelStatusView{
			TunnelID: row.TunnelID, Provider: row.Provider, Status: row.Status, PID: row.PID,
			LastError: row.LastError, ObservedAt: row.ObservedAt, UpdatedAt: row.UpdatedAt,
		})
	}
	return out, nil
}

func visibleTunnelProvidersByEnrollment() (map[int]map[int]string, error) {
	var assignments []model.FleetAssignment
	if err := database.GetDB().Find(&assignments).Error; err != nil {
		return nil, err
	}
	out := make(map[int]map[int]string, len(assignments))
	for _, assignment := range assignments {
		var template model.FleetTemplate
		if err := database.GetDB().First(&template, assignment.TemplateID).Error; err != nil {
			return nil, err
		}
		if !template.Enabled {
			continue
		}
		var revision model.FleetTemplateRevision
		if err := database.GetDB().Where("template_id = ? AND revision = ?", assignment.TemplateID, assignment.DesiredRevision).First(&revision).Error; err != nil {
			return nil, err
		}
		doc, err := decodeFleetDocument(revision.Document)
		if err != nil {
			return nil, err
		}
		for _, id := range doc.ManagedTunnelIDs {
			var tunnel model.ManagedTunnel
			if err := database.GetDB().First(&tunnel, id).Error; err != nil {
				return nil, err
			}
			if !tunnel.Enabled {
				continue
			}
			if out[assignment.EnrollmentID] == nil {
				out[assignment.EnrollmentID] = make(map[int]string)
			}
			out[assignment.EnrollmentID][id] = tunnel.Provider
		}
	}
	return out, nil
}

func fleetAssignmentsByEnrollment() (map[int]*FleetAssignmentView, error) {
	var rows []model.FleetAssignment
	if err := database.GetDB().Order("enrollment_id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	templateNames := make(map[int]string)
	var templates []model.FleetTemplate
	if err := database.GetDB().Find(&templates).Error; err != nil {
		return nil, err
	}
	for i := range templates {
		templateNames[templates[i].ID] = templates[i].Name
	}
	out := make(map[int]*FleetAssignmentView, len(rows))
	for i := range rows {
		out[rows[i].EnrollmentID] = &FleetAssignmentView{TemplateID: rows[i].TemplateID, TemplateName: templateNames[rows[i].TemplateID], DesiredRevision: rows[i].DesiredRevision, AppliedRevision: rows[i].AppliedRevision, Status: rows[i].Status, LastError: rows[i].LastError, LastAttemptAt: rows[i].LastAttemptAt, AppliedAt: rows[i].AppliedAt}
	}
	return out, nil
}

func updateAssignmentAcknowledgement(enrollmentID, appliedRevision int, applyError string, now time.Time) error {
	var assignment model.FleetAssignment
	if err := database.GetDB().Where("enrollment_id = ?", enrollmentID).First(&assignment).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	updates := map[string]any{"last_attempt_at": now.UnixMilli()}
	if applyError != "" {
		updates["status"] = "failed"
		updates["last_error"] = trimBounded(applyError, 512)
	} else if appliedRevision == assignment.DesiredRevision {
		updates["status"] = "applied"
		updates["applied_revision"] = appliedRevision
		updates["applied_at"] = now.UnixMilli()
		updates["last_error"] = ""
	} else {
		updates["status"] = "pending"
	}
	return database.GetDB().Model(&assignment).Updates(updates).Error
}

func authenticateFleetAgent(credential string) (*model.FleetAgentEnrollment, error) {
	if len(credential) < 32 {
		return nil, errFleetAgentUnauthorized
	}
	hash := fleetTokenHash(credential)
	var enrollment model.FleetAgentEnrollment
	if err := database.GetDB().Where("credential_hash = ?", hash).First(&enrollment).Error; err != nil {
		return nil, errFleetAgentUnauthorized
	}
	if enrollment.CredentialExpiresAt <= time.Now().UnixMilli() || !constantHashEqual(enrollment.CredentialHash, hash) {
		return nil, errFleetAgentUnauthorized
	}
	return &enrollment, nil
}

func rotateFleetAgentCredential(enrollment *model.FleetAgentEnrollment) (string, error) {
	if enrollment == nil {
		return "", errFleetAgentUnauthorized
	}
	next, err := fleetRandomToken()
	if err != nil {
		return "", err
	}
	now := time.Now()
	updates := map[string]any{"credential_hash": fleetTokenHash(next), "credential_expires_at": now.Add(fleetCredentialLifetime).UnixMilli(), "credential_rotated_at": now.UnixMilli()}
	if err := database.GetDB().Model(enrollment).Updates(updates).Error; err != nil {
		return "", err
	}
	return next, nil
}

func fleetTemplateView(row *model.FleetTemplate) FleetTemplateView {
	return FleetTemplateView{ID: row.ID, Name: row.Name, Description: row.Description, CurrentRevision: row.CurrentRevision, Enabled: row.Enabled, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
}

func fleetEnrollmentView(row *model.FleetAgentEnrollment) FleetEnrollmentView {
	var capabilities any
	if row.Capabilities != "" {
		_ = json.Unmarshal([]byte(row.Capabilities), &capabilities)
	}
	agentID := ""
	if row.AgentID != nil {
		agentID = *row.AgentID
	}
	var update *FleetAgentUpdateView
	if row.UpdateRequestedAt != 0 {
		value := fleetAgentUpdateView(row)
		update = &value
	}
	return FleetEnrollmentView{ID: row.ID, Name: row.Name, NodeID: row.NodeID, AgentID: agentID, BootstrapExpiresAt: row.BootstrapExpiresAt, BootstrapUsedAt: row.BootstrapUsedAt, CredentialExpiresAt: row.CredentialExpiresAt, CredentialRotatedAt: row.CredentialRotatedAt, HasCredential: row.CredentialHash != "", Enabled: row.Enabled, Capabilities: capabilities, Version: row.Version, Status: row.Status, LastCheckInAt: row.LastCheckInAt, LastError: row.LastError, Update: update, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
}

func fleetAgentUpdateView(row *model.FleetAgentEnrollment) FleetAgentUpdateView {
	return FleetAgentUpdateView{
		RequestedAt: row.UpdateRequestedAt, DeadlineAt: row.UpdateDeadlineAt, Status: row.UpdateStatus,
		ReleaseTag: row.UpdateReleaseTag, PreviousVersion: row.UpdatePreviousVersion,
		Architecture: row.UpdateArchitecture, ArchiveSHA256: row.UpdateArchiveSHA256,
		Error: row.UpdateError, AttemptedAt: row.UpdateAttemptedAt, AppliedAt: row.UpdateAppliedAt,
		LastReportAt: row.UpdateLastReportAt, VerifiedAt: row.UpdateVerifiedAt, ReviewedAt: row.UpdateReviewedAt,
		RecoveryRequestedAt: row.UpdateRecoveryRequestedAt, RecoveryAttemptedAt: row.UpdateRecoveryAttemptedAt,
		RecoveredAt: row.UpdateRecoveredAt, CohortID: row.UpdateCohortID, CanaryEnrollmentID: row.UpdateCanaryEnrollmentID,
	}
}

func managedTunnelView(row *model.ManagedTunnel) ManagedTunnelView {
	return ManagedTunnelView{ID: row.ID, Name: row.Name, Provider: row.Provider, PublicHostname: row.PublicHostname, TargetHost: row.TargetHost, TargetPort: row.TargetPort, Protocol: row.Protocol, HasProviderConfig: row.ProviderConfigEncrypted != "", Enabled: row.Enabled, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
}

func normalizeFleetInstallerPanelURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", common.NewError("installer panelUrl must be an HTTPS URL without credentials, query, or fragment")
	}
	parsed.Path = strings.TrimSuffix(path.Clean("/"+parsed.Path), "/")
	if parsed.Path == "." {
		parsed.Path = ""
	}
	normalized := strings.TrimSuffix(parsed.String(), "/")
	if !fleetInstallerPanelURLRE.MatchString(normalized) {
		return "", common.NewError("installer panelUrl contains unsupported characters")
	}
	return normalized, nil
}

func normalizeFleetInstallerCertPin(raw string) (string, error) {
	pin := strings.TrimSpace(strings.ReplaceAll(raw, ":", ""))
	if pin == "" {
		return "", nil
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		decoded, err := encoding.DecodeString(pin)
		if err == nil && len(decoded) == sha256.Size {
			return pin, nil
		}
	}
	return "", common.NewError("installer certSha256 must be a base64 SHA-256 certificate pin")
}

func shellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\\"'\\\"'") + "'"
}

// renderFleetEnrollmentInstaller intentionally renders a complete script
// instead of exposing a node-facing panel endpoint. This keeps the panel out
// of the transport path: an operator reviews and runs it locally, the
// bootstrap token stays in a one-time POST body, and the installer downloads
// only a checksum-verified official PHOENIX release.
func renderFleetEnrollmentInstaller(panelURL, certPin, bootstrap string) string {
	certArg := ""
	unitCertArg := ""
	if certPin != "" {
		certArg = " --cert-sha256 " + shellSingleQuote(certPin)
		unitCertArg = " --cert-sha256 " + certPin
	}
	return fmt.Sprintf(`#!/bin/sh
# Generated by PHOENIX for a single Fleet enrollment. Review before running.
# This script expires in 15 minutes and can only enroll once.
set -eu
umask 077

if [ "$(id -u)" -ne 0 ]; then
  echo "Run this Fleet installer as root." >&2
  exit 1
fi
for command in curl tar sha256sum install systemctl uname mktemp grep sed awk; do
  command -v "$command" >/dev/null 2>&1 || { echo "Missing required command: $command" >&2; exit 1; }
done
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  armv7*|armv7|arm) arch=armv7 ;;
  armv6*|armv6) arch=armv6 ;;
  armv5*|armv5) arch=armv5 ;;
  i?86|x86) arch=386 ;;
  s390x) arch=s390x ;;
  *) echo "Unsupported CPU architecture: $(uname -m)" >&2; exit 1 ;;
esac

repo=Dark-Sky07/PHOENIX
release_json="$(curl --fail --silent --show-error --location --retry 3 https://api.github.com/repos/$repo/releases/latest)"
tag="$(printf '%%s\n' "$release_json" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
printf '%%s\n' "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+-phoenix$' || { echo "Official PHOENIX release tag was invalid." >&2; exit 1; }
archive="x-ui-linux-$arch.tar.gz"
tmp="$(mktemp -d /tmp/phoenix-fleet-install.XXXXXX)"
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
curl --fail --silent --show-error --location --retry 3 -o "$tmp/$archive" "https://github.com/$repo/releases/download/$tag/$archive"
curl --fail --silent --show-error --location --retry 3 -o "$tmp/$archive.sha256" "https://github.com/$repo/releases/download/$tag/$archive.sha256"
(
  cd "$tmp"
  expected="$(awk -v name="$archive" '$2 == name { print; found=1 } END { exit !found }' "$archive.sha256")" || exit 1
  printf '%%s\n' "$expected" | sha256sum --check --status
) || { echo "Official PHOENIX archive checksum verification failed." >&2; exit 1; }
mkdir -p "$tmp/unpack"
# Extract only the expected binary member; do not unpack ancillary archive paths.
tar -xzf "$tmp/$archive" -C "$tmp/unpack" x-ui/x-ui
test -f "$tmp/unpack/x-ui/x-ui" || { echo "Official PHOENIX archive has an unexpected layout." >&2; exit 1; }
install -d -m 0700 /etc/x-ui /etc/x-ui/managed-tunnels
install -m 0755 "$tmp/unpack/x-ui/x-ui" /usr/local/bin/x-ui

# Enroll once before writing a long-lived service. The token is never put in
# the unit file or the persistent state, and expires after this one enrollment.
/usr/local/bin/x-ui agent --once --panel %s --bootstrap-token %s --state /etc/x-ui/phoenix-agent.json --tunnel-dir /etc/x-ui/managed-tunnels --update-arch "$arch"%s

# $arch was selected by the fixed uname case above, not supplied by the panel.
cat >/etc/systemd/system/phoenix-fleet-agent.service <<UNIT
[Unit]
Description=PHOENIX Fleet Node Agent
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/x-ui agent --panel %s --state /etc/x-ui/phoenix-agent.json --tunnel-dir /etc/x-ui/managed-tunnels --update-arch $arch%s
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
# /usr/local/bin is needed for the updater's atomic rename. Its backup path
# is fixed below /etc/x-ui; the agent accepts no panel-selected target or path.
ReadWritePaths=/etc/x-ui /usr/local/bin

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now phoenix-fleet-agent
printf 'Fleet Agent enrolled from official PHOENIX release %%s and started.\n' "$tag"
`, shellSingleQuote(panelURL), shellSingleQuote(bootstrap), certArg, panelURL, unitCertArg)
}

func normalizeAgentCapabilities(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", nil
	}
	if len(raw) > 8192 || !json.Valid(raw) {
		return "", errors.New("invalid capabilities")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil || len(object) > 64 {
		return "", errors.New("invalid capabilities")
	}
	for key, value := range object {
		if len(key) == 0 || len(key) > 64 || len(value) > 1024 {
			return "", errors.New("invalid capabilities")
		}
	}
	canonical, err := json.Marshal(object)
	if err != nil {
		return "", err
	}
	return string(canonical), nil
}

// newFleetOfficialReleaseHTTPClient fetches fixed GitHub metadata and signed
// asset redirects without inheriting ambient HTTP_PROXY/HTTPS_PROXY. The
// release archive digest is security-sensitive, so an unreviewed service
// environment must not redirect this trust decision through another endpoint.
func newFleetOfficialReleaseHTTPClient(timeout time.Duration) *http.Client {
	transport := &http.Transport{}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}
	transport.Proxy = nil
	transport.DialContext = netsafe.SSRFGuardedDialContext
	transport.MaxResponseHeaderBytes = 64 << 10
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many official release redirects")
			}
			if request.URL.Scheme != "https" || request.URL.Hostname() == "" || request.URL.User != nil {
				return errors.New("unsafe official release redirect")
			}
			return nil
		},
	}
}

// resolveFleetOfficialUpdate creates a pinned, per-architecture update plan.
// It reads only the official latest-release metadata and fixed GitHub release
// asset paths; an operator cannot supply a release URL or digest.
func resolveFleetOfficialUpdate(ctx context.Context, architecture string) (fleetOfficialUpdate, error) {
	if !validFleetOfficialArchitecture(architecture) {
		return fleetOfficialUpdate{}, common.NewError("unsupported fleet agent architecture")
	}
	client := newFleetOfficialReleaseHTTPClient(20 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/Dark-Sky07/PHOENIX/releases/latest", nil)
	if err != nil {
		return fleetOfficialUpdate{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fleetOfficialUpdate{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fleetOfficialUpdate{}, fmt.Errorf("official release lookup returned %s", resp.Status)
	}
	var release struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxOfficialReleaseResponse)).Decode(&release); err != nil {
		return fleetOfficialUpdate{}, err
	}
	if !fleetOfficialReleaseTagRE.MatchString(release.TagName) {
		return fleetOfficialUpdate{}, common.NewError("official release tag is invalid")
	}
	archive := "x-ui-linux-" + architecture + ".tar.gz"
	sidecarURL := "https://github.com/Dark-Sky07/PHOENIX/releases/download/" + release.TagName + "/" + archive + ".sha256"
	sidecarRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, sidecarURL, nil)
	if err != nil {
		return fleetOfficialUpdate{}, err
	}
	sidecarResponse, err := client.Do(sidecarRequest)
	if err != nil {
		return fleetOfficialUpdate{}, err
	}
	defer sidecarResponse.Body.Close()
	if sidecarResponse.StatusCode != http.StatusOK {
		return fleetOfficialUpdate{}, fmt.Errorf("official release checksum returned %s", sidecarResponse.Status)
	}
	sidecar, err := io.ReadAll(io.LimitReader(sidecarResponse.Body, maxOfficialChecksumSidecar+1))
	if err != nil {
		return fleetOfficialUpdate{}, err
	}
	if len(sidecar) > maxOfficialChecksumSidecar {
		return fleetOfficialUpdate{}, common.NewError("official release checksum is too large")
	}
	digest, err := fleetArchiveChecksum(sidecar, archive)
	if err != nil {
		return fleetOfficialUpdate{}, err
	}
	return fleetOfficialUpdate{ReleaseTag: release.TagName, Architecture: architecture, ArchiveSHA256: digest}, nil
}

func fleetArchiveChecksum(sidecar []byte, archive string) (string, error) {
	for _, line := range strings.Split(string(sidecar), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != archive || len(fields[0]) != sha256.Size*2 {
			continue
		}
		decoded, err := hex.DecodeString(fields[0])
		if err == nil && len(decoded) == sha256.Size {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", common.NewError("official release checksum sidecar is invalid")
}

func validFleetOfficialArchitecture(architecture string) bool {
	switch architecture {
	case "amd64", "arm64", "armv7", "armv6", "armv5", "386", "s390x":
		return true
	default:
		return false
	}
}

func validateAgentUpdateReport(report *AgentUpdateReport) error {
	if report == nil {
		return nil
	}
	if report.RequestedAt <= 0 || len(report.Error) > 512 {
		return common.NewError("invalid agent update report")
	}
	switch report.Status {
	case "accepted", "restart_pending", "confirmed", "installed", "recovery_accepted", "recovery_restart_pending", "recovered":
		if report.Error != "" {
			return common.NewError("invalid agent update report")
		}
	case "failed", "recovery_failed":
		if strings.TrimSpace(report.Error) == "" {
			return common.NewError("invalid agent update report")
		}
	default:
		return common.NewError("invalid agent update report")
	}
	return nil
}

func expireFleetUpdate(enrollment *model.FleetAgentEnrollment, now time.Time) error {
	if enrollment == nil || !fleetRegularUpdateActive(enrollment.UpdateStatus) || enrollment.UpdateDeadlineAt <= 0 || now.UnixMilli() < enrollment.UpdateDeadlineAt {
		return nil
	}
	return database.GetDB().Model(enrollment).Updates(map[string]any{
		"update_status": "failed",
		"update_error":  "official update post-restart attestation timed out",
	}).Error
}

func fleetRegularUpdateActive(status string) bool {
	switch status {
	case "pending", "accepted", "restart_pending":
		return true
	default:
		return false
	}
}

// recordAgentUpdateReport accepts only monotonic lifecycle reports for the
// currently pinned update. A pre-restart replacement is evidence only;
// "verified" is set only after the restarted process checks in with the exact
// pinned release version. All diagnostics are bounded before storage.
func recordAgentUpdateReport(enrollmentID int, report *AgentUpdateReport, agentVersion string, now time.Time) error {
	if report == nil {
		return nil
	}
	var row model.FleetAgentEnrollment
	if err := database.GetDB().First(&row, enrollmentID).Error; err != nil {
		return err
	}
	// Agents retain their most recent bounded lifecycle marker across restart.
	// A newer explicit request supersedes it, so stale reports are diagnostic
	// only and cannot mutate the new request.
	if row.UpdateRequestedAt != report.RequestedAt || row.UpdateRequestedAt == 0 {
		return nil
	}
	if err := expireFleetUpdate(&row, now); err != nil {
		return err
	}
	if fleetRegularUpdateActive(row.UpdateStatus) && row.UpdateDeadlineAt > 0 && now.UnixMilli() >= row.UpdateDeadlineAt {
		return nil
	}

	updates := map[string]any{"update_last_report_at": now.UnixMilli()}
	switch report.Status {
	case "accepted":
		if row.UpdateStatus != "pending" && row.UpdateStatus != "accepted" {
			return common.NewError("agent update request is no longer active")
		}
		updates["update_status"] = "accepted"
		updates["update_error"] = ""
		if row.UpdateAttemptedAt == 0 {
			updates["update_attempted_at"] = now.UnixMilli()
		}
	case "restart_pending":
		if row.UpdateStatus != "pending" && row.UpdateStatus != "accepted" && row.UpdateStatus != "restart_pending" {
			return common.NewError("agent update request is no longer active")
		}
		updates["update_status"] = "restart_pending"
		updates["update_error"] = ""
		if row.UpdateAttemptedAt == 0 {
			updates["update_attempted_at"] = now.UnixMilli()
		}
		updates["update_applied_at"] = now.UnixMilli()
	case "confirmed":
		// A durable local restart marker can survive a panel outage between the
		// pre-restart report and systemd restart, so a valid attestation may
		// safely advance pending/accepted directly to verified.
		if row.UpdateStatus != "pending" && row.UpdateStatus != "accepted" && row.UpdateStatus != "restart_pending" && row.UpdateStatus != "verified" {
			return common.NewError("agent update request is not awaiting post-restart confirmation")
		}
		if !fleetAgentReportsRelease(agentVersion, row.UpdateReleaseTag) {
			updates["update_status"] = "failed"
			updates["update_error"] = "post-restart agent version does not match the pinned official release"
			break
		}
		updates["update_status"] = "verified"
		updates["update_error"] = ""
		updates["update_verified_at"] = now.UnixMilli()
	case "failed":
		if !fleetRegularUpdateActive(row.UpdateStatus) && row.UpdateStatus != "failed" {
			return common.NewError("agent update request is no longer active")
		}
		updates["update_status"] = "failed"
		updates["update_error"] = trimBounded(report.Error, 512)
		if row.UpdateAttemptedAt == 0 {
			updates["update_attempted_at"] = now.UnixMilli()
		}
	case "installed":
		// Compatibility evidence from agents released before restart-aware
		// attestation. It is intentionally not treated as a verified update.
		if !fleetRegularUpdateActive(row.UpdateStatus) && row.UpdateStatus != "installed" {
			return common.NewError("agent update request is no longer active")
		}
		updates["update_status"] = "installed"
		updates["update_error"] = "legacy pre-restart acknowledgement; requeue to obtain post-restart verification"
		if row.UpdateAttemptedAt == 0 {
			updates["update_attempted_at"] = now.UnixMilli()
		}
		updates["update_applied_at"] = now.UnixMilli()
	case "recovery_accepted":
		if row.UpdateStatus != "recovery_pending" && row.UpdateStatus != "recovery_accepted" {
			return common.NewError("agent recovery request is no longer active")
		}
		updates["update_status"] = "recovery_accepted"
		updates["update_error"] = ""
		if row.UpdateRecoveryAttemptedAt == 0 {
			updates["update_recovery_attempted_at"] = now.UnixMilli()
		}
	case "recovery_restart_pending":
		if row.UpdateStatus != "recovery_pending" && row.UpdateStatus != "recovery_accepted" && row.UpdateStatus != "recovery_restart_pending" {
			return common.NewError("agent recovery request is no longer active")
		}
		updates["update_status"] = "recovery_restart_pending"
		updates["update_error"] = ""
		if row.UpdateRecoveryAttemptedAt == 0 {
			updates["update_recovery_attempted_at"] = now.UnixMilli()
		}
	case "recovered":
		// As with updates, recovery can restart successfully after a temporary
		// control-plane outage prevented the final pre-restart report.
		if row.UpdateStatus != "recovery_pending" && row.UpdateStatus != "recovery_accepted" && row.UpdateStatus != "recovery_restart_pending" && row.UpdateStatus != "recovered" {
			return common.NewError("agent recovery request is not awaiting post-restart confirmation")
		}
		if !fleetAgentReportsVersion(agentVersion, row.UpdatePreviousVersion) {
			updates["update_status"] = "recovery_failed"
			updates["update_error"] = "post-recovery agent version does not match the locally backed-up version"
			break
		}
		updates["update_status"] = "recovered"
		updates["update_error"] = ""
		updates["update_recovered_at"] = now.UnixMilli()
	case "recovery_failed":
		if row.UpdateStatus != "recovery_pending" && row.UpdateStatus != "recovery_accepted" && row.UpdateStatus != "recovery_restart_pending" && row.UpdateStatus != "recovery_failed" {
			return common.NewError("agent recovery request is no longer active")
		}
		updates["update_status"] = "recovery_failed"
		updates["update_error"] = trimBounded(report.Error, 512)
		if row.UpdateRecoveryAttemptedAt == 0 {
			updates["update_recovery_attempted_at"] = now.UnixMilli()
		}
	}
	return database.GetDB().Model(&row).Updates(updates).Error
}

func fleetAgentReportsRelease(agentVersion, releaseTag string) bool {
	return fleetAgentReportsVersion(agentVersion, strings.TrimPrefix(releaseTag, "v"))
}

func fleetAgentReportsVersion(agentVersion, expected string) bool {
	agentVersion = strings.TrimPrefix(strings.TrimSpace(agentVersion), "phoenix-agent/")
	expected = strings.TrimPrefix(strings.TrimSpace(expected), "phoenix-agent/")
	return agentVersion != "" && expected != "" && agentVersion == expected
}

func agentSupportsOfficialUpdate(capabilities string) bool {
	_, supported := agentOfficialUpdateArchitecture(capabilities)
	return supported
}

func agentOfficialUpdateArchitecture(capabilities string) (string, bool) {
	var value struct {
		Updates    string `json:"updates"`
		UpdateArch string `json:"updateArch"`
	}
	if json.Unmarshal([]byte(capabilities), &value) != nil || value.Updates != "official-v1" {
		return "", false
	}
	switch value.UpdateArch {
	case "amd64", "arm64", "armv7", "armv6", "armv5", "386", "s390x":
		return value.UpdateArch, true
	default:
		return "", false
	}
}

func normalizeFleetName(raw, kind string) (string, error) {
	name := strings.TrimSpace(raw)
	if len(name) == 0 || len(name) > 64 {
		return "", fmt.Errorf("%s name must be 1-64 characters", kind)
	}
	return name, nil
}

func uniquePositiveIDs(ids []int) ([]int, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, common.NewError("ids must be positive")
		}
		if _, exists := seen[id]; exists {
			return nil, common.NewError("ids must be unique")
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Ints(out)
	return out, nil
}

func validAgentID(value string) bool {
	if len(value) < 16 || len(value) > 80 {
		return false
	}
	for _, r := range value {
		if !(r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func trimBounded(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) > max {
		return ""
	}
	return value
}

func fleetRandomToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func fleetTokenHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func constantHashEqual(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

var errFleetAgentUnauthorized = errors.New("fleet agent authentication failed")

// ErrFleetAgentUnauthorized exposes identity comparison to the HTTP boundary
// without leaking the sentinel itself as a public mutable value.
func ErrFleetAgentUnauthorized() error { return errFleetAgentUnauthorized }
