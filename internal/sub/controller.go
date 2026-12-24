package sub

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/gin-gonic/gin"
)

// writeSubError translates a service-layer result into an HTTP response.
// A nil error with no rows means the subId doesn't match anything (deleted
// client, never-existed id) and becomes 404. A real error becomes 500. No
// body — VPN clients only look at the status.
func writeSubError(c *gin.Context, err error) {
	if err == nil {
		c.Status(http.StatusNotFound)
		return
	}
	c.Status(http.StatusInternalServerError)
}

// requestHwid extracts the client-device identifier from a subscription
// request: `?hwid=` query parameter first (what apps append), then the
// `X-Hwid` / `Hwid` headers. Empty string means the client sent none.
func requestHwid(c *gin.Context) string {
	if v := strings.TrimSpace(c.Query("hwid")); v != "" {
		return v
	}
	if v := strings.TrimSpace(c.GetHeader("X-Hwid")); v != "" {
		return v
	}
	return strings.TrimSpace(c.GetHeader("Hwid"))
}

// enforceDeviceLimit gates a subscription request on per-client HWID limits.
// Returns false (and writes 403) when the device is not allowed. Requests
// without a HWID always pass — enforcement is opt-in per client via
// limitDevice and per device via the HWID the app sends.
func (a *SUBController) enforceDeviceLimit(c *gin.Context, subId string) bool {
	hwid := requestHwid(c)
	if hwid == "" {
		return true
	}
	err := a.subService.EnforceDeviceLimit(subId, hwid, c.ClientIP(), c.Request.UserAgent())
	if err == nil {
		return true
	}
	if errors.Is(err, service.ErrDeviceBanned) {
		c.Header("Subscription-Status", "device_banned=true")
		c.String(http.StatusForbidden, "device banned")
		return false
	}
	if errors.Is(err, service.ErrDeviceLimitReached) {
		c.Header("Subscription-Status", "device_limit_reached=true")
		c.String(http.StatusForbidden, "device limit reached")
		return false
	}
	logger.Warning("sub: device registration failed:", err)
	return true
}

// cachedSubTemplate holds a parsed custom subscription template together with
// the modification time of the file it was parsed from, so the cache can be
// invalidated when an admin edits the template on disk.
type cachedSubTemplate struct {
	tmpl    *template.Template
	modTime time.Time
}

// SUBController handles HTTP requests for subscription links and JSON configurations.
type SUBController struct {
	// stateMu serializes subscription requests. The underlying SubService is a
	// single shared instance whose per-request state (resolved host, node map,
	// remark settings) is rewritten by PrepareForRequest at the start of every
	// request. Without the lock, two concurrent subscription fetches race on
	// those fields: links can be generated with the other requester's host,
	// and a concurrent map read/write on the node map fatals the whole panel
	// (an unrecoverable runtime crash, not a recoverable panic). Subscription
	// requests are short DB-backed reads, so serializing them is cheap.
	stateMu sync.Mutex

	subTitle         string
	subSupportUrl    string
	subProfileUrl    string
	subAnnounce      string
	subEnableRouting bool
	subRoutingRules  string
	subPath          string
	subJsonPath      string
	subClashPath     string
	subSingboxPath   string
	subOutlinePath   string
	jsonEnabled      bool
	clashEnabled     bool
	singboxEnabled   bool
	outlineEnabled   bool
	subEncrypt       bool
	updateInterval   string

	subService        *SubService
	subJsonService    *SubJsonService
	subClashService   *SubClashService
	subSingboxService *SubSingboxService
	subOutlineService *SubOutlineService
	settingService    service.SettingService

	subTemplateMu    sync.RWMutex
	subTemplateCache map[string]*cachedSubTemplate
}

