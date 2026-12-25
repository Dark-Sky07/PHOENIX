package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/web/service/salesbot"

	"github.com/gin-gonic/gin"
)

// SalesBotController serves tenant-isolated sales bot management endpoints
// under /panel/api/salesbot/*.
type SalesBotController struct {
	BaseController
	svc salesbot.SalesBotService
}

// NewSalesBotController mounts all sales bot endpoints onto the given group.
func NewSalesBotController(g *gin.RouterGroup) *SalesBotController {
	a := &SalesBotController{}
	a.initRouter(g)
	return a
}

func (a *SalesBotController) initRouter(g *gin.RouterGroup) {
	g.GET("/config", a.getConfig)
	g.POST("/config", a.saveConfig)
	g.GET("/plans", a.listPlans)
	g.POST("/plans", a.createPlan)
	g.POST("/plans/:id", a.updatePlan)
	g.POST("/plans/:id/del", a.deletePlan)
	g.GET("/orders", a.listOrders)
	g.POST("/orders/:id/approve", a.approveOrder)
	g.POST("/orders/:id/reject", a.rejectOrder)
	g.GET("/customers", a.listCustomers)
	g.POST("/customers/:id/wallet", a.adjustCustomerWallet)
	g.GET("/stats", a.getStats)
	g.GET("/discounts", a.listDiscounts)
	g.POST("/discounts", a.createDiscount)
	g.POST("/discounts/:id", a.updateDiscount)
	g.POST("/discounts/:id/del", a.deleteDiscount)
	g.GET("/referrals", a.getReferrals)
	g.GET("/broadcasts", a.listBroadcasts)
	g.POST("/broadcasts", a.createBroadcast)
	g.POST("/broadcasts/:id/cancel", a.cancelBroadcast)
	g.GET("/payments/status", a.getPaymentStatus)
	g.POST("/payments/verify", a.verifyPaymentWebhook)
}

func salesbotTenantID(c *gin.Context) int {
	if reseller := resellerSession(c); reseller != nil {
		return reseller.Id
	}
	return 0
}

func parseSalesbotID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid id"})
		return 0, false
	}
	return id, true
}

func handleSalesbotErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, salesbot.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "msg": err.Error()})
	case errors.Is(err, salesbot.ErrInvalidTransition),
		errors.Is(err, salesbot.ErrInsufficientBalance),
		errors.Is(err, salesbot.ErrInvalidAmount),
		errors.Is(err, salesbot.ErrInvalidOrderType),
		errors.Is(err, salesbot.ErrDiscountInvalid),
		errors.Is(err, salesbot.ErrDiscountExpired),
		errors.Is(err, salesbot.ErrDiscountMaxUses),
		errors.Is(err, salesbot.ErrDiscountMinOrder),
		errors.Is(err, salesbot.ErrSelfReferral),
		errors.Is(err, salesbot.ErrReferralAlreadySet),
		errors.Is(err, salesbot.ErrBroadcastEmpty),
		errors.Is(err, salesbot.ErrBroadcastState),
		errors.Is(err, salesbot.ErrPaymentDisabled),
		errors.Is(err, salesbot.ErrInvalidSignature):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": err.Error()})
	case errors.Is(err, salesbot.ErrDuplicateWebhook):
		c.JSON(http.StatusConflict, gin.H{"success": false, "msg": err.Error()})
	default:
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
	}
}

func (a *SalesBotController) getConfig(c *gin.Context) {
	cfg, err := a.svc.GetConfig(salesbotTenantID(c))
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, cfg, nil)
}

func (a *SalesBotController) saveConfig(c *gin.Context) {
	var req salesbot.SaveConfigInput
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	cfg, err := a.svc.SaveConfig(salesbotTenantID(c), req)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, cfg, nil)
}

func (a *SalesBotController) listPlans(c *gin.Context) {
	enabledOnly := c.Query("enabledOnly") == "true" || c.Query("enabledOnly") == "1"
	plans, err := a.svc.ListPlans(salesbotTenantID(c), enabledOnly)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, plans, nil)
}

func (a *SalesBotController) createPlan(c *gin.Context) {
	var req model.SalesPlan
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	plan, err := a.svc.CreatePlan(salesbotTenantID(c), req)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, plan, nil)
}

func (a *SalesBotController) updatePlan(c *gin.Context) {
	id, ok := parseSalesbotID(c)
	if !ok {
		return
	}
	var req model.SalesPlan
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	plan, err := a.svc.UpdatePlan(salesbotTenantID(c), id, req)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, plan, nil)
}

