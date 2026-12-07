package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/web/session"

	"github.com/gin-gonic/gin"
)

// resellerForm is the create/update payload for a reseller. The password is
// accepted on the wire but never serialised back (model.Reseller hides it).
type resellerForm struct {
	model.Reseller
	Password string `json:"password" form:"password"`
}

// ResellerController serves the admin-side reseller management API
// (/panel/api/resellers/*).
type ResellerController struct {
	BaseController
	resellerService service.ResellerService
	xrayService     service.XrayService
	ticketService   service.TicketService
	webhookService  service.PaymentWebhookService
	voucherService  service.VoucherService
}

// NewResellerController wires the admin reseller routes.
func NewResellerController(g *gin.RouterGroup) *ResellerController {
	a := &ResellerController{}
	a.initRouter(g)
	return a
}

func (a *ResellerController) initRouter(g *gin.RouterGroup) {
	g.GET("/reconciliation", a.reconciliation)
	g.POST("/reconciliation/repair", a.reconciliationRepair)
	g.GET("/list", a.list)
	g.GET("/get/:id", a.get)
	g.GET("/assignments", a.assignments)
	g.GET("/report/:id", a.report)
	g.GET("/report/:id/export", a.reportExport)
	g.GET("/report/:id/sales", a.salesReport)
	g.GET("/report/:id/sales/export", a.salesReportExport)
	g.GET("/report/:id/sales/history", a.historicalSales)
	g.POST("/report/:id/sales/history", a.recordHistoricalSale)
	g.GET("/export", a.export)
	g.GET("/transfer/:id", a.exportTransfer)
	g.POST("/transfer/import", withResellerAllocationLock(a.importTransfer))
	g.POST("/add", a.add)
	// Account settings and inbound ownership are metadata-only mutations. They
	// still take the cross-process reseller lock, but must remain available
	// after a transfer while an unrelated Xray traffic poll is reconciled.
	g.POST("/update/:id", withResellerMetadataMutationLock(a.update))
	g.POST("/del/:id", withResellerAllocationLock(a.del))
	g.POST("/setEnable/:id", withResellerMetadataMutationLock(a.setEnable))
	g.POST("/resetPassword/:id", withResellerMetadataMutationLock(a.resetPassword))
	g.POST("/assignInbound", withResellerMetadataMutationLock(a.assignInbound))
	g.POST("/unassignInbound", withResellerMetadataMutationLock(a.unassignInbound))
	g.POST("/assignInbounds", withResellerMetadataMutationLock(a.assignInbounds))
	g.POST("/unassignInbounds", withResellerMetadataMutationLock(a.unassignInbounds))
	g.POST("/setInbounds", withResellerMetadataMutationLock(a.setInbounds))
	g.POST("/assignClient", withResellerAllocationLock(a.assignClient))
	g.POST("/unassignClient", withResellerAllocationLock(a.unassignClient))
	g.POST("/assignClients", withResellerAllocationLock(a.assignClients))
	g.POST("/unassignClients", withResellerAllocationLock(a.unassignClients))
	g.POST("/balance", a.balance)
	g.GET("/tickets", a.listTickets)
	g.GET("/tickets/:id", a.getTicket)
	g.POST("/tickets/:id/reply", a.replyTicket)
	g.POST("/tickets/:id/close", a.closeTicket)
	g.GET("/orders", a.listOrders)
	g.POST("/orders/process", a.processOrder)
	g.GET("/vouchers", a.listVouchers)
	g.POST("/vouchers/create", a.createVoucher)
	g.POST("/vouchers/delete/:id", a.deleteVoucher)
}

func (a *ResellerController) list(c *gin.Context) {
	rows, err := a.resellerService.List()
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ResellerController) get(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	stat, err := a.resellerService.StatFor(id)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, stat, nil)
}

