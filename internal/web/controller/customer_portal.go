package controller

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
)

const (
	customerPortalCookie            = "phoenix_customer"
	customerPortalLoginLimiterScope = "customer-portal-login:"
	customerPortalRegisterScope     = "customer-portal-registration"
)

// Public portal credentials are intentionally isolated from administrator and
// reseller authentication, but they still invoke bcrypt and create durable
// sessions. Use the same database-backed limiter semantics as the panel login
// so anonymous requests cannot turn either endpoint into a password-hash DoS.
var defaultCustomerPortalLimiter = newLoginLimiter(loginLimitMaxFailures, loginLimitWindow, loginLimitCooldown)

// CustomerPortalController owns the intentionally separate public customer
// boundary. It must never be mounted under /panel/api or use an administrator
// cookie/session.
type CustomerPortalController struct {
	portal   service.CustomerPortalService
	shop     service.ShopProductService
	notifier service.NotifierService
}

func NewCustomerPortalController(g *gin.RouterGroup) *CustomerPortalController {
	a := &CustomerPortalController{}
	g.GET("/api/portal/catalog", a.catalog)
	g.POST("/api/portal/register", a.register)
	g.POST("/api/portal/login", a.login)
	g.GET("/api/portal/me", a.me)
	g.POST("/api/portal/orders", a.createOrder)
	g.GET("/api/portal/orders", a.listOrders)
	g.GET("/api/portal/receipts", a.listReceipts)
	g.GET("/api/portal/services", a.listServices)
	g.GET("/api/portal/services/:id/links", a.serviceLinks)
	g.GET("/api/portal/notifications/endpoints", a.listNotificationEndpoints)
	g.POST("/api/portal/notifications/endpoints", a.addNotificationEndpoint)
	g.POST("/api/portal/notifications/endpoints/:id/verify", a.verifyNotificationEndpoint)
	g.POST("/api/portal/notifications/endpoints/:id/delete", a.deleteNotificationEndpoint)
	g.GET("/api/portal/notifications/deliveries", a.listNotificationDeliveries)
	g.GET("/api/portal/support", a.listSupport)
	g.POST("/api/portal/support", a.createSupport)
	g.GET("/api/portal/support/:id", a.getSupport)
	g.POST("/api/portal/support/:id/reply", a.replySupport)
	g.POST("/api/portal/logout", a.logout)
	return a
}

type customerCredentialsForm struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (a *CustomerPortalController) catalog(c *gin.Context) {
	rows, err := a.shop.Catalog(true)
	jsonObj(c, rows, err)
}

func (a *CustomerPortalController) register(c *gin.Context) {
	remoteIP := getRemoteIp(c)
	if _, allowed := defaultCustomerPortalLimiter.allow(remoteIP, customerPortalRegisterScope); !allowed {
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "msg": "too many registration attempts; please try again later"})
		return
	}
	var form customerCredentialsForm
	if err := c.ShouldBindJSON(&form); err != nil {
		defaultCustomerPortalLimiter.registerFailure(remoteIP, customerPortalRegisterScope)
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid registration request"})
		return
	}
	account, err := a.portal.Register(form.Email, form.Password)
	if err != nil {
		defaultCustomerPortalLimiter.registerFailure(remoteIP, customerPortalRegisterScope)
		// A duplicate account must not become a public account-enumeration
		// oracle. Authentication remains the place to prove ownership.
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "registration could not be completed"})
		return
	}
	defaultCustomerPortalLimiter.registerSuccess(remoteIP, customerPortalRegisterScope)
	credentials, err := a.portalSession(c, account)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "msg": "could not create customer session"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "obj": customerPortalView(account, credentials.CSRF)})
}