func (a *SalesBotController) deletePlan(c *gin.Context) {
	id, ok := parseSalesbotID(c)
	if !ok {
		return
	}
	if err := a.svc.DeletePlan(salesbotTenantID(c), id); err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, gin.H{"deleted": true}, nil)
}

func (a *SalesBotController) listOrders(c *gin.Context) {
	orders, err := a.svc.ListOrders(salesbotTenantID(c), c.Query("status"))
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, orders, nil)
}

func (a *SalesBotController) approveOrder(c *gin.Context) {
	id, ok := parseSalesbotID(c)
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&req)
	order, err := a.svc.ApproveOrder(salesbotTenantID(c), id, req.Note)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, order, nil)
}

func (a *SalesBotController) rejectOrder(c *gin.Context) {
	id, ok := parseSalesbotID(c)
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&req)
	order, err := a.svc.RejectOrder(salesbotTenantID(c), id, req.Note)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, order, nil)
}

func (a *SalesBotController) listCustomers(c *gin.Context) {
	customers, err := a.svc.ListCustomers(salesbotTenantID(c))
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, customers, nil)
}

func (a *SalesBotController) adjustCustomerWallet(c *gin.Context) {
	id, ok := parseSalesbotID(c)
	if !ok {
		return
	}
	var req struct {
		Delta  int64  `json:"delta"`
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	cust, entry, err := a.svc.AdjustWallet(salesbotTenantID(c), id, req.Delta, req.Reason, 0)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, gin.H{"customer": cust, "tx": entry}, nil)
}

func (a *SalesBotController) getStats(c *gin.Context) {
	stats, err := a.svc.GetStats(salesbotTenantID(c))
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, stats, nil)
}

func (a *SalesBotController) listDiscounts(c *gin.Context) {
	items, err := a.svc.ListDiscounts(salesbotTenantID(c))
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, items, nil)
}

func (a *SalesBotController) createDiscount(c *gin.Context) {
	var req model.SalesDiscountCode
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	item, err := a.svc.CreateDiscount(salesbotTenantID(c), req)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, item, nil)
}

func (a *SalesBotController) updateDiscount(c *gin.Context) {
	id, ok := parseSalesbotID(c)
	if !ok {
		return
	}
	var req model.SalesDiscountCode
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	item, err := a.svc.UpdateDiscount(salesbotTenantID(c), id, req)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, item, nil)
}

func (a *SalesBotController) deleteDiscount(c *gin.Context) {
	id, ok := parseSalesbotID(c)
	if !ok {
		return
	}
	if err := a.svc.DeleteDiscount(salesbotTenantID(c), id); err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, gin.H{"deleted": true}, nil)
}

func (a *SalesBotController) getReferrals(c *gin.Context) {
	summary, err := a.svc.GetReferralSummary(salesbotTenantID(c))
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, summary, nil)
}

func (a *SalesBotController) listBroadcasts(c *gin.Context) {
	items, err := a.svc.ListBroadcasts(salesbotTenantID(c))
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, items, nil)
}

func (a *SalesBotController) createBroadcast(c *gin.Context) {
	var req struct {
		Message     string `json:"message"`
		ScheduledAt int64  `json:"scheduledAt"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	item, err := a.svc.CreateBroadcast(salesbotTenantID(c), req.Message, req.ScheduledAt)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, item, nil)
}

func (a *SalesBotController) cancelBroadcast(c *gin.Context) {
	id, ok := parseSalesbotID(c)
	if !ok {
		return
	}
	item, err := a.svc.CancelBroadcast(salesbotTenantID(c), id)
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, item, nil)
}

func (a *SalesBotController) getPaymentStatus(c *gin.Context) {
	status, err := a.svc.GetPaymentStatus(salesbotTenantID(c))
	if err != nil {
		handleSalesbotErr(c, err)
		return
	}
	jsonObj(c, status, nil)
}

func (a *SalesBotController) verifyPaymentWebhook(c *gin.Context) {
	var req struct {
		Payload   string `json:"payload"`
		Signature string `json:"signature"`
		Secret    string `json:"secret"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	valid := salesbot.VerifyHMACSignature([]byte(req.Payload), req.Signature, req.Secret)
	jsonObj(c, gin.H{"valid": valid}, nil)
}