func (a *ResellerController) report(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	report, err := a.resellerService.Report(id)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	report.CreationIssues, err = a.resellerService.CreationIssues(id)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	report.RenewalIssues, err = a.resellerService.ProcessingRenewalIssues(id)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, report, nil)
}

// reportExport streams one reseller's client report as CSV.
func (a *ResellerController) reportExport(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	report, err := a.resellerService.Report(id)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	name := "reseller-clients"
	if report.Stat != nil && report.Stat.Reseller != nil {
		name = "reseller-" + report.Stat.Reseller.Username + "-clients"
	}
	serveCSV(c, name, service.RenderResellerClientsCSV(report))
}

func (a *ResellerController) salesReport(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "", errors.New("invalid reseller id"))
		return
	}
	period, from, to, err := parseResellerSalesQuery(c)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	report, err := a.resellerService.SalesReport(id, period, from, to)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, report, nil)
}

func (a *ResellerController) salesReportExport(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "", errors.New("invalid reseller id"))
		return
	}
	period, from, to, err := parseResellerSalesQuery(c)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	report, err := a.resellerService.SalesReport(id, period, from, to)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	name := "reseller-" + strconv.Itoa(id) + "-sales-" + period
	if reseller, getErr := a.resellerService.Get(id); getErr == nil && reseller.Username != "" {
		name = "reseller-" + reseller.Username + "-sales-" + period
	}
	serveCSV(c, name, service.RenderResellerSalesCSV(report))
}

func (a *ResellerController) historicalSales(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "", errors.New("invalid reseller id"))
		return
	}
	rows, err := a.resellerService.HistoricalSales(id)
	jsonObj(c, rows, err)
}