func (a *CustomerPortalController) login(c *gin.Context) {
	var form customerCredentialsForm
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid login request"})
		return
	}
	remoteIP := getRemoteIp(c)
	limitKey := customerPortalLoginLimiterScope + strings.ToLower(strings.TrimSpace(form.Email))
	if _, allowed := defaultCustomerPortalLimiter.allow(remoteIP, limitKey); !allowed {
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "msg": "too many login attempts; please try again later"})
		return
	}
	account, credentials, err := a.portal.Authenticate(form.Email, form.Password, remoteIP, c.Request.UserAgent())
	if err != nil {
		defaultCustomerPortalLimiter.registerFailure(remoteIP, limitKey)
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "msg": "invalid email or password"})
		return
	}
	defaultCustomerPortalLimiter.registerSuccess(remoteIP, limitKey)
	a.setPortalCookie(c, credentials.Token)
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": customerPortalView(account, credentials.CSRF)})
}

func (a *CustomerPortalController) me(c *gin.Context) {
	account, session, ok := a.session(c)
	if !ok {
		return
	}
	csrf, err := a.portal.RefreshCSRF(session)
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	jsonObj(c, customerPortalView(account, csrf), nil)
}

func (a *CustomerPortalController) createOrder(c *gin.Context) {
	account, session, ok := a.session(c)
	if !ok || !a.sameOriginCSRF(c, session) {
		return
	}
	var form struct {
		ProductID int `json:"productId"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid shop order request"})
		return
	}
	order, err := a.shop.CreateOrder(account.ID, form.ProductID)
	jsonObj(c, order, err)
}

func (a *CustomerPortalController) listOrders(c *gin.Context) {
	account, _, ok := a.session(c)
	if !ok {
		return
	}
	orders, err := a.shop.ListOrders(account.ID, 50)
	jsonObj(c, orders, err)
}

func (a *CustomerPortalController) listReceipts(c *gin.Context) {
	account, _, ok := a.session(c)
	if !ok {
		return
	}
	rows, err := a.shop.ListCustomerReceipts(account.ID)
	jsonObj(c, rows, err)
}

func (a *CustomerPortalController) listServices(c *gin.Context) {
	account, _, ok := a.session(c)
	if !ok {
		return
	}
	rows, err := a.shop.ListCustomerServices(account.ID)
	jsonObj(c, rows, err)
}

func (a *CustomerPortalController) serviceLinks(c *gin.Context) {
	account, _, ok := a.session(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid customer service"})
		return
	}
	links, err := a.shop.CustomerServiceLinks(account.ID, id, resolveHost(c))
	jsonObj(c, links, err)
}

func (a *CustomerPortalController) listNotificationEndpoints(c *gin.Context) {
	account, _, ok := a.session(c)
	if !ok {
		return
	}
	rows, err := a.notifier.ListEndpoints(account.ID)
	jsonObj(c, rows, err)
}

func (a *CustomerPortalController) addNotificationEndpoint(c *gin.Context) {
	account, session, ok := a.session(c)
	if !ok || !a.sameOriginCSRF(c, session) {
		return
	}
	var form struct {
		Channel string `json:"channel"`
		Address string `json:"address"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid notification destination"})
		return
	}
	row, err := a.notifier.AddEndpoint(account.ID, form.Channel, form.Address)
	jsonObj(c, row, err)
}

