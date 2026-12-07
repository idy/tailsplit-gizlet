package main

// Custom rules typed on the handheld: a domain, which also covers its
// subdomains, or an IP address or CIDR range. They go to TailSplit's
// proxy_domains/proxy_ips or direct_domains/direct_ips.

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/idy/tailsplit"
)

// maxRule is the longest custom rule the keyboard accepts.
const maxRule = 253

// siteDomains are Gizlet's own sites and its author's, which GFWList does not
// list. Like GFWList they are built-in rules: Split mode sends them and their
// subdomains through the exit node, and the user's direct rules still win.
var siteDomains = []string{"gizlet.io", "pocketlibrary.cc", "idy.dev"}

// withSiteDomains adds siteDomains to the proxy domains of a connection's
// configuration; config.yaml keeps only the user's own rules.
func withSiteDomains(config tailsplit.Config) tailsplit.Config {
	domains := slices.Clone(config.Rules.ProxyDomains)
	for _, domain := range siteDomains {
		if !slices.Contains(domains, domain) {
			domains = append(domains, domain)
		}
	}
	config.Rules.ProxyDomains = domains
	return config
}

// parseRule turns what the user typed into a domain or a CIDR prefix. Pasted
// URLs, wildcard prefixes and upper case are accepted and cleaned up.
func parseRule(input string) (value string, isIP bool, ok bool) {
	s := strings.ToLower(strings.TrimSpace(input))
	if s == "" || len(s) > maxRule {
		return "", false, false
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return "", false, false
		}
		s = u.Hostname()
	}
	if prefix, err := netip.ParsePrefix(s); err == nil {
		return prefix.Masked().String(), true, true
	}
	if addr, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil {
		return netip.PrefixFrom(addr, addr.BitLen()).String(), true, true
	}
	s = strings.TrimPrefix(s, "*.")
	s = strings.Trim(s, ".")
	if !validDomain(s) {
		return "", false, false
	}
	return s, false, true
}

// validDomain reports whether s is a domain of at least two DNS labels.
func validDomain(s string) bool {
	if len(s) > maxRule {
		return false
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// ruleList is one of the two custom lists: its domains and IP ranges in
// config.yaml, shown as one list.
type ruleList struct {
	domains []string
	ips     []string
}

// entries are the list's rules, domains first, in the file's order.
func (r ruleList) entries() []string {
	return append(slices.Clone(r.domains), r.ips...)
}

func (r ruleList) contains(value string) bool {
	return slices.Contains(r.domains, value) || slices.Contains(r.ips, value)
}

// without returns the list without value, and whether it was there.
func (r ruleList) without(value string) (ruleList, bool) {
	out := ruleList{
		domains: slices.DeleteFunc(slices.Clone(r.domains), func(s string) bool { return s == value }),
		ips:     slices.DeleteFunc(slices.Clone(r.ips), func(s string) bool { return s == value }),
	}
	return out, len(out.domains)+len(out.ips) != len(r.domains)+len(r.ips)
}

// orEmpty keeps an emptied list a YAML [] rather than null.
func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
