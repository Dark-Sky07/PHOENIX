package controller

import (
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/smartdns"
	"github.com/Dark-Sky07/phoenix/internal/web/service"

	"github.com/gin-gonic/gin"
)

// SmartDnsController serves /panel/api/smart-dns/* endpoints.
type SmartDnsController struct {
	svc service.SmartDnsService
}

// NewSmartDnsController registers all Smart DNS management routes.
func NewSmartDnsController(g *gin.RouterGroup) *SmartDnsController {
	c := &SmartDnsController{}
	g.GET("/status", c.status)
	g.GET("/config", c.getConfig)
	g.POST("/config", c.saveConfig)
	g.GET("/packs", c.listPacks)
	g.POST("/packs/toggle", c.togglePack)
	g.POST("/custom", c.addCustom)
	g.POST("/custom/remove", c.removeCustom)
	g.POST("/upload", c.uploadDomains)
	g.POST("/external/reload", c.reloadExternal)
	g.POST("/test", c.testDomain)
	g.POST("/clients", c.addClient)
	g.POST("/clients/toggle", c.toggleClient)
	g.POST("/clients/delete", c.deleteClient)
	g.GET("/clients/:id/mobileconfig", c.downloadMobileConfig)
	g.POST("/whitelist", c.updateWhitelist)
	g.GET("/relay-script", c.relayScript)
	return c
}

// HandlePublicDoH handles public RFC 8484 DoH requests authenticated by per-client token.
func HandlePublicDoH(c *gin.Context) {
	token := c.Param("token")
	smartdns.DefaultManager.HandleDoH(c.Writer, c.Request, token)
}

// HandlePublicDDNS updates a client's dynamic IPv4/IPv6 whitelist entry for UDP/53 & DoT fallback.
func HandlePublicDDNS(c *gin.Context) {
	token := c.Param("token")
	rawIP := c.Query("ip")
	remoteIP := c.ClientIP()
	res, status, err := smartdns.DefaultManager.UpdateClientDDNS(token, rawIP, remoteIP)
	if err != nil {
		c.JSON(status, gin.H{"ok": false, "error": err.Error()})
		return
	}
	var svc service.SmartDnsService
	_ = svc.PersistClientDDNS(token, res.IP, res.UpdatedAt)
	c.JSON(http.StatusOK, res)
}

func (a *SmartDnsController) status(c *gin.Context) {
	jsonObj(c, smartdns.DefaultManager.Stats(), nil)
}

func (a *SmartDnsController) getConfig(c *gin.Context) {
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	jsonObj(c, cfg, nil)
}

func (a *SmartDnsController) saveConfig(c *gin.Context) {
	var cfg smartdns.Config
	if err := c.ShouldBindJSON(&cfg); err != nil {
		jsonMsg(c, "invalid smart dns config", err)
		return
	}
	saved, err := a.svc.SaveConfig(cfg)
	if err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, saved, nil)
}

func (a *SmartDnsController) listPacks(c *gin.Context) {
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	jsonObj(c, smartdns.BuildPackInfos(cfg.EnabledPacks), nil)
}

func (a *SmartDnsController) togglePack(c *gin.Context) {
	var req struct {
		ID      string `json:"id" binding:"required"`
		Enabled bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, "invalid pack request", err)
		return
	}
	if _, ok := smartdns.PackByID(strings.ToLower(strings.TrimSpace(req.ID))); !ok {
		pureJsonMsg(c, http.StatusBadRequest, false, "unknown pack id")
		return
	}
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.ID))
	next := make([]string, 0, len(cfg.EnabledPacks)+1)
	for _, existing := range cfg.EnabledPacks {
		if existing != id {
			next = append(next, existing)
		}
	}
	if req.Enabled {
		next = append(next, id)
	}
	cfg.EnabledPacks = next
	saved, err := a.svc.SaveConfig(cfg)
	if err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, smartdns.BuildPackInfos(saved.EnabledPacks), nil)
}

func (a *SmartDnsController) addCustom(c *gin.Context) {
	var req struct {
		Domain  string   `json:"domain"`
		Domains []string `json:"domains"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, "invalid domain request", err)
		return
	}
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	if req.Domain != "" {
		cfg.CustomDomains = append(cfg.CustomDomains, smartdns.ParseDomainList(req.Domain)...)
	}
	if len(req.Domains) > 0 {
		cfg.CustomDomains = append(cfg.CustomDomains, req.Domains...)
	}
	saved, err := a.svc.SaveConfig(cfg)
	if err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, saved.CustomDomains, nil)
}

func (a *SmartDnsController) removeCustom(c *gin.Context) {
	var req struct {
		Domain string `json:"domain" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, "invalid domain request", err)
		return
	}
	target := smartdns.NormalizeDomain(req.Domain)
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	nextCustom := make([]string, 0, len(cfg.CustomDomains))
	for _, d := range cfg.CustomDomains {
		if d != target {
			nextCustom = append(nextCustom, d)
		}
	}
	nextUploaded := make([]string, 0, len(cfg.UploadedDomains))
	for _, d := range cfg.UploadedDomains {
		if d != target {
			nextUploaded = append(nextUploaded, d)
		}
	}
	cfg.CustomDomains = nextCustom
	cfg.UploadedDomains = nextUploaded
	saved, err := a.svc.SaveConfig(cfg)
	if err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, gin.H{
		"customDomains":   saved.CustomDomains,
		"uploadedDomains": saved.UploadedDomains,
	}, nil)
}

