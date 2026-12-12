package controller

import (
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
)

func sub2apiAccountsURL() string {
	raw := strings.TrimSpace(os.Getenv("UNIFYAPI_SUB2API_ADMIN_URL"))
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return ""
	}
	loopback := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return ""
	}
	u.Path = "/admin/accounts"
	u.RawPath = ""
	return u.String()
}

// UNIFYAPI-FORK: the "Sub2API Accounts" button is offered only while an
// enabled channel uses Sub2API (operator request 2026-12-12): the Sub2API
// channel type, or any channel whose base URL is on the Sub2API host. With no
// such channel the link only invites a visit to a console that routes nothing.
func sub2apiInUse(accountsURL string) bool {
	query := model.DB.Model(&model.Channel{}).Where("status = ?", common.ChannelStatusEnabled)
	condition := model.DB.Where("type = ?", constant.ChannelTypeSub2API)
	if u, err := url.Parse(accountsURL); err == nil && u.Host != "" {
		condition = condition.Or("base_url LIKE ?", "%://"+u.Host+"%")
	}
	var count int64
	if err := query.Where(condition).Count(&count).Error; err != nil {
		common.SysError("sub2api channel count: " + err.Error())
		return false
	}
	return count > 0
}
