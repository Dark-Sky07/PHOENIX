package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/util/random"

	"gorm.io/gorm"
)

const (
	resellerTransferFormat      = "phoenix-reseller-transfer"
	resellerTransferVersion     = 1
	maxResellerTransferInbounds = 1000
)

// ResellerTransferAccount is the portable, non-secret configuration of a
// reseller account. The destination deliberately generates a fresh password
// for a new reseller: a JSON backup must never carry the reseller's password
// or password hash. Telegram links and active login state are likewise local
// to the source panel and are intentionally excluded.
type ResellerTransferAccount struct {
	Username     string  `json:"username"`
	Name         string  `json:"name"`
	Comment      string  `json:"comment"`
	BrandName    string  `json:"brandName,omitempty"`
	BrandLogo    string  `json:"brandLogo,omitempty"`
	BrandColor   string  `json:"brandColor,omitempty"`
	BrandTheme   string  `json:"brandTheme,omitempty"`
	SubDomain    string  `json:"subDomain,omitempty"`
	Enable       bool    `json:"enable"`
	TrafficLimit int64   `json:"trafficLimit"`
	ClientLimit  int     `json:"clientLimit"`
	ExpiryTime   int64   `json:"expiryTime"`
	PricePerGB   float64 `json:"pricePerGb"`
	Deposit      float64 `json:"deposit"`
}

// ResellerTransferEnvelope is a versioned server-to-server backup for one
// reseller. Inbound primary keys are intentionally represented by portable
// identities, while each client includes the same portable attachment
// metadata as a client transfer. A destination must already contain matching
// inbounds; this operation never creates or modifies an inbound.
type ResellerTransferEnvelope struct {
	Format     string                          `json:"format"`
	Version    int                             `json:"version"`
	ExportedAt string                          `json:"exportedAt"`
	Reseller   ResellerTransferAccount         `json:"reseller"`
	Inbounds   []ClientTransferInboundRef      `json:"inbounds"`
	Clients    []ClientTransferEntry           `json:"clients"`
}

// ResellerTransferReport makes an import outcome explicit. When the username
// already exists, destination account configuration and credentials remain
// authoritative; the report marks that case rather than silently overwriting
// an unrelated local account.
type ResellerTransferReport struct {
	ResellerID        int                   `json:"resellerId"`
	Username          string                `json:"username"`
	CreatedReseller   bool                  `json:"createdReseller"`
	ExistingReseller  bool                  `json:"existingReseller"`
	GeneratedPassword string                `json:"generatedPassword,omitempty"`
	InboundCount      int                   `json:"inboundCount"`
	ClientReport      *ClientTransferReport `json:"clientReport,omitempty"`
}

func resellerTransferAccountFromModel(reseller *model.Reseller) ResellerTransferAccount {
	return ResellerTransferAccount{
		Username:     reseller.Username,
		Name:         reseller.Name,
		Comment:      reseller.Comment,
		BrandName:    reseller.BrandName,
		BrandLogo:    reseller.BrandLogo,
		BrandColor:   reseller.BrandColor,
		BrandTheme:   reseller.BrandTheme,
		SubDomain:    reseller.SubDomain,
		Enable:       reseller.Enable,
		TrafficLimit: reseller.TrafficLimit,
		ClientLimit:  reseller.ClientLimit,
		ExpiryTime:   reseller.ExpiryTime,
		PricePerGB:   reseller.PricePerGB,
		Deposit:      reseller.Deposit,
	}
}

// ExportTransfer exports exactly one reseller's explicit account, inbound, and
// client ownership. It does not include credentials for signing into the
// reseller account, session state, payment history, traffic counters, or any
// attachment outside the reseller's assigned inbound set.
func (s *ResellerService) ExportTransfer(resellerID int) (*ResellerTransferEnvelope, error) {
	reseller, err := s.Get(resellerID)
	if err != nil {
		return nil, err
	}
	inboundIDs, err := s.OwnedInboundIds(resellerID)
	if err != nil {
		return nil, err
	}
	if len(inboundIDs) > maxResellerTransferInbounds {
		return nil, fmt.Errorf("reseller transfer contains too many inbounds")
	}
	emails, err := s.OwnedEmailSet(resellerID)
	if err != nil {
		return nil, err
	}

	db := database.GetDB()
	inbounds := make([]ClientTransferInboundRef, 0, len(inboundIDs))
	for _, inboundID := range inboundIDs {
		ref, refErr := buildTransferInboundRef(db, inboundID, "")
		if refErr != nil {
			return nil, refErr
		}
		// Flow is a client attachment property, not inbound configuration.
		ref.FlowOverride = nil
		inbounds = append(inbounds, ref)
	}

	clients, err := (&ClientService{}).ExportClients(&ClientTransferScope{
		InboundIDs: setForTransferInboundIDs(inboundIDs),
		Emails:     emails,
		Reseller:   true,
		ResellerID: resellerID,
	})
	if err != nil {
		return nil, err
	}
	for _, entry := range clients.Clients {
		if len(entry.InboundRefs) == 0 {
			return nil, fmt.Errorf("client %q has no attachment in this reseller's assigned inbounds", entry.Client.Email)
		}
	}

	return &ResellerTransferEnvelope{
		Format:     resellerTransferFormat,
		Version:    resellerTransferVersion,
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		Reseller:   resellerTransferAccountFromModel(reseller),
		Inbounds:   inbounds,
		Clients:    clients.Clients,
	}, nil
}

