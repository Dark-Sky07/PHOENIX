package service

import (
	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"gorm.io/gorm"
	"strings"
	"time"
)

type CustomerSupportService struct{}
type CustomerSupportThread struct {
	Ticket   model.CustomerSupportTicket    `json:"ticket"`
	Messages []model.CustomerSupportMessage `json:"messages"`
}

func validCustomerSupportText(s string, limit int) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > limit || strings.IndexFunc(s, func(r rune) bool { return r < 0x20 && r != '\n' && r != '\r' && r != '\t' }) >= 0 {
		return "", common.NewError("support message is invalid")
	}
	return s, nil
}
func (CustomerSupportService) Create(accountID int, subject, message string) (*CustomerSupportThread, error) {
	if accountID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	var err error
	subject, err = validCustomerSupportText(subject, 160)
	if err != nil {
		return nil, err
	}
	message, err = validCustomerSupportText(message, 4096)
	if err != nil {
		return nil, err
	}
	ticket := model.CustomerSupportTicket{CustomerAccountID: accountID, Subject: subject, Status: "open"}
	msg := model.CustomerSupportMessage{SenderRole: "customer", Message: message}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&ticket).Error; err != nil {
			return err
		}
		msg.TicketID = ticket.ID
		return tx.Create(&msg).Error
	})
	if err != nil {
		return nil, err
	}
	return &CustomerSupportThread{Ticket: ticket, Messages: []model.CustomerSupportMessage{msg}}, nil
}
func (CustomerSupportService) List(accountID int) ([]model.CustomerSupportTicket, error) {
	if accountID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	var rows []model.CustomerSupportTicket
	return rows, database.GetDB().Where("customer_account_id = ?", accountID).Order("id DESC").Find(&rows).Error
}
func (CustomerSupportService) Get(accountID, id int) (*CustomerSupportThread, error) {
	if accountID <= 0 || id <= 0 {
		return nil, common.NewError("invalid support ticket")
	}
	var ticket model.CustomerSupportTicket
	if err := database.GetDB().Where("id = ? AND customer_account_id = ?", id, accountID).First(&ticket).Error; err != nil {
		return nil, common.NewError("support ticket is unavailable")
	}
	var messages []model.CustomerSupportMessage
	if err := database.GetDB().Where("ticket_id = ?", id).Order("id ASC").Find(&messages).Error; err != nil {
		return nil, err
	}
	return &CustomerSupportThread{Ticket: ticket, Messages: messages}, nil
}
func (CustomerSupportService) ReplyCustomer(accountID, id int, message string) (*model.CustomerSupportMessage, error) {
	message, err := validCustomerSupportText(message, 4096)
	if err != nil {
		return nil, err
	}
	thread, err := (CustomerSupportService{}).Get(accountID, id)
	if err != nil {
		return nil, err
	}
	if thread.Ticket.Status == "closed" {
		return nil, common.NewError("support ticket is closed")
	}
	row := &model.CustomerSupportMessage{TicketID: id, SenderRole: "customer", Message: message}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		return tx.Model(&model.CustomerSupportTicket{}).Where("id = ?", id).Updates(map[string]any{"status": "open", "updated_at": time.Now().UnixMilli()}).Error
	})
	return row, err
}
func (CustomerSupportService) ListAdmin(limit int) ([]model.CustomerSupportTicket, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var rows []model.CustomerSupportTicket
	return rows, database.GetDB().Order("id DESC").Limit(limit).Find(&rows).Error
}

// GetAdmin returns the complete conversation for a single customer ticket.
// This is deliberately separate from Get, whose account predicate is the
// customer ownership boundary. The controller keeps this operator view behind
// the panel's administrator and interactive-superadmin protections.
func (CustomerSupportService) GetAdmin(id int) (*CustomerSupportThread, error) {
	if id <= 0 {
		return nil, common.NewError("invalid support ticket")
	}
	var ticket model.CustomerSupportTicket
	if err := database.GetDB().First(&ticket, id).Error; err != nil {
		return nil, common.NewError("support ticket is unavailable")
	}
	var messages []model.CustomerSupportMessage
	if err := database.GetDB().Where("ticket_id = ?", id).Order("id ASC").Find(&messages).Error; err != nil {
		return nil, err
	}
	return &CustomerSupportThread{Ticket: ticket, Messages: messages}, nil
}

func (CustomerSupportService) ReplyAdmin(id int, message string) (*model.CustomerSupportMessage, error) {
	message, err := validCustomerSupportText(message, 4096)
	if err != nil {
		return nil, err
	}
	var ticket model.CustomerSupportTicket
	if err := database.GetDB().First(&ticket, id).Error; err != nil {
		return nil, common.NewError("support ticket is unavailable")
	}
	if ticket.Status == "closed" {
		return nil, common.NewError("support ticket is closed")
	}
	row := &model.CustomerSupportMessage{TicketID: id, SenderRole: "admin", Message: message}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		return tx.Model(&ticket).Updates(map[string]any{"status": "answered", "updated_at": time.Now().UnixMilli()}).Error
	})
	if err == nil {
		(NotifierService{}).QueueForAccount(ticket.CustomerAccountID, "support.reply", "Support reply", "Your support ticket has a new reply. Open Customer Portal to read it securely.")
	}
	return row, err
}
func (CustomerSupportService) CloseAdmin(id int) error {
	r := database.GetDB().Model(&model.CustomerSupportTicket{}).Where("id = ?", id).Update("status", "closed")
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected != 1 {
		return common.NewError("support ticket is unavailable")
	}
	return nil
}