func (a *SmartDnsController) uploadDomains(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		pureJsonMsg(c, http.StatusBadRequest, false, "missing file upload")
		return
	}
	if file.Size > 2*1024*1024 {
		pureJsonMsg(c, http.StatusBadRequest, false, "file too large (max 2MB)")
		return
	}
	f, err := file.Open()
	if err != nil {
		jsonMsg(c, "failed to open uploaded file", err)
		return
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, 2*1024*1024))
	if err != nil {
		jsonMsg(c, "failed to read uploaded file", err)
		return
	}
	parsed := smartdns.ParseDomainList(string(body))
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	replace := c.PostForm("mode") == "replace"
	if replace {
		cfg.UploadedDomains = parsed
	} else {
		cfg.UploadedDomains = append(cfg.UploadedDomains, parsed...)
	}
	saved, err := a.svc.SaveConfig(cfg)
	if err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, gin.H{
		"imported":        len(parsed),
		"uploadedDomains": saved.UploadedDomains,
	}, nil)
}

func (a *SmartDnsController) reloadExternal(c *gin.Context) {
	var req struct {
		URL string `json:"url"`
	}
	_ = c.ShouldBindJSON(&req)
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	targetURL := strings.TrimSpace(req.URL)
	if targetURL == "" {
		targetURL = cfg.ExternalListURL
	}
	if targetURL == "" {
		pureJsonMsg(c, http.StatusBadRequest, false, "external list URL is empty")
		return
	}
	domains, err := smartdns.FetchExternalList(c.Request.Context(), targetURL)
	if err != nil {
		jsonMsg(c, "failed to fetch external list", err)
		return
	}
	cfg.ExternalListURL = targetURL
	cfg.ExternalDomains = domains
	cfg.ExternalUpdatedAt = time.Now().UnixMilli()
	saved, err := a.svc.SaveConfig(cfg)
	if err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, gin.H{
		"count":             len(saved.ExternalDomains),
		"externalListUrl":   saved.ExternalListURL,
		"externalUpdatedAt": saved.ExternalUpdatedAt,
	}, nil)
}

func (a *SmartDnsController) testDomain(c *gin.Context) {
	var req struct {
		Host string `json:"host" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, "invalid domain", err)
		return
	}
	jsonObj(c, smartdns.DefaultManager.TestDomain(req.Host), nil)
}

func (a *SmartDnsController) addClient(c *gin.Context) {
	var req struct {
		Name      string `json:"name"`
		ExpiresAt int64  `json:"expiresAt"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, "invalid client request", err)
		return
	}
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Client"
	}
	entry := smartdns.ClientEntry{
		Token:     smartdns.GenerateToken(),
		Name:      name,
		Enabled:   true,
		ExpiresAt: req.ExpiresAt,
	}
	cfg.Clients = append(cfg.Clients, entry)
	if _, err := a.svc.SaveConfig(cfg); err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, entry, nil)
}

func (a *SmartDnsController) toggleClient(c *gin.Context) {
	var req struct {
		Token   string `json:"token" binding:"required"`
		Enabled bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, "invalid client toggle", err)
		return
	}
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	found := false
	for i := range cfg.Clients {
		if cfg.Clients[i].Token == req.Token {
			cfg.Clients[i].Enabled = req.Enabled
			found = true
			break
		}
	}
	if !found {
		pureJsonMsg(c, http.StatusNotFound, false, "client token not found")
		return
	}
	if _, err := a.svc.SaveConfig(cfg); err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, smartdns.DefaultManager.Stats().Clients, nil)
}

func (a *SmartDnsController) deleteClient(c *gin.Context) {
	var req struct {
		Token string `json:"token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, "invalid client delete", err)
		return
	}
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	next := make([]smartdns.ClientEntry, 0, len(cfg.Clients))
	for _, cl := range cfg.Clients {
		if cl.Token != req.Token {
			next = append(next, cl)
		}
	}
	cfg.Clients = next
	if _, err := a.svc.SaveConfig(cfg); err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, smartdns.DefaultManager.Stats().Clients, nil)
}

func (a *SmartDnsController) updateWhitelist(c *gin.Context) {
	var req struct {
		IPWhitelist []string `json:"ipWhitelist"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, "invalid whitelist", err)
		return
	}
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	cfg.IPWhitelist = req.IPWhitelist
	saved, err := a.svc.SaveConfig(cfg)
	if err != nil {
		jsonMsg(c, "smart dns reload failed", err)
		return
	}
	jsonObj(c, saved.IPWhitelist, nil)
}

func (a *SmartDnsController) downloadMobileConfig(c *gin.Context) {
	token := strings.TrimSpace(c.Param("id"))
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	var target *smartdns.ClientEntry
	for i := range cfg.Clients {
		if cfg.Clients[i].Token == token {
			target = &cfg.Clients[i]
			break
		}
	}
	if target == nil {
		pureJsonMsg(c, http.StatusNotFound, false, "client token not found")
		return
	}
	scheme := "https"
	if proto := strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")); proto != "" {
		scheme = strings.Split(proto, ",")[0]
	} else if c.Request.TLS == nil {
		scheme = "http"
	}
	fallbackOrigin := scheme + "://" + c.Request.Host
	payload, filename, err := smartdns.GenerateMobileConfig(&cfg, *target, fallbackOrigin)
	if err != nil {
		pureJsonMsg(c, http.StatusBadRequest, false, err.Error())
		return
	}
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Data(http.StatusOK, "application/x-apple-aspen-config", payload)
}

func (a *SmartDnsController) relayScript(c *gin.Context) {
	cfg, err := a.svc.GetConfig()
	if err != nil {
		jsonMsg(c, "smart dns config load failed", err)
		return
	}
	jsonObj(c, gin.H{"script": smartdns.GenerateIranRelayScript(&cfg)}, nil)
}
