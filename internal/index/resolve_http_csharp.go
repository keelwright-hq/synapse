package index

import (
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// csPatternSeg is one segment of an ASP.NET Core conventional route pattern.
type csPatternSeg struct {
	lit      string // a literal segment, as written
	param    string // a parameter's name, lower-cased ("" for a literal)
	def      string // its default value ({action=Index})
	optional bool   // {id?}, a default, or a catch-all ({*slug})
}

// parseCSPattern splits "{controller=Home}/{action=Index}/{id:int?}".
// Constraints are dropped. A segment mixing text and a parameter
// ("v{version}") is read as a parameter.
func parseCSPattern(p string) []csPatternSeg {
	var out []csPatternSeg
	for _, s := range strings.Split(strings.Trim(strings.TrimPrefix(p, "~"), "/"), "/") {
		if s == "" {
			continue
		}
		open := strings.Index(s, "{")
		if open < 0 || !strings.HasSuffix(s, "}") {
			out = append(out, csPatternSeg{lit: s})
			continue
		}
		body := s[open+1 : len(s)-1]
		seg := csPatternSeg{}
		if strings.HasPrefix(body, "*") {
			body = strings.TrimLeft(body, "*")
			seg.optional = true
		}
		if strings.HasSuffix(body, "?") {
			body = strings.TrimSuffix(body, "?")
			seg.optional = true
		}
		if name, def, ok := strings.Cut(body, "="); ok {
			body, seg.def, seg.optional = name, def, true
		}
		if name, _, ok := strings.Cut(body, ":"); ok {
			body = name // {id:int}, {area:exists}
		}
		seg.param = strings.ToLower(body)
		out = append(out, seg)
	}
	return out
}

type csAction struct {
	module, controller, action, method, area, handler string
	line                                              int
}

// csConventionalRoutes joins a repo's conventional route patterns
// (parse.PropHTTPCSPatterns, usually in Program.cs or Startup.cs) with its
// conventionally routed controller actions (parse.PropHTTPCSActions). Each
// action gets, for each pattern that admits it, the route at the pattern's
// full path and at every shorter path its defaults and optional parameters
// allow: Home/Index under the default pattern is /home/index/{}, /home/index,
// /home and /. An area pattern admits only actions of a controller with that
// [Area]; a pattern with no area admits only controllers without one.
func csConventionalRoutes(modules map[string]graph.Node, paths []string) []routeDef {
	type pattern struct {
		segs                     []csPatternSeg
		area, controller, action string
	}
	var patterns []pattern
	var actions []csAction
	for _, p := range paths {
		for _, rec := range parse.DecodeRecords(modules[p].Props[parse.PropHTTPCSPatterns]) {
			if len(rec) < 4 {
				continue
			}
			patterns = append(patterns, pattern{segs: parseCSPattern(rec[0]), area: rec[1], controller: rec[2], action: rec[3]})
		}
		for _, rec := range parse.DecodeRecords(modules[p].Props[parse.PropHTTPCSActions]) {
			if len(rec) < 6 {
				continue
			}
			line, _ := strconv.Atoi(rec[5])
			actions = append(actions, csAction{module: p, controller: rec[0], action: rec[1], method: rec[2], area: rec[3], handler: rec[4], line: line})
		}
	}
	if len(patterns) == 0 || len(actions) == 0 {
		return nil
	}
	var out []routeDef
	for _, a := range actions {
		for _, pt := range patterns {
			values := map[string]string{"controller": a.controller, "action": a.action, "area": a.area}
			defaults := map[string]string{"controller": pt.controller, "action": pt.action, "area": pt.area}
			hasParam := map[string]bool{}
			for _, s := range pt.segs {
				if s.param != "" {
					hasParam[s.param] = true
				}
			}
			admits := true
			for _, k := range []string{"controller", "action", "area"} {
				switch {
				case hasParam[k] && k == "area":
					admits = admits && a.area != "" && (pt.area == "" || strings.EqualFold(pt.area, a.area))
				case hasParam[k]:
				default:
					// Fixed by the route's defaults (or areaName): must agree.
					admits = admits && strings.EqualFold(defaults[k], values[k])
				}
			}
			if !admits {
				continue
			}
			segs := make([]string, len(pt.segs))
			droppable := make([]bool, len(pt.segs))
			for i, s := range pt.segs {
				switch {
				case s.param == "":
					segs[i] = s.lit
				case s.param == "controller" || s.param == "action" || s.param == "area":
					segs[i] = strings.ToLower(values[s.param])
					droppable[i] = s.def != "" && strings.EqualFold(s.def, values[s.param])
				default:
					segs[i] = "{}"
					droppable[i] = s.optional
				}
			}
			for k := len(segs); k >= 0; k-- {
				if k < len(segs) && !droppable[k] {
					break
				}
				path := parse.NormalizeHTTPPath("/" + strings.Join(segs[:k], "/"))
				out = append(out, routeDef{
					module: a.module, method: a.method, path: path, local: path,
					handler: a.handler, line: a.line, testReason: routeTestReason(a.module, ""),
				})
			}
		}
	}
	return out
}