func setForTransferInboundIDs(ids []int) map[int]struct{} {
	out := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out
}

func resellerTransferClientEnvelope(envelope ResellerTransferEnvelope) ClientTransferEnvelope {
	return ClientTransferEnvelope{
		Format:     clientTransferFormat,
		Version:    clientTransferVersion,
		ExportedAt: envelope.ExportedAt,
		Clients:    envelope.Clients,
	}
}

func validateResellerTransferAccount(account ResellerTransferAccount) error {
	account.Username = strings.TrimSpace(account.Username)
	if account.Username == "" {
		return errors.New("reseller username is required")
	}
	if account.TrafficLimit < 0 || account.ClientLimit < 0 {
		return errors.New("reseller limits cannot be negative")
	}
	if math.IsNaN(account.PricePerGB) || math.IsInf(account.PricePerGB, 0) || account.PricePerGB < 0 {
		return errors.New("reseller price must be a non-negative finite number")
	}
	if math.IsNaN(account.Deposit) || math.IsInf(account.Deposit, 0) || account.Deposit < 0 {
		return errors.New("reseller deposit must be a non-negative finite number")
	}
	_, _, _, _, err := NormalizeResellerBrandSettings(account.BrandName, account.BrandLogo, account.BrandColor, account.BrandTheme)
	return err
}

