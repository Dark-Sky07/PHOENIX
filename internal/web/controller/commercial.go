package controller

import (
	"net/http"
	"strconv"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/gin-gonic/gin"
)

// CommercialController is the administrator-only control plane for curated
// customer products, fulfillment review, closed notifier adapters, and signed
// declarative addons. Every mutation requires an interactive superadmin: API
// tokens and resellers may neither install addons nor handle provider secrets.
type CommercialController struct {
	shop     service.ShopProductService
	notifier service.NotifierService
	addons   service.AddonCatalogService
	support  service.CustomerSupportService
}

func NewCommercialController(g *gin.RouterGroup) *CommercialController {
	a := &CommercialController{}
	g.GET("/products", a.products)
	g.POST("/products", a.createProduct)
	g.POST("/products/:id", a.updateProduct)
	g.GET("/orders", a.orders)
	g.GET("/fulfillment/issues", a.fulfillmentIssues)
	g.GET("/notifier/providers", a.providers)
	g.POST("/notifier/providers/:channel", a.configureProvider)
	g.GET("/addons/publishers", a.publishers)
	g.POST("/addons/publishers", a.addPublisher)
	g.POST("/addons/publishers/:id/enabled", a.setPublisherEnabled)
	g.GET("/addons/releases", a.releases)
	g.POST("/addons/releases", a.publishRelease)
	g.GET("/addons/installations", a.installations)
	g.POST("/addons/releases/:id/installation", a.setInstallation)
	g.GET("/support", a.listSupport)
	g.GET("/support/:id", a.getSupport)
	g.POST("/support/:id/reply", a.replySupport)
	g.POST("/support/:id/close", a.closeSupport)
	return a
}

func commercialID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid commercial resource ID"})
		return 0, false
	}
	return id, true
}

func (a *CommercialController) products(c *gin.Context) {
	rows, err := a.shop.Catalog(false)
	jsonObj(c, rows, err)
}
func (a *CommercialController) createProduct(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	var row model.ShopProduct
	if err := c.ShouldBindJSON(&row); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid product"})
		return
	}
	created, err := a.shop.Create(&row)
	jsonObj(c, created, err)
}
func (a *CommercialController) updateProduct(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	id, ok := commercialID(c)
	if !ok {
		return
	}
	var row model.ShopProduct
	if err := c.ShouldBindJSON(&row); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid product"})
		return
	}
	updated, err := a.shop.Update(id, &row)
	jsonObj(c, updated, err)
}
func (a *CommercialController) orders(c *gin.Context) {
	rows, err := a.shop.ListAdminOrders(200, false)
	jsonObj(c, rows, err)
}
func (a *CommercialController) fulfillmentIssues(c *gin.Context) {
	rows, err := a.shop.ListAdminOrders(200, true)
	jsonObj(c, rows, err)
}
func (a *CommercialController) providers(c *gin.Context) {
	rows, err := a.notifier.ListProviders()
	jsonObj(c, rows, err)
}
func (a *CommercialController) configureProvider(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	var config service.NotificationProviderConfig
	if err := c.ShouldBindJSON(&config); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid notifier provider configuration"})
		return
	}
	row, err := a.notifier.ConfigureProvider(c.Param("channel"), config)
	jsonObj(c, row, err)
}
func (a *CommercialController) publishers(c *gin.Context) {
	rows, err := a.addons.ListPublishers()
	jsonObj(c, rows, err)
}
func (a *CommercialController) addPublisher(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	var form struct {
		KeyID     string `json:"keyId"`
		Name      string `json:"name"`
		PublicKey string `json:"publicKey"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid addon publisher"})
		return
	}
	row, err := a.addons.AddPublisher(form.KeyID, form.Name, form.PublicKey)
	jsonObj(c, row, err)
}
func (a *CommercialController) setPublisherEnabled(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	id, ok := commercialID(c)
	if !ok {
		return
	}
	var form struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid addon publisher state"})
		return
	}
	jsonMsg(c, "", a.addons.SetPublisherEnabled(id, form.Enabled))
}
func (a *CommercialController) releases(c *gin.Context) {
	rows, err := a.addons.ListReleases()
	jsonObj(c, rows, err)
}
func (a *CommercialController) publishRelease(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	var form struct {
		PublisherID int    `json:"publisherId"`
		Manifest    string `json:"manifest"`
		Signature   string `json:"signature"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid addon release"})
		return
	}
	row, err := a.addons.Publish(form.PublisherID, form.Manifest, form.Signature)
	jsonObj(c, row, err)
}
func (a *CommercialController) installations(c *gin.Context) {
	rows, err := a.addons.ListInstallations()
	jsonObj(c, rows, err)
}
func (a *CommercialController) setInstallation(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	id, ok := commercialID(c)
	if !ok {
		return
	}
	var form struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid addon installation state"})
		return
	}
	row, err := a.addons.SetInstallation(id, form.Enabled)
	jsonObj(c, row, err)
}

func (a *CommercialController) listSupport(c *gin.Context) {
	rows, err := a.support.ListAdmin(200)
	jsonObj(c, rows, err)
}

// getSupport exposes a single complete customer conversation only to an
// interactive superadmin. Listing thread metadata does not reveal message
// contents; this narrower read is required before an operator can reply.
func (a *CommercialController) getSupport(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	id, ok := commercialID(c)
	if !ok {
		return
	}
	row, err := a.support.GetAdmin(id)
	jsonObj(c, row, err)
}

func (a *CommercialController) replySupport(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	id, ok := commercialID(c)
	if !ok {
		return
	}
	var form struct {
		Message string `json:"message"`
	}
	if err := c.ShouldBindJSON(&form); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": "invalid support reply"})
		return
	}
	row, err := a.support.ReplyAdmin(id, form.Message)
	jsonObj(c, row, err)
}
func (a *CommercialController) closeSupport(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	id, ok := commercialID(c)
	if !ok {
		return
	}
	jsonMsg(c, "", a.support.CloseAdmin(id))
}
