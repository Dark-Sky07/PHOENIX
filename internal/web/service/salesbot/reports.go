package salesbot

import (
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

// PlanRevenueRow aggregates approved paid sales for one plan.
type PlanRevenueRow struct {
	PlanID  int   `json:"planId"`
	Orders  int64 `json:"orders"`
	Revenue int64 `json:"revenue"`
}

// FinancialReport summarizes daily, monthly, and per-plan reseller sales performance.
type FinancialReport struct {
	DailyOrders    int64            `json:"dailyOrders"`
	DailyRevenue   int64            `json:"dailyRevenue"`
	MonthlyOrders  int64            `json:"monthlyOrders"`
	MonthlyRevenue int64            `json:"monthlyRevenue"`
	TotalOrders    int64            `json:"totalOrders"`
	TotalRevenue   int64            `json:"totalRevenue"`
	ByPlan         []PlanRevenueRow `json:"byPlan"`
}

// WalletLedgerPage holds a paginated slice of wallet transactions.
type WalletLedgerPage struct {
	Items    []model.SalesWalletTx `json:"items"`
	Total    int64                 `json:"total"`
	Page     int                   `json:"page"`
	PageSize int                   `json:"pageSize"`
}

func (s *SalesBotService) GetFinancialReport(resellerID int) (*FinancialReport, error) {
	db := database.GetDB()
	now := time.Now()
	dayStart := now.Add(-24 * time.Hour).UnixMilli()
	monthStart := now.Add(-30 * 24 * time.Hour).UnixMilli()
	statuses := []string{OrderStatusApproved, OrderStatusFulfilled}

	report := &FinancialReport{}
	var orders []model.SalesOrder
	err := db.Where("reseller_id = ? AND type <> ? AND status IN ?", resellerID, OrderTypeTrial, statuses).
		Find(&orders).Error
	if err != nil {
		return nil, err
	}
	byPlan := make(map[int]*PlanRevenueRow)
	for _, o := range orders {
		report.TotalOrders++
		report.TotalRevenue += o.Amount
		if o.CreatedAt >= monthStart {
			report.MonthlyOrders++
			report.MonthlyRevenue += o.Amount
		}
		if o.CreatedAt >= dayStart {
			report.DailyOrders++
			report.DailyRevenue += o.Amount
		}
		row, ok := byPlan[o.PlanID]
		if !ok {
			row = &PlanRevenueRow{PlanID: o.PlanID}
			byPlan[o.PlanID] = row
		}
		row.Orders++
		row.Revenue += o.Amount
	}
	report.ByPlan = make([]PlanRevenueRow, 0, len(byPlan))
	for _, row := range byPlan {
		report.ByPlan = append(report.ByPlan, *row)
	}
	return report, nil
}

func (s *SalesBotService) ListWalletLedger(resellerID int, customerID int, page int, pageSize int) (*WalletLedgerPage, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	q := database.GetDB().Model(&model.SalesWalletTx{}).Where("reseller_id = ?", resellerID)
	if customerID > 0 {
		q = q.Where("customer_id = ?", customerID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	var items []model.SalesWalletTx
	offset := (page - 1) * pageSize
	if err := q.Order("id DESC").Offset(offset).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, err
	}
	return &WalletLedgerPage{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}