// NewSUBController creates a new subscription controller with the given configuration.
func NewSUBController(
	g *gin.RouterGroup,
	subPath string,
	jsonPath string,
	clashPath string,
	singboxPath string,
	outlinePath string,
	jsonEnabled bool,
	clashEnabled bool,
	singboxEnabled bool,
	outlineEnabled bool,
	encrypt bool,
	showInfo bool,
	rModel string,
	update string,
	jsonMux string,
	jsonRules string,
	jsonFinalMask string,
	clashEnableRouting bool,
	clashRules string,
	subTitle string,
	subSupportUrl string,
	subProfileUrl string,
	subAnnounce string,
	subEnableRouting bool,
	subRoutingRules string,
) *SUBController {
	sub := NewSubService(showInfo, rModel)
	a := &SUBController{
		subTitle:         subTitle,
		subSupportUrl:    subSupportUrl,
		subProfileUrl:    subProfileUrl,
		subAnnounce:      subAnnounce,
		subEnableRouting: subEnableRouting,
		subRoutingRules:  subRoutingRules,
		subPath:          subPath,
		subJsonPath:      jsonPath,
		subClashPath:     clashPath,
		subSingboxPath:   singboxPath,
		subOutlinePath:   outlinePath,
		jsonEnabled:      jsonEnabled,
		clashEnabled:     clashEnabled,
		singboxEnabled:   singboxEnabled,
		outlineEnabled:   outlineEnabled,
		subEncrypt:       encrypt,
		updateInterval:   update,

		subService:        sub,
		subJsonService:    NewSubJsonService(jsonMux, jsonRules, jsonFinalMask, sub),
		subClashService:   NewSubClashService(clashEnableRouting, clashRules, sub),
		subSingboxService: NewSubSingboxService(sub),
		subOutlineService: NewSubOutlineService(sub),

		subTemplateCache: map[string]*cachedSubTemplate{},
	}
	a.initRouter(g)
	return a
}

// initRouter registers HTTP routes for subscription links and JSON endpoints
// on the provided router group.
func (a *SUBController) initRouter(g *gin.RouterGroup) {
	gLink := g.Group(a.subPath)
	gLink.GET(":subid/openvpn", a.subOpenvpn)
	gLink.GET(":subid", a.subs)
	gLink.HEAD(":subid", a.subs)
	if a.jsonEnabled {
		gJson := g.Group(a.subJsonPath)
		gJson.GET(":subid", a.subJsons)
		gJson.HEAD(":subid", a.subJsons)
	}
	if a.clashEnabled {
		gClash := g.Group(a.subClashPath)
		gClash.GET(":subid", a.subClashs)
		gClash.HEAD(":subid", a.subClashs)
	}
	if a.singboxEnabled {
		gSingbox := g.Group(a.subSingboxPath)
		gSingbox.GET(":subid", a.subSingboxs)
		gSingbox.HEAD(":subid", a.subSingboxs)
	}
	if a.outlineEnabled {
		gOutline := g.Group(a.subOutlinePath)
		gOutline.GET(":subid", a.subOutlines)
		gOutline.HEAD(":subid", a.subOutlines)
	}
}

// subOpenvpn serves the subscription owner's per-client OpenVPN profile
// (.ovpn) as a file download. OpenVPN inbounds are daemon-served and emit no
// share link, so the sub info page links here instead. Authenticated like the
// rest of the sub surface — by possession of the subId.
func (a *SUBController) subOpenvpn(c *gin.Context) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	subId := c.Param("subid")
	_, host, _, _ := a.subService.ResolveRequest(c)
	emails, err := a.subService.GetOpenvpnEmailsBySubId(subId)
	if err != nil {
		writeSubError(c, err)
		return
	}
	for _, email := range emails {
		profile, _, pErr := a.subService.GetOpenvpnProfile(host, email)
		if pErr != nil || profile == "" {
			continue
		}
		safe := strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
				r == '.', r == '_', r == '-', r == '@':
				return r
			}
			return '_'
		}, email)
		if safe == "" {
			safe = "client"
		}
		setNoCacheHeaders(c)
		a.subService.RecordSubAccess(subId, c.Request.UserAgent())
		c.Header("Content-Disposition", "attachment; filename=\""+safe+".ovpn\"")
		c.Data(http.StatusOK, "application/x-openvpn-profile", []byte(profile))
		return
	}
	writeSubError(c, nil)
}