func resolveResellerTransferInbounds(refs []ClientTransferInboundRef) ([]int, error) {
	if len(refs) > maxResellerTransferInbounds {
		return nil, errors.New("reseller transfer contains too many inbounds")
	}
	if len(refs) == 0 {
		return []int{}, nil
	}
	ids, _, err := resolveTransferEntry(ClientTransferEntry{InboundRefs: refs})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func validateResellerTransferMembership(envelope ResellerTransferEnvelope, inboundIDs []int) error {
	allowed := setForTransferInboundIDs(inboundIDs)
	for index, entry := range envelope.Clients {
		resolved, _, err := resolveTransferEntry(entry)
		if err != nil {
			return fmt.Errorf("client entry %d: %w", index, err)
		}
		for _, inboundID := range resolved {
			if _, ok := allowed[inboundID]; !ok {
				return fmt.Errorf("client %q attaches to an inbound outside this reseller transfer", entry.Client.Email)
			}
		}
	}
	return nil
}

func validateResellerTransferQuota(account ResellerTransferAccount, entries []ClientTransferEntry, preflight *ClientTransferPreflight) error {
	if preflight == nil {
		return errors.New("client transfer preflight is required")
	}
	if account.ClientLimit > 0 && len(entries) > account.ClientLimit {
		// A newly created reseller will explicitly own every client in this
		// transfer, including an email that happened to pre-exist locally.
		return fmt.Errorf("reseller client limit is lower than the imported client count")
	}
	if account.TrafficLimit == 0 {
		return nil
	}

	// Existing destination client records are authoritative. Their actual
	// allocation (rather than the source value) has to fit the new reseller's
	// limit before the ownership mapping can be created.
	var allocated int64
	for _, entry := range entries {
		allocation := entry.Client.TotalGB
		var existing model.ClientRecord
		err := database.GetDB().Where("LOWER(TRIM(email)) = LOWER(?)", strings.TrimSpace(entry.Client.Email)).First(&existing).Error
		if err == nil {
			allocation = existing.TotalGB
		} else if !database.IsNotFound(err) && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := ValidateResellerAllocation(&model.Reseller{TrafficLimit: account.TrafficLimit}, allocation); err != nil {
			return fmt.Errorf("client %q: %w", entry.Client.Email, err)
		}
		if allocation > math.MaxInt64-allocated {
			return errors.New("reseller traffic allocation exceeds supported range")
		}
		allocated += allocation
	}
	if allocated > account.TrafficLimit {
		return fmt.Errorf("reseller traffic limit is lower than the imported client allocation")
	}
	return nil
}

func (s *ResellerService) validateTransferClientOwnership(resellerID int, entries []ClientTransferEntry) error {
	if len(entries) == 0 {
		return nil
	}
	keys := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		key := transferEmailKey(entry.Client.Email)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	var conflicts []model.ResellerClient
	if err := database.GetDB().Where("reseller_id <> ? AND LOWER(TRIM(email)) IN ?", resellerID, keys).Find(&conflicts).Error; err != nil {
		return err
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("client %q is already assigned to another reseller", conflicts[0].Email)
	}
	return nil
}

// validateResellerTransferDestinationClients ensures an imported ownership
// mapping cannot expose a destination client that is also attached to an
// unrelated inbound. A client already present on another server is allowed,
// but all of its current destination attachments must be in this transfer.
func validateResellerTransferDestinationClients(inboundIDs []int, entries []ClientTransferEntry) error {
	allowed := setForTransferInboundIDs(inboundIDs)
	db := database.GetDB()
	for _, entry := range entries {
		var existing model.ClientRecord
		err := db.Where("LOWER(TRIM(email)) = LOWER(?)", strings.TrimSpace(entry.Client.Email)).First(&existing).Error
		if database.IsNotFound(err) || errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		var attachments []int
		if err := db.Model(&model.ClientInbound{}).Where("client_id = ?", existing.Id).Pluck("inbound_id", &attachments).Error; err != nil {
			return err
		}
		for _, inboundID := range attachments {
			if _, ok := allowed[inboundID]; !ok {
				return fmt.Errorf("existing client %q has an attachment outside this reseller transfer", existing.Email)
			}
		}
	}
	return nil
}

func (s *ResellerService) createTransferredReseller(account ResellerTransferAccount) (*model.Reseller, string, error) {
	password := random.Seq(32)
	reseller := &model.Reseller{
		Username:     strings.TrimSpace(account.Username),
		Name:         account.Name,
		Comment:      account.Comment,
		Enable:       account.Enable,
		TrafficLimit: account.TrafficLimit,
		ClientLimit:  account.ClientLimit,
		ExpiryTime:   account.ExpiryTime,
		PricePerGB:   account.PricePerGB,
	}
	if err := s.Add(reseller, password); err != nil {
		return nil, "", err
	}
	if err := s.UpdateBrandSettings(reseller.Id, account.BrandName, account.BrandLogo, account.BrandColor, account.BrandTheme, account.SubDomain); err != nil {
		// This is only reached after all deterministic validation. If a
		// concurrent domain claim wins, remove the new account rather than
		// leaving a partially configured transfer behind.
		_ = s.Delete(reseller.Id)
		return nil, "", err
	}
	if account.Deposit > 0 {
		now := time.Now().UnixMilli()
		err := database.GetDB().Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&model.Reseller{}).Where("id = ?", reseller.Id).Updates(map[string]any{
				"deposit":    account.Deposit,
				"updated_at": now,
			}).Error; err != nil {
				return err
			}
			return tx.Create(&model.ResellerTransaction{
				ResellerId: reseller.Id,
				Type:       "adjust",
				Amount:     account.Deposit,
				Balance:    account.Deposit,
				Comment:    "Opening balance imported from reseller transfer",
				CreatedAt:  now,
			}).Error
		})
		if err != nil {
			_ = s.Delete(reseller.Id)
			return nil, "", err
		}
	}
	reseller, err := s.Get(reseller.Id)
	if err != nil {
		return nil, "", err
	}
	return reseller, password, nil
}

