package main

// The page the launcher's settings program shows, in the service-settings
// protocol (https://github.com/gizlet/os/blob/main/launcher/README.md#service-settings)
// with one more row type, select: a value chosen from a list in a dialog.

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// row is one row of the page.
type row struct {
	Type    string   `json:"type"`
	ID      string   `json:"id,omitempty"`
	Label   string   `json:"label"`
	Value   any      `json:"value,omitempty"`
	Body    string   `json:"body,omitempty"`
	URL     string   `json:"url,omitempty"`
	Danger  bool     `json:"danger,omitempty"`
	Confirm string   `json:"confirm,omitempty"`
	Max     int      `json:"max,omitempty"`
	Display string   `json:"display,omitempty"`
	Options []option `json:"options,omitempty"`
}

// option is one choice of a select row.
type option struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	Detail   string `json:"detail,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

type page struct {
	Rows    []row `json:"rows"`
	Refresh int   `json:"refresh"`
}

// adminConsole is the Tailscale admin console's machine list.
const adminConsole = "https://console.tailscale.com/admin/machines"

// adminURL opens the admin console filtered to this device.
func adminURL(hostname string) string {
	return adminConsole + "?q=" + url.QueryEscape(hostname)
}

// Strings in English and Simplified Chinese, the launcher's languages.
var texts = map[string][2]string{
	"status":            {"Status", "状态"},
	"account":           {"Account", "账户"},
	"connection":        {"Connection", "连接"},
	"builtin":           {"Built-in rules", "内置规则"},
	"custom":            {"Your rules", "自定义规则"},
	"device":            {"Account and device", "账户与设备"},
	"expiry.section":    {"Sign-in expiry", "登录有效期"},
	"stopped":           {"TailSplit is stopped", "TailSplit 未运行"},
	"stopped.body":      {"Start it to sign in to Tailscale, choose an exit node and route traffic through it.", "启动后即可扫码登录 Tailscale、选择出口节点并开启分流代理。"},
	"start":             {"Start TailSplit", "启动 TailSplit"},
	"err.start":         {"TailSplit could not be started: ", "无法启动 TailSplit："},
	"reading":           {"Reading TailSplit's state", "正在读取 TailSplit 状态"},
	"notun":             {"Update Gizlet OS to connect", "需要更新 Gizlet OS 才能连接"},
	"notun.body":        {"This system's kernel has no TUN device, which TailSplit needs to route traffic. Signing in and choosing an exit node work now; update the system card in the Gizlet desktop app to connect.", "当前系统内核不支持 TUN，TailSplit 无法接管流量。现在可以先登录并选择出口节点；用 Gizlet 桌面版更新系统卡后即可连接。"},
	"signedout":         {"Not signed in to Tailscale", "未登录 Tailscale"},
	"signedout.body":    {"Press Sign in, scan the code with your phone and sign in to your Tailscale account in its browser.", "按「扫码登录」，再用手机扫描屏幕上的二维码，在浏览器里登录你的 Tailscale 账号。"},
	"login":             {"Sign in", "扫码登录"},
	"login.again":       {"Get a new sign-in code", "重新获取登录二维码"},
	"scan":              {"Scan with your phone and sign in to Tailscale", "用手机扫码，登录 Tailscale"},
	"approval":          {"Waiting for approval", "等待批准"},
	"approval.body":     {"Your tailnet approves new devices. An admin must approve this handheld in the Tailscale admin console; it continues on its own once approved.", "你的 tailnet 开启了设备批准。请管理员在 Tailscale 后台批准这台掌机，批准后自动继续。"},
	"approval.scan":     {"Scan to approve this handheld in the admin console", "用手机扫码，在后台批准这台掌机"},
	"expires":           {"This handheld's sign-in expires on %s", "这台掌机的登录将在 %s 过期"},
	"expires.body":      {"Scan the code, then in the row of %s choose Disable Key Expiry from the menu at its right. It then stays signed in until you sign out.", "用手机扫码打开 Tailscale 后台，在 %s 这一行右侧菜单选择 Disable Key Expiry，之后一直保持登录，直到你退出登录。"},
	"expires.scan":      {"Scan to turn off sign-in expiry", "用手机扫码，关闭登录过期"},
	"expires.check":     {"I turned it off: check again", "已关闭，重新检查"},
	"expiry":            {"Sign-in expiry", "登录有效期"},
	"expiry.never":      {"Never", "永不过期"},
	"expiry.on":         {"Expires %s", "%s 过期"},
	"pick":              {"Choose an exit node", "请选择一个出口节点"},
	"pick.body":         {"Choose an online exit node of your tailnet. TailSplit then routes traffic through it.", "选择 tailnet 里一个在线的出口节点，TailSplit 随即通过它分流。"},
	"pick.none":         {"No exit node in this tailnet", "这个 tailnet 里没有出口节点"},
	"pick.none.body":    {"Run a device with tailscale up --advertise-exit-node, approve it as an exit node in the admin console, then refresh the list.", "在一台设备上运行 tailscale up --advertise-exit-node，并在后台批准它作为出口节点，然后刷新列表。"},
	"exit":              {"Exit node", "出口节点"},
	"exit.none":         {"None", "未选择"},
	"online":            {"online", "在线"},
	"offline":           {"offline", "离线"},
	"missing":           {"not in the list", "不在列表中"},
	"discover":          {"Refresh exit nodes", "刷新出口节点列表"},
	"discovering":       {"Refreshing exit nodes", "正在刷新出口节点"},
	"proxy":             {"Proxy", "开启代理"},
	"state":             {"State", "连接状态"},
	"state.connected":   {"Connected", "已连接"},
	"state.offline":     {"Exit node offline", "出口节点离线"},
	"state.off":         {"Off", "未开启"},
	"state.waiting":     {"Waiting to connect", "等待连接"},
	"connecting":        {"Connecting", "正在连接"},
	"rate":              {"Traffic", "实时速率"},
	"rate.value":        {"Up %s · Down %s", "上传 %s · 下载 %s"},
	"direct":            {"direct", "直连"},
	"relay":             {"relay %s", "中继 %s"},
	"mode":              {"Routing", "路由模式"},
	"mode.split":        {"Split", "分流 (Split)"},
	"mode.split.body":   {"GFWList and your proxy rules use the exit node; the rest goes direct", "命中 GFWList 与自定义代理规则走出口，其余直连"},
	"mode.global":       {"Global", "全局 (Global)"},
	"mode.global.body":  {"All Internet traffic uses the exit node", "全部公网流量走所选出口节点"},
	"ping":              {"Test the exit node's latency", "测试当前出口延迟"},
	"gfwlist":           {"GFWList", "GFWList 规则"},
	"gfwlist.seed":      {"Built-in snapshot, %s", "内置快照 · %s"},
	"gfwlist.updated":   {"Updated %s", "更新于 %s"},
	"gfwlist.count":     {"%d domains · ", "%d 条 · "},
	"gfwlist.custom":    {"Your list", "自定义规则源"},
	"sites":             {"Gizlet sites", "Gizlet 站点"},
	"refresh":           {"Update built-in rules", "更新内置规则"},
	"refreshing":        {"Updating rules", "正在更新规则"},
	"final":             {"Other traffic", "未匹配流量"},
	"final.direct":      {"Direct", "直连"},
	"final.direct.body": {"Sites outside the rules use the handheld's own network", "不在规则内的网站直接走掌机自己的网络"},
	"final.proxy":       {"Exit node", "走代理出口"},
	"final.proxy.body":  {"Everything except your direct rules uses the exit node", "除自定义直连规则外全部走出口节点"},
	"lan":               {"Keep the local network direct", "局域网直连"},
	"ipv6":              {"Direct IPv6", "直连 IPv6"},
	"add.proxy":         {"+ Add a proxied domain or IP", "+ 添加代理域名或 IP"},
	"add.direct":        {"+ Add a direct domain or IP", "+ 添加直连域名或 IP"},
	"rule.proxy":        {"Proxy: %s", "代理：%s"},
	"rule.direct":       {"Direct: %s", "直连：%s"},
	"rule.remove":       {"Remove the rule %s?", "移除自定义规则「%s」？"},
	"source":            {"Rule list", "规则源"},
	"tailnet":           {"Tailnet", "Tailnet"},
	"hostname":          {"Device name", "设备名称"},
	"logout":            {"Sign out", "退出登录"},
	"logout.confirm":    {"Sign out of TailSplit? The handheld leaves your tailnet and stops routing; sign in again with a new code to use it.", "退出 TailSplit 登录？这台掌机将离开当前 Tailnet 并断开代理，再用时需要重新扫码。"},
	"version":           {"TailSplit version", "TailSplit 版本"},
	"failed":            {"Last attempt failed", "上次操作失败"},
	"busy.logout":       {"Signing out", "正在退出登录"},
}

// Messages for the daemon's error codes.
var errorTexts = map[string][2]string{
	"no_tun":               {"This Gizlet OS has no TUN device. Update the system card to connect.", "当前 Gizlet OS 不支持 TUN，请先更新系统卡再连接。"},
	"no_exit":              {"Choose an exit node first.", "请先选择出口节点。"},
	"invalid_exit":         {"That is not a Tailscale address.", "这不是一个 Tailscale 地址。"},
	"invalid_rule":         {"Enter a domain such as example.com, or an IP address or range such as 203.0.113.0/24.", "请输入域名（如 example.com），或 IP 地址/网段（如 203.0.113.0/24）。"},
	"duplicate_rule":       {"That rule is already in your rules.", "这条规则已经存在。"},
	"invalid_source":       {"Enter builtin or an https:// address of a GFWList-format list.", "请输入 builtin，或 GFWList 格式规则列表的 https:// 地址。"},
	"invalid_hostname":     {"Use up to 63 letters, digits and hyphens for the device name.", "设备名称只能包含最多 63 个字母、数字和连字符。"},
	"config":               {"config.yaml could not be read or changed.", "无法读取或修改 config.yaml。"},
	"connect_failed":       {"TailSplit could not connect.", "TailSplit 无法连接。"},
	"login_failed":         {"Tailscale did not give a sign-in code. Check the network and try again.", "Tailscale 没有返回登录二维码，请检查网络后重试。"},
	"discover_failed":      {"The exit nodes could not be listed. Check the network and try again.", "无法读取出口节点，请检查网络后重试。"},
	"ping_failed":          {"The exit node did not answer.", "出口节点没有响应。"},
	"refresh_rules_failed": {"The rule list could not be downloaded.", "无法下载规则列表。"},
	"logout_failed":        {"TailSplit could not sign out.", "TailSplit 无法退出登录。"},
	"stopped":              {"TailSplit is not running. Start it first.", "TailSplit 未运行，请先启动它。"},
	"late":                 {"TailSplit did not answer in time. Try again.", "TailSplit 没有及时响应，请重试。"},
	"failed":               {"The action failed.", "操作失败。"},
	"unknown":              {"The service does not know that setting.", "服务不认识这项设置。"},
}

func zh(lang string) bool { return strings.HasPrefix(lang, "zh") }

// text is the string for key in lang, English unless lang is Chinese.
func text(lang, key string) string {
	t, ok := texts[key]
	if !ok {
		return key
	}
	if zh(lang) {
		return t[1]
	}
	return t[0]
}

// describe words a problem for the user, with its detail when there is one.
func describe(lang string, p *Problem) string {
	t, ok := errorTexts[p.Code]
	if !ok {
		t = errorTexts["failed"]
	}
	message := t[0]
	if zh(lang) {
		message = t[1]
	}
	if p.Detail != "" && p.Code != "duplicate_rule" && p.Code != "invalid_rule" {
		message += " (" + p.Detail + ")"
	}
	return message
}

// rate formats bytes per second.
func rate(bytes float64) string {
	switch {
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MB/s", bytes/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.0f KB/s", bytes/(1<<10))
	}
	return fmt.Sprintf("%.0f B/s", bytes)
}

// stoppedPage is the page while the daemon does not run.
func stoppedPage(lang string) page {
	t := func(key string) string { return text(lang, key) }
	return page{Rows: []row{
		{Type: "section", Label: t("status")},
		{Type: "notice", Label: t("stopped"), Body: t("stopped.body")},
		{Type: "button", ID: "start", Label: t("start")},
	}, Refresh: 3}
}

// buildPage is the page for the daemon's state; now dates the key expiry.
func buildPage(lang string, s *State, now time.Time) page {
	t := func(key string) string { return text(lang, key) }
	tf := func(key string, args ...any) string { return fmt.Sprintf(text(lang, key), args...) }
	var rows []row
	logout := row{Type: "button", ID: "logout", Label: t("logout"), Danger: true, Confirm: t("logout.confirm")}
	if s.Error != nil && now.Unix()-s.ErrorAt < 120 {
		rows = append(rows, row{Type: "notice", Label: t("failed"), Body: describe(lang, s.Error)})
	}
	if !s.TUN {
		rows = append(rows, row{Type: "notice", Label: t("notun"), Body: t("notun.body")})
	}
	if s.busy("logout") {
		return page{Rows: append(rows, row{Type: "busy", Label: t("busy.logout")}), Refresh: 1}
	}
	switch {
	case !s.Known || loading(s.Backend):
		// A device still starting, as at boot before the Wi-Fi joins, is not signed out.
		return page{Rows: append(rows, row{Type: "section", Label: t("account")}, row{Type: "busy", Label: t("reading")}), Refresh: 1}
	case s.Backend == "NeedsMachineAuth":
		rows = append(rows,
			row{Type: "section", Label: t("account")},
			row{Type: "notice", Label: t("approval"), Body: t("approval.body")},
			row{Type: "link", Label: t("approval.scan"), URL: adminURL(s.Hostname)},
			logout)
		return page{Rows: rows, Refresh: 3}
	case !signedIn(s.Backend):
		rows = append(rows, row{Type: "section", Label: t("account")})
		if s.AuthURL != "" {
			rows = append(rows,
				row{Type: "link", Label: t("scan"), URL: s.AuthURL},
				row{Type: "button", ID: "login", Label: t("login.again")})
			return page{Rows: rows, Refresh: 2}
		}
		rows = append(rows,
			row{Type: "notice", Label: t("signedout"), Body: t("signedout.body")},
			row{Type: "button", ID: "login", Label: t("login")})
		return page{Rows: rows, Refresh: 5}
	}

	refresh := 5
	expiry := row{Type: "info", Label: t("expiry"), Value: t("expiry.never")}
	if s.KeyExpiry != 0 {
		day := time.Unix(s.KeyExpiry, 0).In(now.Location()).Format("2006-01-02")
		expiry.Value = tf("expiry.on", day)
		rows = append(rows,
			row{Type: "section", Label: t("expiry.section")},
			row{Type: "notice", Label: tf("expires", day), Body: tf("expires.body", s.Hostname)},
			row{Type: "link", Label: t("expires.scan"), URL: adminURL(s.Hostname)},
			row{Type: "button", ID: "discover", Label: t("expires.check")})
		refresh = 3
	}

	options := exitOptions(lang, s)
	if s.ExitNode == "" {
		rows = append(rows, row{Type: "section", Label: t("exit")})
		switch {
		case s.busy("discover"):
			rows = append(rows, row{Type: "busy", Label: t("discovering")})
		case len(options) == 0:
			rows = append(rows, row{Type: "notice", Label: t("pick.none"), Body: t("pick.none.body")})
		default:
			rows = append(rows,
				row{Type: "notice", Label: t("pick"), Body: t("pick.body")},
				row{Type: "select", ID: "exit_node", Label: t("exit"), Value: "", Display: t("exit.none"), Options: options})
		}
		rows = append(rows,
			row{Type: "button", ID: "discover", Label: t("discover")},
			row{Type: "section", Label: t("account")})
		if s.Tailnet != "" {
			rows = append(rows, row{Type: "info", Label: t("tailnet"), Value: s.Tailnet})
		}
		rows = append(rows, expiry, logout)
		return page{Rows: rows, Refresh: 3}
	}

	// Connection.
	rows = append(rows, row{Type: "section", Label: t("connection")},
		row{Type: "toggle", ID: "connected", Label: t("proxy"), Value: s.Want})
	switch {
	case s.busy("connect"):
		rows = append(rows, row{Type: "busy", Label: t("connecting")})
		refresh = 2
	case s.Connected:
		state := t("state.connected")
		if !s.ExitOnline {
			state = t("state.offline")
		}
		if s.PingMS > 0 {
			state += fmt.Sprintf(" · %.0f ms", s.PingMS)
		}
		rows = append(rows,
			row{Type: "info", Label: t("state"), Value: state},
			row{Type: "info", Label: t("rate"), Value: tf("rate.value", rate(s.Upload), rate(s.Download))})
		refresh = min(refresh, 3)
	case s.Want:
		rows = append(rows, row{Type: "info", Label: t("state"), Value: t("state.waiting")})
	default:
		rows = append(rows, row{Type: "info", Label: t("state"), Value: t("state.off")})
	}
	display := s.ExitNode
	for _, o := range options {
		if o.Value == s.ExitNode {
			display = o.Label
		}
	}
	rows = append(rows,
		row{Type: "select", ID: "mode", Label: t("mode"), Value: s.Mode, Display: modeLabel(lang, s.Mode), Options: []option{
			{Value: "split", Label: t("mode.split"), Detail: t("mode.split.body")},
			{Value: "global", Label: t("mode.global"), Detail: t("mode.global.body")},
		}},
		row{Type: "select", ID: "exit_node", Label: t("exit"), Value: s.ExitNode, Display: display, Options: options},
		row{Type: "button", ID: "ping", Label: t("ping")})

	// Built-in rules.
	rows = append(rows, row{Type: "section", Label: t("builtin")})
	if s.busy("refresh_rules") {
		rows = append(rows, row{Type: "busy", Label: t("refreshing")})
	} else {
		rows = append(rows, row{Type: "info", Label: t("gfwlist"), Value: rulesValue(lang, s, now)})
	}
	if s.Mode != "global" {
		rows = append(rows, row{Type: "info", Label: t("sites"), Value: strings.Join(siteDomains, ", ")})
	}
	rows = append(rows, row{Type: "button", ID: "refresh_rules", Label: t("refresh")})
	if s.Mode == "global" {
		rows = append(rows, row{Type: "toggle", ID: "lan_direct", Label: t("lan"), Value: s.LANDirect})
	} else {
		final := s.Final
		if final != "direct" {
			final = "proxy"
		}
		rows = append(rows, row{Type: "select", ID: "final", Label: t("final"), Value: final, Display: t("final." + final), Options: []option{
			{Value: "direct", Label: t("final.direct"), Detail: t("final.direct.body")},
			{Value: "proxy", Label: t("final.proxy"), Detail: t("final.proxy.body")},
		}})
	}
	rows = append(rows, row{Type: "toggle", ID: "direct_ipv6", Label: t("ipv6"), Value: s.DirectIPv6})

	// Your rules.
	rows = append(rows, row{Type: "section", Label: t("custom")},
		row{Type: "text", ID: "add_proxy_rule", Label: t("add.proxy"), Max: maxRule})
	for _, entry := range s.ProxyRules {
		rows = append(rows, row{Type: "button", ID: "del_proxy:" + entry, Label: tf("rule.proxy", entry), Danger: true, Confirm: tf("rule.remove", entry)})
	}
	rows = append(rows, row{Type: "text", ID: "add_direct_rule", Label: t("add.direct"), Max: maxRule})
	for _, entry := range s.DirectRules {
		rows = append(rows, row{Type: "button", ID: "del_direct:" + entry, Label: tf("rule.direct", entry), Danger: true, Confirm: tf("rule.remove", entry)})
	}
	rows = append(rows, row{Type: "text", ID: "rules_source", Label: t("source"), Value: s.Source, Max: 300})

	// Account and device.
	rows = append(rows, row{Type: "section", Label: t("device")})
	if s.Tailnet != "" {
		rows = append(rows, row{Type: "info", Label: t("tailnet"), Value: s.Tailnet})
	}
	rows = append(rows, expiry,
		row{Type: "text", ID: "hostname", Label: t("hostname"), Value: s.Hostname, Max: 63},
		row{Type: "button", ID: "discover", Label: t("discover")},
		logout)
	if v := s.TailSplit; v != "" {
		rows = append(rows, row{Type: "info", Label: t("version"), Value: s.Version + " (TailSplit " + v + ")"})
	}
	return page{Rows: rows, Refresh: refresh}
}

func modeLabel(lang, mode string) string {
	if mode == "global" {
		return text(lang, "mode.global")
	}
	return text(lang, "mode.split")
}

// exitOptions are the tailnet's exit nodes, online first, with the chosen one
// kept even when the tailnet no longer lists it.
func exitOptions(lang string, s *State) []option {
	var online, offline []option
	found := false
	for _, n := range s.ExitNodes {
		o := option{Value: n.ID, Label: n.Name, Detail: n.ID + " · " + text(lang, "online")}
		if n.ID == s.ExitNode {
			found = true
		}
		if n.Online {
			online = append(online, o)
		} else {
			o.Detail, o.Disabled = n.ID+" · "+text(lang, "offline"), true
			offline = append(offline, o)
		}
	}
	options := append(online, offline...)
	if s.ExitNode != "" && !found {
		options = append(options, option{Value: s.ExitNode, Label: s.ExitNode, Detail: text(lang, "missing")})
	}
	return options
}

func rulesValue(lang string, s *State, now time.Time) string {
	if s.Source != "" && s.Source != "builtin" {
		value := text(lang, "gfwlist.custom")
		if s.Rules.Updated != 0 {
			value += " · " + fmt.Sprintf(text(lang, "gfwlist.updated"), time.Unix(s.Rules.Updated, 0).In(now.Location()).Format("2006-01-02 15:04"))
		}
		return value
	}
	prefix := ""
	if s.Rules.Proxy > 0 {
		prefix = fmt.Sprintf(text(lang, "gfwlist.count"), s.Rules.Proxy)
	}
	if s.Rules.Seed {
		return prefix + fmt.Sprintf(text(lang, "gfwlist.seed"), s.Rules.Date)
	}
	if s.Rules.Updated != 0 {
		return prefix + fmt.Sprintf(text(lang, "gfwlist.updated"), time.Unix(s.Rules.Updated, 0).In(now.Location()).Format("2006-01-02 15:04"))
	}
	return strings.TrimSuffix(prefix, " · ")
}
