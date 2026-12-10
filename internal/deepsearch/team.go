package deepsearch

import "fmt"

// usable lists the providers a role may run on, best first: the user's order (or the chain set
// for the role), with those that cannot search the web at the back.
func usable(cfg *config, role string) []string {
	chain := strs(cfg.sub("roles").get(role))
	if len(chain) == 0 {
		chain = cfg.order()
	}
	allowed := strs(cfg.project.get("allowed_providers"))
	var can, last []string
	for _, p := range chain {
		entry := cfg.providers().sub(p)
		if providerOf(p) == nil || entry == nil || (len(allowed) > 0 && !contains(allowed, p)) {
			continue
		}
		if entry.get("web") == false {
			last = append(last, p)
		} else {
			can = append(can, p)
		}
	}
	return append(can, last...)
}

// candidates lists every (provider, model) a role may run on: its own tier on each provider
// first, then the nearest tier that exists (weaker before stronger, so a missing model never
// costs more).
func candidates(cfg *config, role, tier string) []*dict {
	at := 0
	for i, t := range tiers {
		if t == tier {
			at = i
		}
	}
	order := []string{tier}
	for i := at - 1; i >= 0; i-- {
		order = append(order, tiers[i])
	}
	order = append(order, tiers[at+1:]...)
	found, seen := []*dict{}, map[[3]string]bool{}
	for _, t := range order {
		for _, p := range usable(cfg, role) {
			spec := cfg.providers().sub(p).sub("tiers").sub(t)
			key := [3]string{p, spec.str("model"), spec.str("effort")}
			if spec.str("model") == "" || seen[key] {
				continue
			}
			seen[key] = true
			c := obj("provider", p, "tier", t, "model", spec.str("model"), "effort", orNil(spec.str("effort")),
				"vendor", vendor(p, spec.str("model")))
			if t != tier {
				c.set("wanted", tier)
			}
			found = append(found, c)
		}
	}
	return found
}

// sameTier is the head of a chain: the candidates on the tier the chain starts with.
func sameTier(chain []*dict) []*dict {
	var pool []*dict
	for _, c := range chain {
		if c.str("tier") == chain[0].str("tier") {
			pool = append(pool, c)
		}
	}
	return pool
}

// seat gives an agent its chain: the candidate at `first` of the pool leads, the rest follow
// in order and take over when it fails.
func seat(agent, role string, chain []*dict, first, cycle int) *dict {
	ordered := []*dict{}
	if len(chain) > 0 {
		pool := sameTier(chain)
		lead := pool[first%len(pool)]
		ordered = append(ordered, lead)
		for _, c := range chain {
			if c != lead {
				ordered = append(ordered, c)
			}
		}
	}
	return obj("agent", agent, "role", role, "cycle", cycle, "chain", ordered)
}

// team says who does what at this degree. Researchers are spread over the providers that have
// the degree's tier. Reviewers always run on the strongest tier: the first on the user's first
// provider that has such a model, each further one on a vendor no earlier reviewer used, where
// there is a choice. The writer, where the degree has one, comes last and belongs to no cycle.
func team(cfg *config, degree string, researchers int) []*dict {
	d := cfg.sub("degrees").sub(degree)
	agents := []*dict{}
	chain := candidates(cfg, "researcher", d.str("tier"))
	if researchers == 0 {
		researchers = d.num("researchers", 0)
	}
	for i := 0; i < researchers; i++ {
		agents = append(agents, seat(fmt.Sprintf("researcher-%d", i+1), "researcher", chain, i, 1))
	}

	chain = candidates(cfg, "reviewer", "top")
	var pool []*dict
	if len(chain) > 0 {
		pool = sameTier(chain)
	}
	var names []string
	for i := 0; i < d.num("reviewers", 0); i++ {
		names = append(names, fmt.Sprintf("reviewer-%d", i+1))
	}
	for i := 0; i < d.num("panel", 0); i++ {
		names = append(names, fmt.Sprintf("panel-%d", i+1))
	}
	vendors, taken := map[string]bool{}, map[int]bool{}
	for i, name := range names {
		first := i
		if fresh := freshSeat(pool, vendors, taken); fresh >= 0 {
			first = fresh
		}
		if len(pool) > 0 {
			taken[first%len(pool)] = true
			vendors[pool[first%len(pool)].str("vendor")] = true
		}
		agents = append(agents, seat(name, "reviewer", chain, first, 1))
	}
	if contains(tiers, d.str("writer")) {
		agents = append(agents, seat("writer-1", "writer", candidates(cfg, "writer", d.str("writer")), 0, 0))
	}
	return agents
}

// freshSeat is the first candidate of a vendor no reviewer sits on yet; when every vendor is
// taken, the first candidate nobody sits on; -1 when all are taken.
func freshSeat(pool []*dict, vendors map[string]bool, taken map[int]bool) int {
	for n, c := range pool {
		if !vendors[c.str("vendor")] {
			return n
		}
	}
	for n := range pool {
		if !taken[n] {
			return n
		}
	}
	return -1
}

// describe is an agent as the user is told about it.
func describe(agent *dict) *dict {
	chain := dicts(agent.get("chain"))
	if len(chain) == 0 {
		return obj("agent", agent.str("agent"), "runs", "you (no provider CLI is usable for it)")
	}
	c := chain[0]
	row := obj("agent", agent.str("agent"), "provider", c.str("provider"), "model", modelAt(c), "tier", c.str("tier"))
	if wanted := c.str("wanted"); wanted != "" {
		row.set("note", fmt.Sprintf("no %s model on your accounts; runs on %s", wanted, c.str("tier")))
	}
	return row
}