// ImportTransfer restores a reseller into a destination panel. The import is
// additive with respect to an already-existing destination reseller and never
// overwrites its credentials, limits, billing balance, or brand settings.
// Destination client records are likewise authoritative; only missing scoped
// attachments are added. Before mutation every client attachment is verified
// to point at an inbound explicitly carried by this same transfer.
func (s *ResellerService) ImportTransfer(inboundSvc *InboundService, envelope ResellerTransferEnvelope) (*ResellerTransferReport, error) {
	if inboundSvc == nil {
		return nil, errors.New("inbound service is required")
	}
	if envelope.Format != resellerTransferFormat {
		return nil, errors.New("unsupported reseller transfer format")
	}
	if envelope.Version != resellerTransferVersion {
		return nil, errors.New("unsupported reseller transfer version")
	}
	if len(envelope.Clients) > maxTransferClients {
		return nil, errors.New("reseller transfer contains too many clients")
	}
	if err := validateResellerTransferAccount(envelope.Reseller); err != nil {
		return nil, err
	}
	inboundIDs, err := resolveResellerTransferInbounds(envelope.Inbounds)
	if err != nil {
		return nil, err
	}
	if err := validateResellerTransferMembership(envelope, inboundIDs); err != nil {
		return nil, err
	}
	if err := validateResellerTransferDestinationClients(inboundIDs, envelope.Clients); err != nil {
		return nil, err
	}
	clientEnvelope := resellerTransferClientEnvelope(envelope)
	preflight, err := (&ClientService{}).ValidateClientTransfer(inboundSvc, clientEnvelope, nil)
	if err != nil {
		return nil, err
	}
	if len(preflight.Errors) > 0 {
		return &ResellerTransferReport{Username: strings.TrimSpace(envelope.Reseller.Username), ClientReport: &ClientTransferReport{
			Total: len(envelope.Clients), Failed: len(envelope.Clients), Preflight: true, Errors: preflight.Errors,
		}}, errors.New("reseller transfer validation failed")
	}

	var reseller model.Reseller
	lookupErr := database.GetDB().Where("username = ?", strings.TrimSpace(envelope.Reseller.Username)).First(&reseller).Error
	if lookupErr != nil && !database.IsNotFound(lookupErr) && !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
		return nil, lookupErr
	}
	if lookupErr == nil {
		// Existing accounts are destination authority. This also avoids a
		// transfer file taking ownership of an administrator's local billing
		// and credential choices merely because usernames match.
		if err := s.validateTransferClientOwnership(reseller.Id, envelope.Clients); err != nil {
			return nil, err
		}
	} else {
		// A custom subscription hostname belongs to the destination server's
		// namespace. Check it before creating a reseller so a conflict cannot
		// leave a partially imported account behind.
		if strings.TrimSpace(envelope.Reseller.SubDomain) != "" {
			if _, err := s.CheckSubDomainAvailable(0, envelope.Reseller.SubDomain); err != nil {
				return nil, err
			}
		}
		// Check the global ownership namespace before creating anything. A
		// reseller-client mapping is exclusive, so a transfer can never claim
		// a client that belongs to another destination tenant.
		if err := s.validateTransferClientOwnership(0, envelope.Clients); err != nil {
			return nil, err
		}
		if err := validateResellerTransferQuota(envelope.Reseller, envelope.Clients, preflight); err != nil {
			return nil, err
		}
	}

	created := false
	generatedPassword := ""
	if lookupErr != nil {
		createdReseller, password, createErr := s.createTransferredReseller(envelope.Reseller)
		if createErr != nil {
			return nil, createErr
		}
		reseller = *createdReseller
		created = true
		generatedPassword = password
	}

	report := &ResellerTransferReport{
		ResellerID:        reseller.Id,
		Username:          reseller.Username,
		CreatedReseller:   created,
		ExistingReseller:  !created,
		GeneratedPassword: generatedPassword,
		InboundCount:      len(inboundIDs),
	}
	if len(inboundIDs) > 0 {
		if err := s.AssignInbounds(reseller.Id, inboundIDs); err != nil {
			return report, err
		}
	}
	if err := s.validateTransferClientOwnership(reseller.Id, envelope.Clients); err != nil {
		return report, err
	}
	clientReport, importErr := (&ClientService{}).ImportClients(inboundSvc, clientEnvelope, nil)
	report.ClientReport = clientReport
	if importErr != nil {
		return report, importErr
	}
	if clientReport.Preflight || clientReport.Failed > 0 {
		return report, errors.New("reseller transfer client import was incomplete")
	}
	if len(envelope.Clients) > 0 {
		emails := make([]string, 0, len(envelope.Clients))
		for _, entry := range envelope.Clients {
			emails = append(emails, entry.Client.Email)
		}
		if err := s.AssignClients(reseller.Id, emails); err != nil {
			return report, err
		}
	}
	return report, nil
}

// MarshalResellerTransfer is kept close to the transfer implementation so
// callers that need a downloadable JSON payload always use the same stable
// representation as the import endpoint.
func MarshalResellerTransfer(envelope *ResellerTransferEnvelope) ([]byte, error) {
	return json.MarshalIndent(envelope, "", "  ")
}