func (a *ResellerController) recordHistoricalSale(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "", errors.New("invalid reseller id"))
		return
	}
	var req struct {
		Reference    string `json:"reference"`
		Source       string `json:"source"`
		Email        string `json:"email"`
		TrafficBytes int64  `json:"trafficBytes"`
		AmountMinor  *int64 `json:"amountMinor"`
		Currency     string `json:"currency"`
		SoldAt       int64  `json:"soldAt"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, "", err)
		return
	}
	row := model.ResellerHistoricalSale{ResellerId: id, Reference: req.Reference, Source: req.Source, Email: req.Email, TrafficBytes: req.TrafficBytes, AmountMinor: req.AmountMinor, Currency: req.Currency, SoldAt: req.SoldAt}
	if c.GetBool("api_authed") {
		row.ActorType, row.ActorId, row.ActorName = "api_token", c.GetInt("api_token_id"), c.GetString("api_token_name")
		if row.ActorName == "" {
			row.ActorName = "api_token"
		}
	} else if user := session.GetLoginUser(c); user != nil && resellerSession(c) == nil {
		row.ActorType, row.ActorId, row.ActorName = "admin", user.Id, user.Username
	} else {
		abortForbidden(c, "administrator required")
		return
	}
	if err := a.resellerService.RecordHistoricalSale(&row); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, row, nil)
}

func parseResellerSalesQuery(c *gin.Context) (string, int64, int64, error) {
	period := c.DefaultQuery("period", "monthly")
	parseBound := func(name string) (int64, error) {
		value := strings.TrimSpace(c.Query(name))
		if value == "" {
			return 0, nil
		}
		bound, err := strconv.ParseInt(value, 10, 64)
		if err != nil || bound <= 0 {
			return 0, fmt.Errorf("%s must be a positive Unix-millisecond timestamp", name)
		}
		return bound, nil
	}
	from, err := parseBound("from")
	if err != nil {
		return "", 0, 0, err
	}
	to, err := parseBound("to")
	if err != nil {
		return "", 0, 0, err
	}
	return period, from, to, nil
}

// export streams the full resellers list with live usage numbers as CSV.
func (a *ResellerController) export(c *gin.Context) {
	data, err := a.resellerService.ListCSV()
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	serveCSV(c, "resellers", data)
}

// exportTransfer returns one reseller's portable JSON backup. Unlike the CSV
// list/report exports, this contains the account configuration, portable
// inbound identities, and explicitly assigned client configurations.
func (a *ResellerController) exportTransfer(c *gin.Context) {
	if resellerSession(c) != nil {
		abortForbidden(c, "administrator required")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "", errors.New("invalid reseller id"))
		return
	}
	envelope, err := a.resellerService.ExportTransfer(id)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, envelope, nil)
}

// importTransfer restores a portable reseller transfer. The service performs
// the complete preflight before creating client runtime entries; a new
// reseller receives a destination-generated password which is returned once
// in the response and never embedded in the transfer file.
func (a *ResellerController) importTransfer(c *gin.Context) {
	if resellerSession(c) != nil {
		abortForbidden(c, "administrator required")
		return
	}
	var envelope service.ResellerTransferEnvelope
	if err := c.ShouldBindJSON(&envelope); err != nil {
		jsonMsg(c, "", err)
		return
	}
	user := session.GetLoginUser(c)
	if user == nil || user.Id <= 0 {
		jsonMsg(c, "", errors.New("destination panel administrator is required"))
		return
	}
	report, err := a.resellerService.ImportTransfer(&service.InboundService{}, user.Id, envelope)
	if report != nil && (report.NeedRestart || (report.ClientReport != nil && report.ClientReport.NeedRestart)) {
		a.xrayService.SetToNeedRestart()
	}
	if err != nil {
		if report != nil {
			notifyClientsChanged()
		}
		jsonMsgObj(c, "reseller transfer import failed", report, err)
		return
	}
	notifyClientsChanged()
	jsonObj(c, report, nil)
}

// assignments returns the ownership map (inbound -> reseller, client -> reseller)
// so the admin UI can show who owns what without N+1 requests. Names are
// included so consumers (e.g. the clients page owner tags) can label the
// owner without a second /resellers/list round trip.
func (a *ResellerController) assignments(c *gin.Context) {
	type ownership struct {
		ResellerId int      `json:"resellerId"`
		Name       string   `json:"name"`
		Username   string   `json:"username"`
		InboundIds []int    `json:"inboundIds"`
		Emails     []string `json:"emails"`
	}
	db := database.GetDB()
	resellers := make([]*model.Reseller, 0)
	if err := db.Model(model.Reseller{}).Order("id ASC").Find(&resellers).Error; err != nil {
		jsonMsg(c, "", err)
		return
	}
	out := make([]ownership, 0, len(resellers))
	for _, reseller := range resellers {
		inboundIds, err := a.resellerService.OwnedInboundIds(reseller.Id)
		if err != nil {
			jsonMsg(c, "", err)
			return
		}
		emails, err := a.resellerService.ExplicitAssignedEmails(reseller.Id)
		if err != nil {
			jsonMsg(c, "", err)
			return
		}
		if inboundIds == nil {
			inboundIds = []int{}
		}
		if emails == nil {
			emails = []string{}
		}
		out = append(out, ownership{
			ResellerId: reseller.Id,
			Name:       reseller.Name,
			Username:   reseller.Username,
			InboundIds: inboundIds,
			Emails:     emails,
		})
	}
	jsonObj(c, out, nil)
}

func (a *ResellerController) add(c *gin.Context) {
	var form resellerForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	reseller := form.Reseller
	if err := a.resellerService.Add(&reseller, form.Password); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, reseller, nil)
}

func (a *ResellerController) update(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	var form resellerForm
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	reseller := form.Reseller
	reseller.Id = id
	if err := a.resellerService.Update(&reseller, form.Password); err != nil {
		jsonMsg(c, "", err)
		return
	}
	stat, err := a.resellerService.StatFor(id)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, stat, nil)
}

func (a *ResellerController) del(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.Delete(id); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) setEnable(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	var form struct {
		Enable bool `json:"enable" form:"enable"`
	}
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	needRestart, err := a.resellerService.SetEnable(id, form.Enable)
	// A failed enforcement can still have mutated the running core.
	if needRestart {
		a.xrayService.SetToNeedRestart()
	}
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	stat, err := a.resellerService.StatFor(id)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, stat, nil)
}

func (a *ResellerController) resetPassword(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	var form struct {
		Password string `json:"password" form:"password"`
	}
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.ChangePassword(id, form.Password); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) assignInbound(c *gin.Context) {
	var form struct {
		ResellerId int `json:"resellerId" form:"resellerId"`
		InboundId  int `json:"inboundId" form:"inboundId"`
	}
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.AssignInbound(form.ResellerId, form.InboundId); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) unassignInbound(c *gin.Context) {
	var form struct {
		ResellerId int `json:"resellerId" form:"resellerId"`
		InboundId  int `json:"inboundId" form:"inboundId"`
	}
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.UnassignInbound(form.ResellerId, form.InboundId); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

// assignInbounds and unassignInbounds are the atomic multi-select endpoints
// used by the admin UI. They deliberately accept the complete desired batch so
// a partial loop of HTTP requests can never leave half an assignment applied.
func (a *ResellerController) assignInbounds(c *gin.Context) {
	var form struct {
		ResellerId int   `json:"resellerId" form:"resellerId"`
		InboundIds []int `json:"inboundIds" form:"inboundIds"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.AssignInbounds(form.ResellerId, form.InboundIds); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) unassignInbounds(c *gin.Context) {
	var form struct {
		ResellerId int   `json:"resellerId" form:"resellerId"`
		InboundIds []int `json:"inboundIds" form:"inboundIds"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.UnassignInbounds(form.ResellerId, form.InboundIds); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) setInbounds(c *gin.Context) {
	var form struct {
		ResellerId int   `json:"resellerId" form:"resellerId"`
		InboundIds []int `json:"inboundIds" form:"inboundIds"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.SetInbounds(form.ResellerId, form.InboundIds); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) assignClient(c *gin.Context) {
	var form struct {
		ResellerId int    `json:"resellerId" form:"resellerId"`
		Email      string `json:"email" form:"email"`
	}
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.AssignClient(form.ResellerId, form.Email); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) unassignClient(c *gin.Context) {
	var form struct {
		ResellerId int    `json:"resellerId" form:"resellerId"`
		Email      string `json:"email" form:"email"`
	}
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.UnassignClient(form.ResellerId, form.Email); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) assignClients(c *gin.Context) {
	var form struct {
		ResellerId int      `json:"resellerId" form:"resellerId"`
		Emails     []string `json:"emails" form:"emails"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.AssignClients(form.ResellerId, form.Emails); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) unassignClients(c *gin.Context) {
	var form struct {
		ResellerId int      `json:"resellerId" form:"resellerId"`
		Emails     []string `json:"emails" form:"emails"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	if err := a.resellerService.UnassignClients(form.ResellerId, form.Emails); err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, nil, nil)
}

func (a *ResellerController) balance(c *gin.Context) {
	var form struct {
		ResellerId int     `json:"resellerId" form:"resellerId"`
		Amount     float64 `json:"amount" form:"amount"`
		Comment    string  `json:"comment" form:"comment"`
	}
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	reseller, err := a.resellerService.AdjustBalance(form.ResellerId, form.Amount, form.Comment)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	stat, err := a.resellerService.Stat(reseller)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, stat, nil)
}