// subs handles HTTP requests for subscription links, returning either HTML page or base64-encoded subscription data.
func (a *SUBController) subs(c *gin.Context) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	subId := c.Param("subid")
	if !a.enforceDeviceLimit(c, subId) {
		return
	}
	scheme, host, hostWithPort, hostHeader := a.subService.ResolveRequest(c)
	subs, emails, lastOnline, traffic, err := a.subService.GetSubs(subId, host)

	// A subscription that only contains daemon-served L2TP clients has no
	// Xray share link. The HTML info page is still valid and must not become a
	// 404 merely because its native parameters are not link-shaped.
	accept := c.GetHeader("Accept")
	isHTML := strings.Contains(strings.ToLower(accept), "text/html") || c.Query("html") == "1" || strings.EqualFold(c.Query("view"), "html")
	var l2tpConnections []L2TPConnection
	var l2tpErr error
	if isHTML && err == nil {
		l2tpConnections, l2tpErr = a.subService.GetL2TPConnectionsBySubId(subId, host)
		if l2tpErr != nil {
			logger.Warning("sub: unable to load L2TP connection details:", l2tpErr)
		}
	}

	if err != nil || (len(subs) == 0 && (!isHTML || l2tpErr != nil || len(l2tpConnections) == 0)) {
		writeSubError(c, err)
		return
	}
	a.subService.RecordSubAccess(subId, c.Request.UserAgent())

	if isHTML {
		// L2TP-only subscriptions do not go through GetSubs' Xray traffic
		// aggregation, so use the matching daemon clients for the info header.
		if len(subs) == 0 {
			emails = make([]string, 0, len(l2tpConnections))
			for _, connection := range l2tpConnections {
				emails = append(emails, connection.Username)
			}
			traffic, lastOnline = a.subService.AggregateTrafficByEmails(emails)
			traffic.Enable = len(emails) > 0
		}

		reseller := a.subService.ResellerForEmails(emails)
		subURL, subJsonURL, subClashURL, subSingboxURL, subOutlineURL := a.subService.BuildURLsForReseller(a.subPath, a.subJsonPath, a.subClashPath, a.subSingboxPath, a.subOutlinePath, subId, reseller)
		if !a.jsonEnabled {
			subJsonURL = ""
		}
		if !a.clashEnabled {
			subClashURL = ""
		}
		if !a.singboxEnabled {
			subSingboxURL = ""
		}
		if !a.outlineEnabled {
			subOutlineURL = ""
		}
		if len(subs) == 0 {
			// L2TP-only subscriptions have no Xray-compatible subscription
			// URL. Keep the page native-parameters-only.
			subURL, subJsonURL, subClashURL, subSingboxURL, subOutlineURL = "", "", "", "", ""
		}
		basePath, exists := c.Get("base_path")
		if !exists {
			basePath = "/"
		}
		basePathStr := basePath.(string)
		page := a.subService.BuildPageData(subId, hostHeader, traffic, lastOnline, subs, emails, subURL, subJsonURL, subClashURL, subSingboxURL, subOutlineURL, basePathStr, a.subTitle, a.subSupportUrl)
		page.L2TP = l2tpConnections
		if reseller != nil {
			page.BrandName, page.BrandLogo, page.BrandColor, page.BrandTheme = reseller.BrandName, reseller.BrandLogo, reseller.BrandColor, reseller.BrandTheme
		}
		if page.BrandName == "" {
			page.BrandName, _ = a.settingService.GetSubBrandName()
		}
		if page.BrandLogo == "" {
			page.BrandLogo, _ = a.settingService.GetSubBrandLogo()
		}
		if page.BrandColor == "" {
			page.BrandColor, _ = a.settingService.GetSubBrandColor()
		}
		if page.BrandTheme == "" {
			if theme, _ := a.settingService.GetSubBrandTheme(); theme != "" {
				page.BrandTheme = theme
			}
		}
		if ovpnEmails, oErr := a.subService.GetOpenvpnEmailsBySubId(subId); oErr == nil {
			page.Openvpn = len(ovpnEmails) > 0
		}
		a.serveSubPage(c, basePathStr, page)
		return
	}

	// Non-HTML subscription clients only understand Xray share links. Do not
	// manufacture one for a daemon-only L2TP subscription.
	if len(subs) == 0 {
		writeSubError(c, nil)
		return
	}
	result := ""
	for _, sub := range subs {
		result += sub + "\n"
	}

	// Add headers
	header := fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", traffic.Up, traffic.Down, traffic.Total, traffic.ExpiryTime/1000)
	profileUrl := a.subProfileUrl
	if profileUrl == "" {
		profileUrl = fmt.Sprintf("%s://%s%s", scheme, hostWithPort, c.Request.RequestURI)
	}
	a.ApplyCommonHeaders(c, header, a.updateInterval, a.subTitle, a.subSupportUrl, profileUrl, a.subAnnounce, a.subEnableRouting, a.subRoutingRules)

	if a.subEncrypt {
		c.String(200, base64.StdEncoding.EncodeToString([]byte(result)))
	} else {
		c.String(200, result)
	}
}

