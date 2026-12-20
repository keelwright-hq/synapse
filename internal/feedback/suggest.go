package feedback

import (
	"fmt"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// matchedMembers lists the other members with a provider route that serves
// the call, by the binder's segment rules.
func (b *builder) matchedMembers(c clientCall, tail string) []string {
	var out []string
	for _, m := range b.o.Members {
		if m.Name == c.member {
			continue
		}
		for _, r := range b.routes[m.Name] {
			if r.test || !methodsAgree(c.method, r.method) || !bind.CallMatchesRoute(r.path, tail, r.fold) {
				continue
			}
			out = append(out, m.Name)
			break
		}
	}
	return out
}

func methodsAgree(a, b string) bool {
	return a == "" || b == "" || a == parse.AnyMethod || b == parse.AnyMethod || strings.EqualFold(a, b)
}

// suggest drafts synapse.yaml: the members, plus a base_env guess for an
// env var whose calls all land on one other member's routes, and a
// gateway_prefix guess when calls through a member's env vars match its
// routes only once one leading prefix is removed. Each guess carries its
// evidence; nothing is applied.
func (b *builder) suggest() *Suggestion {
	sg := &Suggestion{}
	byEnv := map[string][]clientCall{}
	var envs []string
	for _, c := range b.calls {
		for _, t := range c.tokens {
			if !b.isEnv(c.member, t) {
				continue
			}
			if _, ok := byEnv[t]; !ok {
				envs = append(envs, t)
			}
			byEnv[t] = append(byEnv[t], c)
		}
	}
	sort.Strings(envs)
	baseEnv := map[string][]string{}
	for _, m := range b.o.Members {
		baseEnv[m.Name] = append(baseEnv[m.Name], m.BaseEnv...)
	}
	evidence := map[string][]string{} // member -> comment lines
	for _, env := range envs {
		if _, declared := b.declEnv[env]; declared {
			continue
		}
		calls := byEnv[env]
		target, matched, conflict := "", 0, false
		for _, c := range calls {
			ms := b.matchedMembers(c, c.tail)
			if len(ms) == 0 {
				continue
			}
			matched++
			if len(ms) > 1 || target != "" && ms[0] != target {
				conflict = true
				break
			}
			target = ms[0]
		}
		if conflict || matched == 0 || matched*2 < len(calls) {
			continue
		}
		readers := map[string]bool{}
		for _, c := range calls {
			readers[c.member] = true
		}
		if readers[target] {
			continue // the member reads its own variable: not how others reach it
		}
		ev := func(env, target string) string {
			return fmt.Sprintf("%d of %d call(s) that read %s match routes of %s; none match another member", matched, len(calls), env, target)
		}
		sg.Guesses = append(sg.Guesses, Guess{Member: b.r.member(target), Key: "http.base_env", Value: b.r.env(env), Evidence: ev(b.r.env(env), b.r.member(target))})
		baseEnv[target] = append(baseEnv[target], env)
		evidence[target] = append(evidence[target], ev(env, target))
	}
	gateway := map[string]string{}
	for _, m := range b.o.Members {
		if m.GatewayPrefix != "" || len(baseEnv[m.Name]) == 0 {
			continue
		}
		prefixes := map[string]int{}
		for _, env := range baseEnv[m.Name] {
			for _, c := range byEnv[strings.ToUpper(env)] {
				if contains(b.matchedMembers(c, c.tail), m.Name) {
					continue
				}
				segs := segments(c.tail)
				for k := 1; k <= 2 && k < len(segs); k++ {
					rest := "/" + strings.Join(segs[k:], "/")
					if contains(b.matchedMembers(c, rest), m.Name) {
						prefixes["/"+strings.Join(segs[:k], "/")]++
						break
					}
				}
			}
		}
		if len(prefixes) != 1 {
			continue
		}
		for p, n := range prefixes {
			if n < 2 {
				continue
			}
			gateway[m.Name] = p
			sg.Guesses = append(sg.Guesses, Guess{Member: b.r.member(m.Name), Key: "http.gateway_prefix", Value: b.r.route(p),
				Evidence: fmt.Sprintf("%d call(s) through %s's base_env match its routes once %s is removed", n, b.r.member(m.Name), b.r.route(p))})
			evidence[m.Name] = append(evidence[m.Name], fmt.Sprintf("%d call(s) through %s's base_env match its routes once %s is removed", n, m.Name, p))
		}
	}
	if len(sg.Guesses) == 0 {
		sg.Notes = append(sg.Notes, "No base_env or gateway_prefix guess had enough evidence.")
	}
	sg.File = b.yaml(baseEnv, gateway, evidence, false)
	sg.YAML = b.yaml(baseEnv, gateway, nil, true)
	return sg
}

// yaml writes the draft. Redacted, it hides names, paths and env vars.
func (b *builder) yaml(baseEnv map[string][]string, gateway map[string]string, evidence map[string][]string, redacted bool) string {
	var sb strings.Builder
	sb.WriteString("# Draft written by `synapse feedback coverage`")
	if b.o.Date != "" {
		sb.WriteString(" on " + b.o.Date)
	}
	sb.WriteString(".\n# Each guess shows its evidence. Check it before you use this file;\n# Synapse never applies it on its own.\nversion: 1\nrepos:\n")
	for _, m := range b.o.Members {
		name, path := m.Name, m.Root
		if redacted {
			name, path = b.r.member(m.Name), "<path of "+b.r.member(m.Name)+">"
		}
		fmt.Fprintf(&sb, "  - name: %s\n    path: %s\n", name, path)
		envs := dedupe(baseEnv[m.Name])
		gp := m.GatewayPrefix
		if gp == "" {
			gp = gateway[m.Name]
		}
		if len(envs) == 0 && gp == "" {
			continue
		}
		sb.WriteString("    http:\n")
		for _, ev := range evidence[m.Name] {
			sb.WriteString("      # " + ev + "\n")
		}
		if len(envs) > 0 {
			if redacted {
				envs = b.r.list(envs, b.r.env)
			}
			sb.WriteString("      base_env: [" + strings.Join(envs, ", ") + "]\n")
		}
		if gp != "" {
			if redacted {
				gp = b.r.route(gp)
			}
			sb.WriteString("      gateway_prefix: " + gp + "\n")
		}
	}
	return sb.String()
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		u := strings.ToUpper(s)
		if seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, s)
	}
	return out
}
