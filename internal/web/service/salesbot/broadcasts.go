package salesbot

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

const (
	BroadcastStatusDraft     = "draft"
	BroadcastStatusScheduled = "scheduled"
	BroadcastStatusSending   = "sending"
	BroadcastStatusCompleted = "completed"
	BroadcastStatusCancelled = "cancelled"
)

// BroadcastSender delivers a single broadcast message to a tenant customer chat ID.
type BroadcastSender func(ctx context.Context, chatID int64, message string) error

func (s *SalesBotService) CreateBroadcast(resellerID int, message string, scheduledAt int64) (*model.SalesBroadcast, error) {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return nil, ErrBroadcastEmpty
	}
	status := BroadcastStatusDraft
	if scheduledAt > 0 {
		status = BroadcastStatusScheduled
	}
	var targets int64
	if err := database.GetDB().Model(&model.SalesCustomer{}).Where("reseller_id = ?", resellerID).Count(&targets).Error; err != nil {
		return nil, err
	}
	b := &model.SalesBroadcast{
		ResellerID:   resellerID,
		Message:      msg,
		Status:       status,
		ScheduledAt:  scheduledAt,
		TotalTargets: int(targets),
	}
	return b, database.GetDB().Create(b).Error
}

func (s *SalesBotService) ListBroadcasts(resellerID int) ([]model.SalesBroadcast, error) {
	var list []model.SalesBroadcast
	return list, database.GetDB().Where("reseller_id = ?", resellerID).Order("id DESC").Find(&list).Error
}

func (s *SalesBotService) CancelBroadcast(resellerID int, id int) (*model.SalesBroadcast, error) {
	db := database.GetDB()
	var b model.SalesBroadcast
	if err := db.Where("id = ? AND reseller_id = ?", id, resellerID).First(&b).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if b.Status == BroadcastStatusCompleted || b.Status == BroadcastStatusCancelled {
		return nil, ErrBroadcastState
	}
	updates := map[string]any{"cancel_requested": true}
	if b.Status == BroadcastStatusDraft || b.Status == BroadcastStatusScheduled {
		updates["status"] = BroadcastStatusCancelled
		b.Status = BroadcastStatusCancelled
	}
	if err := db.Model(&model.SalesBroadcast{}).Where("id = ? AND reseller_id = ?", id, resellerID).Updates(updates).Error; err != nil {
		return nil, err
	}
	b.CancelRequested = true
	return &b, nil
}

// SendBroadcast delivers a broadcast to all customers of a reseller with rate limiting
// while respecting context cancellation and mid-flight CancelRequested updates.
func (s *SalesBotService) SendBroadcast(ctx context.Context, resellerID int, id int, rateDelay time.Duration, send BroadcastSender) (*model.SalesBroadcast, error) {
	db := database.GetDB()
	var b model.SalesBroadcast
	if err := db.Where("id = ? AND reseller_id = ?", id, resellerID).First(&b).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if b.Status == BroadcastStatusCompleted || b.Status == BroadcastStatusCancelled || b.Status == BroadcastStatusSending {
		return nil, ErrBroadcastState
	}
	if b.CancelRequested {
		b.Status = BroadcastStatusCancelled
		_ = db.Model(&model.SalesBroadcast{}).Where("id = ? AND reseller_id = ?", id, resellerID).Update("status", BroadcastStatusCancelled).Error
		return &b, nil
	}
	var customers []model.SalesCustomer
	if err := db.Where("reseller_id = ?", resellerID).Order("id ASC").Find(&customers).Error; err != nil {
		return nil, err
	}
	res := db.Model(&model.SalesBroadcast{}).
		Where("id = ? AND reseller_id = ? AND status IN ?", id, resellerID, []string{BroadcastStatusDraft, BroadcastStatusScheduled}).
		Updates(map[string]any{"status": BroadcastStatusSending, "total_targets": len(customers)})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, ErrBroadcastState
	}
	b.Status = BroadcastStatusSending
	b.TotalTargets = len(customers)

	cancelled := false
	for i, cust := range customers {
		if ctx.Err() != nil {
			cancelled = true
			break
		}
		var flag struct{ CancelRequested bool }
		if err := db.Model(&model.SalesBroadcast{}).Select("cancel_requested").Where("id = ? AND reseller_id = ?", id, resellerID).Scan(&flag).Error; err == nil && flag.CancelRequested {
			cancelled = true
			break
		}
		if send != nil {
			if err := send(ctx, cust.TelegramUserID, b.Message); err != nil {
				b.FailedCount++
			} else {
				b.SentCount++
			}
		}
		if rateDelay > 0 && i < len(customers)-1 {
			timer := time.NewTimer(rateDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				cancelled = true
			case <-timer.C:
			}
			if cancelled {
				break
			}
		}
	}
	if cancelled {
		b.Status = BroadcastStatusCancelled
		b.CancelRequested = true
	} else {
		b.Status = BroadcastStatusCompleted
	}
	_ = db.Model(&model.SalesBroadcast{}).Where("id = ? AND reseller_id = ?", id, resellerID).Updates(map[string]any{
		"status":           b.Status,
		"sent_count":       b.SentCount,
		"failed_count":     b.FailedCount,
		"cancel_requested": b.CancelRequested,
	}).Error
	return &b, nil
}