// serveSubPage renders internal/web/dist/subpage.html for the current subscription
// request. The Vite-built SPA reads window.__SUB_PAGE_DATA__ on mount —
// we inject that here, along with window.X_UI_BASE_PATH so the
// page's static asset references resolve correctly when the panel runs
// behind a URL prefix.
func (a *SUBController) serveSubPage(c *gin.Context, basePath string, page PageData) {
	var body []byte
	if diskBody, diskErr := os.ReadFile("internal/web/dist/subpage.html"); diskErr == nil {
		body = diskBody
	} else {
		readBody, err := distFS.ReadFile("dist/subpage.html")
		if err != nil {
			c.String(http.StatusInternalServerError, "missing embedded subpage")
			return
		}
		body = readBody
	}

	// Vite emits absolute asset URLs (`/assets/...`); when the panel is
	// installed under a custom URL prefix, rewrite them so the bundle
	// loads from `<basePath>assets/...` where the static handler is
	// actually mounted.
	if basePath != "/" && basePath != "" {
		body = bytes.ReplaceAll(body, []byte(`src="/assets/`), []byte(`src="`+basePath+`assets/`))
		body = bytes.ReplaceAll(body, []byte(`href="/assets/`), []byte(`href="`+basePath+`assets/`))
	}

	// JSON-marshal the view-model so the SPA can read it as a plain
	// The panel's "Calendar Type" setting decides whether the SubPage
	// renders dates in Gregorian or Jalali — surface it here so the SPA
	// can match the rest of the panel without a round-trip.
	datepicker, _ := a.settingService.GetDatepicker()
	if datepicker == "" {
		datepicker = "gregorian"
	}

	subData := map[string]any{
		"sId":           page.SId,
		"enabled":       page.Enabled,
		"openvpn":       page.Openvpn,
		"l2tp":          page.L2TP,
		"download":      page.Download,
		"upload":        page.Upload,
		"total":         page.Total,
		"used":          page.Used,
		"remained":      page.Remained,
		"expire":        page.Expire,
		"lastOnline":    page.LastOnline,
		"downloadByte":  page.DownloadByte,
		"uploadByte":    page.UploadByte,
		"totalByte":     page.TotalByte,
		"subUrl":        page.SubUrl,
		"subJsonUrl":    page.SubJsonUrl,
		"subClashUrl":   page.SubClashUrl,
		"subTitle":      page.SubTitle,
		"subSupportUrl": page.SubSupportUrl,
		"brandName":     page.BrandName,
		"brandLogo":     page.BrandLogo,
		"brandColor":    page.BrandColor,
		"brandTheme":    page.BrandTheme,
		"links":         page.Result,
		"emails":        page.Emails,
		"datepicker":    datepicker,
	}

	// When an admin has configured a custom subscription theme, render it
	// instead of the default SPA. We render into a buffer first so a template
	// that fails mid-execution can't leave a partially-written (corrupt)
	// response — on any error we log and fall through to the default page.
	if themeDir, _ := a.settingService.GetSubThemeDir(); themeDir != "" {
		if tmpl, err := a.loadSubTemplate(themeDir); err != nil {
			logger.Error("sub: custom template parse failed, using default page:", err)
		} else if tmpl == nil {
			logger.Warning("sub: subThemeDir set but no usable template found, using default page:", themeDir)
		} else {
			var buf bytes.Buffer
			if execErr := tmpl.Execute(&buf, subData); execErr != nil {
				logger.Error("sub: custom template execution failed, using default page:", execErr)
			} else {
				setNoCacheHeaders(c)
				c.Data(http.StatusOK, "text/html; charset=utf-8", buf.Bytes())
				return
			}
		}
	}

	subDataJSON, err := json.Marshal(subData)
	if err != nil {
		subDataJSON = []byte("{}")
	}

	// Defense-in-depth string-escape for the basePath embed — admin-
	// controlled but cheap to harden.
	jsEscape := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		"\n", `\n`,
		"\r", `\r`,
		"<", `<`,
		">", `>`,
		"&", `&`,
	)
	escapedBase := jsEscape.Replace(basePath)

	inject := []byte(`<link rel="manifest" href="` + escapedBase + `manifest.webmanifest"><meta name="theme-color" content="#ff5500">` +
		`<script>window.X_UI_BASE_PATH="` + escapedBase + `";` +
		`window.__SUB_PAGE_DATA__=` + string(subDataJSON) + `;</script></head>`)
	out := bytes.Replace(body, []byte("</head>"), inject, 1)

	setNoCacheHeaders(c)
	c.Data(http.StatusOK, "text/html; charset=utf-8", out)
}

