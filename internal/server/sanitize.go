package server

import (
	"regexp"
	"strings"
	"time"
)

// Structural validation of data.json, run on startup load and on backup
// import, so a hand-edited or hostile file cannot crash the server: null
// entries are dropped, ids and tokens are made present and unique, and the
// free-text billing fields shown on the public page are normalised.

var (
	currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
	countryRe  = regexp.MustCompile(`^[A-Z]{2}$`)
)

// knownCycles are the billing cycles the UI offers (stored as Chinese short names).
var knownCycles = map[string]bool{"月": true, "季": true, "半年": true, "年": true, "两年": true, "三年": true, "五年": true, "一次性": true}

// NormCurrency returns an upper-case ISO 4217-style code, or "" when invalid.
func NormCurrency(c string) string {
	c = strings.ToUpper(strings.TrimSpace(c))
	if currencyRe.MatchString(c) {
		return c
	}
	return ""
}

// ValidCycle returns the normalised cycle when it is one the UI knows, else "".
func ValidCycle(c string) string {
	c = NormCycle(c)
	if knownCycles[c] {
		return c
	}
	return ""
}

// NormExpire returns a YYYY-MM-DD date, or "" when it does not parse.
func NormExpire(e string) string {
	e = strings.TrimSpace(e)
	if _, err := time.Parse("2006-01-02", e); err != nil {
		return ""
	}
	return e
}

// NormCountry returns an upper-case 2-letter code, or "".
func NormCountry(c string) string {
	c = strings.ToUpper(strings.TrimSpace(c))
	if countryRe.MatchString(c) {
		return c
	}
	return ""
}

// normNodeText applies the public-field rules to a node (shared by node save,
// startup load and backup import).
func normNodeText(n *Node) {
	n.Name = clip(strings.TrimSpace(n.Name), 100)
	n.Currency = NormCurrency(n.Currency)
	n.Cycle = ValidCycle(n.Cycle)
	n.Expire = NormExpire(n.Expire)
	n.Country = NormCountry(n.Country)
	n.Labels = clip(n.Labels, 100)
	n.Tags = clip(n.Tags, 300)
	n.PublicRemark = clip(n.PublicRemark, 300)
	n.Remark = clip(n.Remark, 2000)
}

// Sanitize fixes the structure of d in place and returns a description of each
// repair (empty when the data was already clean).
func (d *Data) Sanitize() []string {
	var fixes []string
	fix := func(s string) { fixes = append(fixes, s) }

	// groups
	gseen := map[string]bool{}
	var groups []*Group
	for _, g := range d.Groups {
		if g == nil {
			fix("dropped a null group")
			continue
		}
		if g.ID == "" || gseen[g.ID] {
			fix("group " + g.Name + ": missing or duplicate id, reassigned")
			g.ID = uniqueID(func(id string) bool { return gseen[id] })
		}
		gseen[g.ID] = true
		if strings.TrimSpace(g.Name) == "" {
			g.Name = g.ID
		}
		groups = append(groups, g)
	}
	d.Groups = groups

	// tokens: node tokens and registration tokens must all be distinct, since
	// one string resolves to exactly one node or group
	tokSeen := map[string]bool{}
	if d.Settings.RegToken != "" {
		tokSeen[d.Settings.RegToken] = true
	}
	for _, g := range d.Groups {
		if g.RegToken == "" {
			continue
		}
		if tokSeen[g.RegToken] {
			fix("group " + g.Name + ": duplicate registration token, regenerated")
			g.RegToken = RandHex(16)
		}
		tokSeen[g.RegToken] = true
	}

	// nodes
	nseen := map[string]bool{}
	var nodes []*Node
	for _, n := range d.Nodes {
		if n == nil {
			fix("dropped a null node")
			continue
		}
		if n.ID == "" || nseen[n.ID] {
			fix("node " + n.Name + ": missing or duplicate id, reassigned")
			n.ID = uniqueID(func(id string) bool { return nseen[id] })
		}
		nseen[n.ID] = true
		if n.Token == "" || tokSeen[n.Token] {
			fix("node " + n.Name + ": missing or duplicate token, regenerated (its agent must be reinstalled)")
			n.Token = RandHex(16)
		}
		tokSeen[n.Token] = true
		normNodeText(n)
		if n.Name == "" {
			n.Name = "node-" + n.ID
		}
		if n.ResetDay < 0 || n.ResetDay > 31 {
			n.ResetDay = 1
		}
		n.NetsOverride = loadNets(n.NetsOverride)
		if n.Pending {
			if n.ClaimCode == "" {
				n.ClaimCode = RandHex(4) // one-time code for name claiming
			}
		} else {
			n.ClaimCode = "" // claimed nodes carry no claim code
		}
		nodes = append(nodes, n)
	}
	d.Nodes = nodes

	// services / ping tasks
	sseen := map[string]bool{}
	var svcs []*Service
	for _, sv := range d.Services {
		if sv == nil {
			fix("dropped a null service")
			continue
		}
		if sv.ID == "" || sseen[sv.ID] {
			sv.ID = uniqueID(func(id string) bool { return sseen[id] })
		}
		sseen[sv.ID] = true
		svcs = append(svcs, sv)
	}
	d.Services = svcs
	pseen := map[string]bool{}
	var pts []*PingTask
	for _, p := range d.PingTasks {
		if p == nil {
			fix("dropped a null ping task")
			continue
		}
		if p.ID == "" || pseen[p.ID] {
			p.ID = uniqueID(func(id string) bool { return pseen[id] })
		}
		pseen[p.ID] = true
		pts = append(pts, p)
	}
	d.PingTasks = pts

	// sessions / shares
	var sess []*Session
	sessSeen := map[string]bool{}
	for _, x := range d.Sessions {
		if x == nil || len(x.ID) < 16 || sessSeen[x.ID] {
			continue
		}
		sessSeen[x.ID] = true
		sess = append(sess, x)
	}
	d.Sessions = sess
	var shares []*Share
	shSeen := map[string]bool{}
	for _, x := range d.Settings.Shares {
		if x == nil || x.Token == "" || shSeen[x.Token] {
			continue
		}
		shSeen[x.Token] = true
		shares = append(shares, x)
	}
	d.Settings.Shares = shares

	// alert rules / channels
	a := &d.Settings.Alert
	for k, r := range a.Rules {
		if r == nil {
			delete(a.Rules, k)
		}
	}
	if a.Channels != nil {
		chSeen := map[string]bool{}
		chs := []*Channel{}
		for _, c := range a.Channels {
			if c == nil {
				fix("dropped a null notification channel")
				continue
			}
			if c.ID == "" || chSeen[c.ID] {
				c.ID = uniqueID(func(id string) bool { return chSeen[id] })
			}
			chSeen[c.ID] = true
			chs = append(chs, c)
		}
		a.Channels = chs
	}
	d.Settings.Nets = loadNets(d.Settings.Nets)
	return fixes
}

// loadNets drops probe targets without a key or host (stored data is otherwise
// kept as is; the API validates targets fully when they are saved).
func loadNets(in []NetTarget) []NetTarget {
	if in == nil {
		return nil
	}
	out := []NetTarget{}
	for _, t := range in {
		if strings.TrimSpace(t.Key) != "" && strings.TrimSpace(t.Host) != "" {
			out = append(out, t)
		}
	}
	return out
}