func (a *CustomerPortalController) verifyNotificationEndpoint(c *gin.Context) {
	account, session, ok := a.session(c)
	if !ok || !a.sameOriginCSRF(c, session) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid notification destination"})
		return
	}
	var form struct {
		Code string `json:"code"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid notification verification"})
		return
	}
	jsonMsg(c, "", a.notifier.VerifyEndpoint(account.ID, id, form.Code))
}

func (a *CustomerPortalController) deleteNotificationEndpoint(c *gin.Context) {
	account, session, ok := a.session(c)
	if !ok || !a.sameOriginCSRF(c, session) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid notification destination"})
		return
	}
	jsonMsg(c, "", a.notifier.DeleteEndpoint(account.ID, id))
}

func (a *CustomerPortalController) listNotificationDeliveries(c *gin.Context) {
	account, _, ok := a.session(c)
	if !ok {
		return
	}
	rows, err := a.notifier.ListDeliveries(account.ID, 50)
	jsonObj(c, rows, err)
}

func (a *CustomerPortalController) listSupport(c *gin.Context) {
	account, _, ok := a.session(c)
	if !ok {
		return
	}
	rows, err := (service.CustomerSupportService{}).List(account.ID)
	jsonObj(c, rows, err)
}
func (a *CustomerPortalController) createSupport(c *gin.Context) {
	account, session, ok := a.session(c)
	if !ok || !a.sameOriginCSRF(c, session) {
		return
	}
	var form struct {
		Subject string `json:"subject"`
		Message string `json:"message"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid support request"})
		return
	}
	row, err := (service.CustomerSupportService{}).Create(account.ID, form.Subject, form.Message)
	jsonObj(c, row, err)
}
func (a *CustomerPortalController) getSupport(c *gin.Context) {
	account, _, ok := a.session(c)
	if !ok {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid support ticket"})
		return
	}
	row, err := (service.CustomerSupportService{}).Get(account.ID, id)
	jsonObj(c, row, err)
}
func (a *CustomerPortalController) replySupport(c *gin.Context) {
	account, session, ok := a.session(c)
	if !ok || !a.sameOriginCSRF(c, session) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid support ticket"})
		return
	}
	var form struct {
		Message string `json:"message"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid support reply"})
		return
	}
	row, err := (service.CustomerSupportService{}).ReplyCustomer(account.ID, id, form.Message)
	jsonObj(c, row, err)
}

func (a *CustomerPortalController) logout(c *gin.Context) {
	account, session, ok := a.session(c)
	if !ok || account == nil || !a.sameOriginCSRF(c, session) {
		return
	}
	cookie, _ := c.Cookie(customerPortalCookie)
	a.portal.Logout(cookie)
	a.clearPortalCookie(c)
	jsonObj(c, nil, nil)
}

func (a *CustomerPortalController) portalSession(c *gin.Context, account *model.CustomerAccount) (*service.CustomerSessionCredentials, error) {
	credentials, err := a.portal.CreateSession(account, getRemoteIp(c), c.Request.UserAgent())
	if err != nil {
		return nil, err
	}
	a.setPortalCookie(c, credentials.Token)
	return credentials, nil
}

func (a *CustomerPortalController) session(c *gin.Context) (*model.CustomerAccount, *model.CustomerSession, bool) {
	token, err := c.Cookie(customerPortalCookie)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "msg": "customer login required"})
		return nil, nil, false
	}
	account, session, err := a.portal.LookupSession(token)
	if err != nil || account == nil || session == nil {
		a.clearPortalCookie(c)
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "msg": "customer login required"})
		return nil, nil, false
	}
	return account, session, true
}

func (a *CustomerPortalController) sameOriginCSRF(c *gin.Context, session *model.CustomerSession) bool {
	origin := strings.TrimSpace(c.GetHeader("Origin"))
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, c.Request.Host) {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "msg": "cross-origin customer request rejected"})
			return false
		}
	}
	if !a.portal.VerifyCSRF(session, c.GetHeader("X-Phoenix-Customer-CSRF")) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "msg": "customer CSRF proof required"})
		return false
	}
	return true
}

func (a *CustomerPortalController) setPortalCookie(c *gin.Context, token string) {
	path := c.GetString("base_path")
	if path == "" {
		path = "/"
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: customerPortalCookie, Value: token, Path: path, MaxAge: int((30 * 24 * time.Hour).Seconds()), HttpOnly: true, Secure: c.Request.TLS != nil, SameSite: http.SameSiteStrictMode})
}

func (a *CustomerPortalController) clearPortalCookie(c *gin.Context) {
	path := c.GetString("base_path")
	if path == "" {
		path = "/"
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: customerPortalCookie, Value: "", Path: path, MaxAge: -1, Expires: time.Unix(0, 0), HttpOnly: true, Secure: c.Request.TLS != nil, SameSite: http.SameSiteStrictMode})
}

func customerPortalView(account *model.CustomerAccount, csrf string) gin.H {
	return gin.H{"id": account.ID, "email": account.Email, "state": account.State, "emailVerifiedAt": account.EmailVerifiedAt, "csrfToken": csrf}
}