// setNoCacheHeaders marks a subscription page response as non-cacheable so VPN
// clients and browsers always fetch fresh traffic/expiry data.
func setNoCacheHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
}

// loadSubTemplate returns the parsed custom subscription template located in
// themeDir, preferring sub.html over index.html. Parsed templates are cached and
// only re-parsed when the underlying file's modification time changes, so admin
// edits are picked up without paying a disk read + HTML parse on every request.
//
// It returns (nil, nil) when themeDir is not a usable directory or contains no
// template file — the caller should fall back to the default page. A non-nil
// error means a template file exists but failed to parse.
func (a *SUBController) loadSubTemplate(themeDir string) (*template.Template, error) {
	info, err := os.Stat(themeDir)
	if err != nil || !info.IsDir() {
		return nil, nil
	}

	templatePath := filepath.Join(themeDir, "index.html")
	if _, err := os.Stat(filepath.Join(themeDir, "sub.html")); err == nil {
		templatePath = filepath.Join(themeDir, "sub.html")
	}

	fi, err := os.Stat(templatePath)
	if err != nil {
		return nil, nil
	}
	modTime := fi.ModTime()

	a.subTemplateMu.RLock()
	cached := a.subTemplateCache[templatePath]
	a.subTemplateMu.RUnlock()
	if cached != nil && cached.modTime.Equal(modTime) {
		return cached.tmpl, nil
	}

	tmpl, err := template.ParseFiles(templatePath)
	if err != nil {
		return nil, err
	}

	a.subTemplateMu.Lock()
	a.subTemplateCache[templatePath] = &cachedSubTemplate{tmpl: tmpl, modTime: modTime}
	a.subTemplateMu.Unlock()
	return tmpl, nil
}

// subJsons handles HTTP requests for JSON subscription configurations.
func (a *SUBController) subJsons(c *gin.Context) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	subId := c.Param("subid")
	if !a.enforceDeviceLimit(c, subId) {
		return
	}
	scheme, host, hostWithPort, _ := a.subService.ResolveRequest(c)
	jsonSub, header, err := a.subJsonService.GetJson(subId, host)
	if err != nil || len(jsonSub) == 0 {
		writeSubError(c, err)
	} else {
		a.subService.RecordSubAccess(subId, c.Request.UserAgent())
		profileUrl := a.subProfileUrl
		if profileUrl == "" {
			profileUrl = fmt.Sprintf("%s://%s%s", scheme, hostWithPort, c.Request.RequestURI)
		}
		a.ApplyCommonHeaders(c, header, a.updateInterval, a.subTitle, a.subSupportUrl, profileUrl, a.subAnnounce, a.subEnableRouting, a.subRoutingRules)

		c.String(200, jsonSub)
	}
}

