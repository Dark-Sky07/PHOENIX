package salesbot

import (
	"errors"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

const (
	TicketStatusOpen     = "open"
	TicketStatusAnswered = "answered"
	TicketStatusClosed   = "closed"

	DefaultWelcomeTemplate    = "به ربات فروش خوش آمدید. از منوی زیر گزینه مورد نظر را انتخاب کنید."
	DefaultRulesTemplate      = "لطفاً قوانین استفاده را رعایت کنید. در صورت نیاز با پشتیبانی در ارتباط باشید."
	DefaultFooterTemplate     = "پشتیبانی سریع و آنلاین در دسترس شماست."
	DefaultWelcomeTemplateEN  = "Welcome to the sales bot. Please choose an option from the menu below."
	DefaultRulesTemplateEN    = "Please follow the usage terms. Contact support if you need help."
	DefaultFooterTemplateEN   = "Fast online support is available whenever you need it."
	DefaultWelcomeTemplateCKB = "بەخێربێیت بۆ ڕۆبۆتی فرۆشتن. تکایە لە مێنوی خوارەوە بژاردەیەک هەڵبژێرە."
	DefaultRulesTemplateCKB   = "تکایە یاساکانی بەکارهێنان جێبەجێ بکە. لە کاتی پێویستدا پەیوەندی بە پشتگیرییەوە بکە."
	DefaultFooterTemplateCKB  = "پشتگیری خێرا و ئۆنلاین هەمیشە بەردەستە."
)

// CheckChannelJoinGate returns ErrChannelJoinRequired when forced join is enabled and the buyer is not a member.
func CheckChannelJoinGate(cfg *model.ResellerBotConfig, isMember bool) error {
	if cfg == nil || !cfg.ForceJoinEnabled || strings.TrimSpace(cfg.ForceJoinChannel) == "" {
		return nil
	}
	if !isMember {
		return ErrChannelJoinRequired
	}
	return nil
}

// RenderTemplate returns a customized reseller template with language-aware defaults ("en", "ckb", or "fa").
func RenderTemplate(cfg *model.ResellerBotConfig, kind string) string {
	lang := "fa"
	if cfg != nil {
		lang = NormalizeBotLanguage(cfg.BotLanguage)
	}
	switch kind {
	case "welcome":
		if cfg != nil && strings.TrimSpace(cfg.WelcomeMessage) != "" {
			return strings.TrimSpace(cfg.WelcomeMessage)
		}
		if lang == "en" {
			return DefaultWelcomeTemplateEN
		}
		if lang == "ckb" {
			return DefaultWelcomeTemplateCKB
		}
		return DefaultWelcomeTemplate
	case "rules":
		if cfg != nil && strings.TrimSpace(cfg.RulesMessage) != "" {
			return strings.TrimSpace(cfg.RulesMessage)
		}
		if lang == "en" {
			return DefaultRulesTemplateEN
		}
		if lang == "ckb" {
			return DefaultRulesTemplateCKB
		}
		return DefaultRulesTemplate
	case "footer":
		if cfg != nil && strings.TrimSpace(cfg.FooterMessage) != "" {
			return strings.TrimSpace(cfg.FooterMessage)
		}
		if lang == "en" {
			return DefaultFooterTemplateEN
		}
		if lang == "ckb" {
			return DefaultFooterTemplateCKB
		}
		return DefaultFooterTemplate
	default:
		return ""
	}
}

func (s *SalesBotService) CreateSupportTicket(resellerID int, customerID int, subject string, message string) (*model.SalesSupportTicket, error) {
	cfg, err := s.GetConfig(resellerID)
	if err != nil {
		return nil, err
	}
	if !cfg.SupportEnabled {
		return nil, ErrSupportDisabled
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		return nil, ErrTicketEmpty
	}
	var cust model.SalesCustomer
	if err := database.GetDB().Where("id = ? AND reseller_id = ?", customerID, resellerID).First(&cust).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t := &model.SalesSupportTicket{
		ResellerID: resellerID,
		CustomerID: customerID,
		Subject:    strings.TrimSpace(subject),
		Message:    msg,
		Status:     TicketStatusOpen,
	}
	return t, database.GetDB().Create(t).Error
}

func (s *SalesBotService) ListSupportTickets(resellerID int, status string) ([]model.SalesSupportTicket, error) {
	q := database.GetDB().Where("reseller_id = ?", resellerID)
	if st := strings.TrimSpace(status); st != "" {
		q = q.Where("status = ?", st)
	}
	var list []model.SalesSupportTicket
	return list, q.Order("id DESC").Find(&list).Error
}

func (s *SalesBotService) ReplySupportTicket(resellerID int, ticketID int, reply string, closeTicket bool) (*model.SalesSupportTicket, error) {
	msg := strings.TrimSpace(reply)
	if msg == "" && !closeTicket {
		return nil, ErrTicketEmpty
	}
	db := database.GetDB()
	var t model.SalesSupportTicket
	if err := db.Where("id = ? AND reseller_id = ?", ticketID, resellerID).First(&t).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if msg != "" {
		t.AdminReply = msg
		t.Status = TicketStatusAnswered
	}
	if closeTicket {
		t.Status = TicketStatusClosed
	}
	return &t, db.Save(&t).Error
}
