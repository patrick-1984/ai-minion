package web

import "github.com/patrick-1984/ai-minion/internal/hub/authz"

const pathRDP = "/rdp"

func init() {
	roles := []authz.Role{authz.RoleAdmin}
	RegisterPage(Page{Pattern: pathRDP, Title: "RDP Desktops", Template: "rdp.html", Roles: roles})
	RegisterNav(NavItem{Label: "RDP Desktops", Path: pathRDP, Order: 123, Roles: roles, Group: NavGroupWorkspace, Icon: "i-monitor"})
}