func (a *ResellerController) listTickets(c *gin.Context) {
	rows, err := a.ticketService.ListForAdmin(c.Query("status"))
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ResellerController) getTicket(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "", errors.New("invalid ticket id"))
		return
	}
	t, msgs, err := a.ticketService.GetTicketWithMessages(id, 0)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, gin.H{
		"ticket":   t,
		"messages": msgs,
	}, nil)
}

func (a *ResellerController) replyTicket(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "", errors.New("invalid ticket id"))
		return
	}
	var form struct {
		Message string `json:"message"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	sender := "admin"
	if u := session.GetLoginUser(c); u != nil && u.Username != "" {
		sender = u.Username
	}
	msg, err := a.ticketService.ReplyTicket(id, "admin", sender, form.Message, 0)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, msg, nil)
}

func (a *ResellerController) closeTicket(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "", errors.New("invalid ticket id"))
		return
	}
	jsonMsg(c, "", a.ticketService.CloseTicket(id, 0))
}

func (a *ResellerController) listOrders(c *gin.Context) {
	rows, err := a.webhookService.ListOrders(200)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ResellerController) processOrder(c *gin.Context) {
	var payload service.PaymentWebhookPayload
	if err := c.ShouldBindJSON(&payload); err != nil {
		jsonMsg(c, "", err)
		return
	}
	order, err := a.webhookService.ProcessWebhook(payload)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, order, nil)
}

func (a *ResellerController) listVouchers(c *gin.Context) {
	rows, err := a.voucherService.List()
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, rows, nil)
}

func (a *ResellerController) createVoucher(c *gin.Context) {
	var form struct {
		Code      string  `json:"code"`
		Amount    float64 `json:"amount"`
		TrafficGB int64   `json:"trafficGB"`
		MaxUses   int     `json:"maxUses"`
		ExpiresAt int64   `json:"expiresAt"`
		Note      string  `json:"note"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	v, err := a.voucherService.Create(form.Code, form.Amount, form.TrafficGB, form.MaxUses, form.ExpiresAt, form.Note)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, v, nil)
}