func (a *SUBController) subClashs(c *gin.Context) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	subId := c.Param("subid")
	if !a.enforceDeviceLimit(c, subId) {
		return
	}
	scheme, host, hostWithPort, _ := a.subService.ResolveRequest(c)
	clashSub, header, err := a.subClashService.GetClash(subId, host)
	if err != nil || len(clashSub) == 0 {
		writeSubError(c, err)
	} else {
		a.subService.RecordSubAccess(subId, c.Request.UserAgent())
		profileUrl := a.subProfileUrl
		if profileUrl == "" {
			profileUrl = fmt.Sprintf("%s://%s%s", scheme, hostWithPort, c.Request.RequestURI)
		}
		a.ApplyCommonHeaders(c, header, a.updateInterval, a.subTitle, a.subSupportUrl, profileUrl, a.subAnnounce, a.subEnableRouting, a.subRoutingRules)
		if a.subTitle != "" {
			// Clash clients commonly use Content-Disposition to choose the imported profile name.
			c.Writer.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename*=UTF-8''%s`, url.PathEscape(a.subTitle)))
		}
		c.Data(200, "application/yaml; charset=utf-8", []byte(clashSub))
	}
}

func (a *SUBController) subSingboxs(c *gin.Context) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	subId := c.Param("subid")
	if !a.enforceDeviceLimit(c, subId) {
		return
	}
	scheme, host, hostWithPort, _ := a.subService.ResolveRequest(c)
	singboxSub, header, err := a.subSingboxService.GetSingbox(subId, host)
	if err != nil || len(singboxSub) == 0 {
		writeSubError(c, err)
	} else {
		a.subService.RecordSubAccess(subId, c.Request.UserAgent())
		profileUrl := a.subProfileUrl
		if profileUrl == "" {
			profileUrl = fmt.Sprintf("%s://%s%s", scheme, hostWithPort, c.Request.RequestURI)
		}
		a.ApplyCommonHeaders(c, header, a.updateInterval, a.subTitle, a.subSupportUrl, profileUrl, a.subAnnounce, a.subEnableRouting, a.subRoutingRules)
		if a.subTitle != "" {
			c.Writer.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename*=UTF-8''%s`, url.PathEscape(a.subTitle)))
		}
		c.Data(200, "application/json; charset=utf-8", []byte(singboxSub))
	}
}

func (a *SUBController) subOutlines(c *gin.Context) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	subId := c.Param("subid")
	if !a.enforceDeviceLimit(c, subId) {
		return
	}
	scheme, host, hostWithPort, _ := a.subService.ResolveRequest(c)
	outlineSub, header, err := a.subOutlineService.GetOutline(subId, host)
	if err != nil || len(outlineSub) == 0 {
		writeSubError(c, err)
	} else {
		a.subService.RecordSubAccess(subId, c.Request.UserAgent())
		profileUrl := a.subProfileUrl
		if profileUrl == "" {
			profileUrl = fmt.Sprintf("%s://%s%s", scheme, hostWithPort, c.Request.RequestURI)
		}
		a.ApplyCommonHeaders(c, header, a.updateInterval, a.subTitle, a.subSupportUrl, profileUrl, a.subAnnounce, a.subEnableRouting, a.subRoutingRules)
		c.Data(200, "text/plain; charset=utf-8", []byte(outlineSub))
	}
}

// ApplyCommonHeaders sets common HTTP headers for subscription responses including user info, update interval, and profile title.
func (a *SUBController) ApplyCommonHeaders(
	c *gin.Context,
	header,
	updateInterval,
	profileTitle string,
	profileSupportUrl string,
	profileUrl string,
	profileAnnounce string,
	profileEnableRouting bool,
	profileRoutingRules string,
) {
	c.Writer.Header().Set("Subscription-Userinfo", header)
	c.Writer.Header().Set("Profile-Update-Interval", updateInterval)

	//Basics
	if profileTitle != "" {
		c.Writer.Header().Set("Profile-Title", "base64:"+base64.StdEncoding.EncodeToString([]byte(profileTitle)))
	}
	if profileSupportUrl != "" {
		c.Writer.Header().Set("Support-Url", profileSupportUrl)
	}
	if profileUrl != "" {
		c.Writer.Header().Set("Profile-Web-Page-Url", profileUrl)
	}
	if profileAnnounce != "" {
		c.Writer.Header().Set("Announce", "base64:"+base64.StdEncoding.EncodeToString([]byte(profileAnnounce)))
	}

	//Advanced (Happ)
	c.Writer.Header().Set("Routing-Enable", strconv.FormatBool(profileEnableRouting))
	if profileRoutingRules != "" {
		c.Writer.Header().Set("Routing", profileRoutingRules)
	}
}
