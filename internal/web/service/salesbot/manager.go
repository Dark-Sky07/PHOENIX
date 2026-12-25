package salesbot

import (
	"context"
	"fmt"
	"sync"
)

const defaultMaxWorkers = 8

// MenuButton represents a single inline keyboard button label and callback payload.
type MenuButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callbackData"`
}

type managedBot struct {
	cancel  context.CancelFunc
	workers chan struct{}
}

// BotManager tracks per-reseller sales bot lifecycles safely with bounded workers.
type BotManager struct {
	mu         sync.Mutex
	bots       map[int]*managedBot
	maxWorkers int
}

// NewBotManager constructs a BotManager with a bounded worker pool per tenant.
func NewBotManager(maxWorkers int) *BotManager {
	if maxWorkers <= 0 {
		maxWorkers = defaultMaxWorkers
	}
	return &BotManager{
		bots:       make(map[int]*managedBot),
		maxWorkers: maxWorkers,
	}
}

// Start registers and starts a tenant bot context, replacing any prior instance.
func (m *BotManager) Start(parent context.Context, resellerID int) context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if prev, ok := m.bots[resellerID]; ok {
		prev.cancel()
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	m.bots[resellerID] = &managedBot{
		cancel:  cancel,
		workers: make(chan struct{}, m.maxWorkers),
	}
	return ctx
}

// Stop cancels and removes a tenant bot instance.
func (m *BotManager) Stop(resellerID int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if prev, ok := m.bots[resellerID]; ok {
		prev.cancel()
		delete(m.bots, resellerID)
	}
}

// Reload restarts a tenant bot instance cleanly.
func (m *BotManager) Reload(parent context.Context, resellerID int) context.Context {
	return m.Start(parent, resellerID)
}

// RunningCount returns the number of currently active tenant bot instances.
func (m *BotManager) RunningCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.bots)
}

// SafeSenderID returns a Telegram sender ID without panicking on nil updates.
func SafeSenderID(hasFrom bool, userID int64) (int64, bool) {
	if !hasFrom || userID <= 0 {
		return 0, false
	}
	return userID, true
}

// BuildMainMenuKeyboard returns the default Persian inline menu rows for buyers.
func BuildMainMenuKeyboard(freeTrialEnabled bool) [][]MenuButton {
	return BuildMainMenuKeyboardForLang(freeTrialEnabled, "fa")
}

// BuildMainMenuKeyboardForLang returns inline menu rows localized for "en", "ckb", or "fa".
func BuildMainMenuKeyboardForLang(freeTrialEnabled bool, lang string) [][]MenuButton {
	switch NormalizeBotLanguage(lang) {
	case "en":
		rows := [][]MenuButton{
			{
				{Text: "Buy Service", CallbackData: "sales:buy"},
				{Text: "My Services", CallbackData: "sales:services"},
			},
			{
				{Text: "Renew Service", CallbackData: "sales:renew"},
				{Text: "Wallet & Top-up", CallbackData: "sales:wallet"},
			},
		}
		if freeTrialEnabled {
			rows = append(rows, []MenuButton{
				{Text: "Get Free Trial", CallbackData: "sales:trial"},
			})
		}
		rows = append(rows, []MenuButton{
			{Text: "Connection Guide", CallbackData: "sales:guide"},
			{Text: "Support", CallbackData: "sales:support"},
		})
		return rows
	case "ckb":
		rows := [][]MenuButton{
			{
				{Text: "کڕینی خزمەتگوزاری", CallbackData: "sales:buy"},
				{Text: "خزمەتگوزارییەکانم", CallbackData: "sales:services"},
			},
			{
				{Text: "نوێکردنەوە", CallbackData: "sales:renew"},
				{Text: "جزدانی پارە و پڕکردنەوە", CallbackData: "sales:wallet"},
			},
		}
		if freeTrialEnabled {
			rows = append(rows, []MenuButton{
				{Text: "وەرگرتنی تاقیکردنەوەی بێبەرامبەر", CallbackData: "sales:trial"},
			})
		}
		rows = append(rows, []MenuButton{
			{Text: "ڕێنمایی پەیوەندی", CallbackData: "sales:guide"},
			{Text: "پشتگیری", CallbackData: "sales:support"},
		})
		return rows
	}
	rows := [][]MenuButton{
		{
			{Text: "خرید سرویس", CallbackData: "sales:buy"},
			{Text: "سرویس‌های من", CallbackData: "sales:services"},
		},
		{
			{Text: "تمدید سرویس", CallbackData: "sales:renew"},
			{Text: "کیف پول و شارژ", CallbackData: "sales:wallet"},
		},
	}
	if freeTrialEnabled {
		rows = append(rows, []MenuButton{
			{Text: "دریافت تست رایگان", CallbackData: "sales:trial"},
		})
	}
	rows = append(rows, []MenuButton{
		{Text: "راهنمای اتصال", CallbackData: "sales:guide"},
		{Text: "پشتیبانی", CallbackData: "sales:support"},
	})
	return rows
}

// BuildAdminOrderKeyboard returns default Persian approve/reject buttons for card-to-card receipts.
func BuildAdminOrderKeyboard(orderID int) [][]MenuButton {
	return BuildAdminOrderKeyboardForLang(orderID, "fa")
}

// BuildAdminOrderKeyboardForLang returns approve/reject buttons localized for "en", "ckb", or "fa".
func BuildAdminOrderKeyboardForLang(orderID int, lang string) [][]MenuButton {
	switch NormalizeBotLanguage(lang) {
	case "en":
		return [][]MenuButton{
			{
				{Text: "Approve Payment", CallbackData: fmt.Sprintf("sales:admin:approve:%d", orderID)},
				{Text: "Reject Payment", CallbackData: fmt.Sprintf("sales:admin:reject:%d", orderID)},
			},
		}
	case "ckb":
		return [][]MenuButton{
			{
				{Text: "پەسەندکردنی پارەدان", CallbackData: fmt.Sprintf("sales:admin:approve:%d", orderID)},
				{Text: "ڕەتکردنەوەی پارەدان", CallbackData: fmt.Sprintf("sales:admin:reject:%d", orderID)},
			},
		}
	}
	return [][]MenuButton{
		{
			{Text: "تأیید پرداخت", CallbackData: fmt.Sprintf("sales:admin:approve:%d", orderID)},
			{Text: "رد پرداخت", CallbackData: fmt.Sprintf("sales:admin:reject:%d", orderID)},
		},
	}
}