func (a *ResellerController) deleteVoucher(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "", errors.New("invalid voucher id"))
		return
	}
	jsonMsg(c, "", a.voucherService.Delete(id))
}

// reconciliation exposes every local evidence source that can gate reseller
// operations. It is admin-only (the whole /panel/api/resellers group is behind
// the admin/API-token guards) and never changes state.
func (a *ResellerController) reconciliation(c *gin.Context) {
	jsonObj(c, service.ReadReconciliationReport(database.GetDB()), nil)
}

// reconciliationRepair archives evidence and clears only reconciliation
// markers. Superadmin is required because a wrong click can hide unapplied
// traffic evidence. Dry-run is the default and the confirmation token must
// match exactly before anything is moved.
func (a *ResellerController) reconciliationRepair(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	var options service.ReconcileOptions
	// The current SPA sends JSON explicitly. Accept URL-encoded form data too
	// so an already-cached pre-fix SPA (whose shared Axios default was form
	// encoding) cannot turn a safety repair into an opaque HTTP 400. Both
	// bindings retain the same confirmation-token and dry-run safeguards below.
	if err := c.ShouldBind(&options); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid reconciliation request; send a JSON or URL-encoded form object"})
		return
	}
	result, err := service.ReconcileCounterIncidents(database.GetDB(), options)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, result, nil)
}

// HandlePublicPaymentWebhook processes HMAC-SHA256 signed external payment
// gateway callbacks (POST <basePath>/api/payment/webhook).
func HandlePublicPaymentWebhook(c *gin.Context) {
	var settingSvc service.SettingService
	secretBytes, err := settingSvc.GetSecret()
	secret := string(secretBytes)
	if err != nil || secret == "" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "msg": "webhook secret not available"})
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid body"})
		return
	}
	sig := c.GetHeader("X-Phoenix-Signature")
	if !service.VerifyPaymentWebhookHMAC(rawBody, sig, secret) {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "msg": "invalid webhook HMAC signature"})
		return
	}
	var payload service.PaymentWebhookPayload
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid JSON payload"})
		return
	}
	var svc service.PaymentWebhookService
	order, err := svc.ProcessWebhook(payload)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": order})
}
