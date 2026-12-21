package contract

import (
	"sort"
	"strings"
)

// Shared option groups deduplicated out of per-command schemas to cut token overhead.
var sharedOptionGroups = []struct {
	Name string
	Desc string
	Keys []string
}{
	{"target", "目标绑定与等待（--session/--tab 互斥；--timeout 默认 10s；--frame 子框架）", []string{"session", "tab", "profile", "browser", "timeout", "frame"}},
	{"locator", "语义定位（可省位置 target：--role [--name]、--label 或 --text 唯一匹配）", []string{"role", "name", "label", "text"}},
	{"wait", "后置等待（互斥：--after 新文字[默认忽略大小写，--exact 精确]、--after-url、--after-visible、--after-response /指针=值）", []string{"after", "after-url", "after-visible", "after-response", "exact"}},
	{"guard", "前置条件跳过（不满足时返回 unchanged 不执行）", []string{"if-visible", "if-hidden", "if-text", "if-url", "if-result"}},
}

func sharedOptionLegend() map[string]string {
	m := make(map[string]string, len(sharedOptionGroups))
	for _, g := range sharedOptionGroups {
		m[g.Name] = g.Desc
	}
	return m
}

var optShortHint = map[string]string{
	"session":        "NAME",
	"tab":            "ID",
	"profile":        "ID",
	"browser":        "ID",
	"timeout":        "SEC",
	"frame":          "ID",
	"role":           "ROLE",
	"name":           "NAME",
	"label":          "TEXT",
	"text":           "TEXT",
	"after":          "TEXT",
	"after-url":      "SUB",
	"after-visible":  "CSS",
	"after-response": "/PTR=VAL",
	"if-visible":     "CSS",
	"if-hidden":      "CSS",
	"if-text":        "TEXT",
	"if-url":         "SUB",
	"if-result":      "/PTR=VAL",
}

var limitDescByCommand = map[string]string{
	"snapshot":   "最大返回控件条数（1–1000，默认 60，非字符数）",
	"read":       "最大返回字符数（1–100000，默认 8000）",
	"pdf-read":   "最大返回字符数（1–100000，默认 12000）",
	"extract":    "最大返回条目或字符数（1–100000，默认全部）",
	"click":      "配合 --download --read 时的最大返回字符数（1–100000，默认 12000）",
	"download":   "配合 --read 时的最大返回字符数（1–100000，默认 12000）",
	"downloads":  "最大返回记录条数（1–1000，默认 25；配合 --read 时为字符数 1–100000，默认 12000）",
	"network":    "最大返回条数（list/messages 1–1000，默认 50）或字符数（detail/body 1–100000，默认 8000）",
	"console":    "最大返回日志条数（1–1000，默认 100）",
	"bookmarks":  "最大返回书签条数（1–1000，默认 50）",
	"history":    "最大返回历史记录条数（1–1000，默认 50）",
	"operations": "最大返回操作回执条数（1–1000，默认 100）",
	"audit":      "最大返回审计日志条数（1–1000，默认 100）",
}

func splitCommandOptions(spec CommandSpec) (map[string]string, map[string]any) {
	optSet := make(map[string]bool, len(spec.Options))
	for _, k := range spec.Options {
		optSet[k] = true
	}
	used := map[string]bool{}
	shared := map[string]string{}
	for _, g := range sharedOptionGroups {
		var present []string
		for _, k := range g.Keys {
			if optSet[k] {
				if h := optShortHint[k]; h != "" {
					present = append(present, "--"+k+" "+h)
				} else {
					present = append(present, "--"+k)
				}
			}
		}
		if len(present) >= 2 {
			shared[g.Name] = strings.Join(present, " | ")
			for _, k := range g.Keys {
				if optSet[k] {
					used[k] = true
				}
			}
		}
	}
	specific := make(map[string]any)
	for _, k := range spec.Options {
		if used[k] {
			continue
		}
		o := AllOptions[k]
		desc := o.Desc
		if k == "limit" {
			if custom, ok := limitDescByCommand[spec.Name]; ok {
				desc = custom
			}
		}
		entry := map[string]any{"type": o.Type, "desc": desc}
		if o.Default != nil {
			entry["default"] = o.Default
		}
		if len(o.Values) > 0 {
			entry["values"] = o.Values
		}
		specific["--"+k] = entry
	}
	return shared, specific
}

// Discover generates compact, budget-safe help or machine-readable schema from the single registry.
// - `help` / `--help`: compact grouped capability index (~7 KiB)
// - `help <group>`: single group index (~1 KiB)
// - `help <cmd>` === `schema <cmd>` === `<cmd> --help`: detailed command contract (~1-1.5 KiB, deduplicated shared groups)
// - `schema` (no arg): compact catalog of all commands (~12-15 KiB, safely under pi's 50 KiB limit)
// - Pass `--response-schema` with `schema [cmd]` to obtain full JSON Schema Draft 2020-12 on demand.
func Discover(req *Request) (map[string]any, error) {
	if len(req.Args) > 0 {
		target := req.Args[0]
		if _, isGroup := GroupTitles[target]; isGroup && req.Name == "help" {
			return describeGroup(target), nil
		}
		if _, ok := Commands[target]; !ok {
			return nil, UsageField(req.Name, "command", "valid command or group name", "未知命令或分组", map[string]any{
				"suggestions":    closestCommands(target, 3),
				"valid_groups":   GroupOrder,
				"valid_commands": CommandNames,
			})
		}
		return DescribeCommand(target, req.ResponseSchema), nil
	}

	if req.Name == "schema" {
		catalog := make(map[string]any, len(CommandNames))
		for _, name := range CommandNames {
			spec := Commands[name]
			shared, specific := splitCommandOptions(spec)
			ownNames := make([]string, 0, len(specific))
			for k := range specific {
				ownNames = append(ownNames, k)
			}
			sort.Strings(ownNames)
			entry := map[string]any{
				"group":   spec.Group,
				"sig":     strings.TrimSpace(spec.Name + " " + spec.Args),
				"effect":  spec.Effect,
				"target":  spec.Target,
				"summary": spec.Summary,
			}
			if spec.InternalPages {
				entry["internal_pages"] = true
			}
			if len(shared) > 0 {
				entry["shared"] = shared
			}
			if len(ownNames) > 0 {
				entry["options"] = ownNames
			}
			if spec.DryRun {
				entry["dry_run"] = true
			}
			if len(spec.Subops) > 0 {
				subs := make([]string, 0, len(spec.Subops))
				for k := range spec.Subops {
					subs = append(subs, k)
				}
				sort.Strings(subs)
				entry["subcommands"] = subs
			}
			catalog[name] = entry
		}
		out := map[string]any{
			"version":        CLIVersion,
			"schema_version": SchemaVersion,
			"equivalence":    "help <cmd> === schema <cmd>; pass --response-schema for Draft 2020-12 JSON Schema",
			"global_options": globalOptionsCompact(),
			"shared_groups":  sharedOptionLegend(),
			"exits":          exitLegend(),
			"envelope": map[string]any{
				"control_fields_first": []string{"schema", "ok", "status", "command", "exit_code", "context", "session", "browser", "profile", "tab", "truncated", "has_more", "next", "spill_file", "spill_shape", "error", "data"},
				"default_max_bytes":    DefaultMaxBytes,
			},
			"commands": catalog,
		}
		if req.ResponseSchema {
			out["responseSchema"] = BuildResponseSchema(CommandNames)
		}
		return out, nil
	}

	// Root `help` / `--help`: compact grouped capability index.
	groups := make(map[string]any, len(GroupOrder))
	for _, g := range GroupOrder {
		items := map[string]string{}
		for _, name := range CommandNames {
			spec := Commands[name]
			if spec.Group != g {
				continue
			}
			sig := strings.TrimSpace(spec.Name + " " + spec.Args)
			items[name] = "[" + spec.Effect + "] " + sig + " — " + spec.Summary
		}
		groups[g] = map[string]any{
			"title":    GroupTitles[g],
			"commands": items,
		}
	}
	return map[string]any{
		"version":        CLIVersion,
		"usage":          "browserctl [sandbox|--sandbox] <command> [args] [options]",
		"equivalence":    "help <cmd> 与 schema <cmd> 等价（全局与公共组已去重）；完整 JSON Schema 加 --response-schema",
		"global_options": globalOptionsCompact(),
		"shared_groups":  sharedOptionLegend(),
		"example": []string{
			"browserctl open https://example.com --session demo",
			"browserctl read --limit 6000 --session demo",
			"browserctl go https://example.com/next --session demo",
			"browserctl close --session demo",
		},
		"rules": []string{
			"连续查多页用 go 复用原标签；open 默认归入折叠 Browserctl 组，用完必须 close（forget 仅归还 use 借用页）；--operation-id 防重放；--dry-run 真实预检",
			"以 - 开头或含换行输入用 fill --value 或 --stdin；全局选项子命令前后皆可；超 28KiB 自动落盘 spill_file 并附 spill_shape",
			"NEEDS_HUMAN 保留标签待人处理；outcome=unknown 先核对再 resume，禁重放",
		},
		"exits":  exitLegend(),
		"groups": groups,
		"more":   "browserctl help <group> | browserctl schema <command>",
	}, nil
}

func describeGroup(group string) map[string]any {
	cmds := map[string]any{}
	for _, name := range CommandNames {
		spec := Commands[name]
		if spec.Group != group {
			continue
		}
		cmds[name] = map[string]any{
			"sig":     strings.TrimSpace(spec.Name + " " + spec.Args),
			"effect":  spec.Effect,
			"target":  spec.Target,
			"summary": spec.Summary,
		}
	}
	return map[string]any{
		"group":    group,
		"title":    GroupTitles[group],
		"commands": cmds,
		"more":     "browserctl schema <command>",
	}
}

func DescribeCommand(name string, includeJSONSchema bool) map[string]any {
	spec := Commands[name]
	shared, specific := splitCommandOptions(spec)
	out := map[string]any{
		"name":    spec.Name,
		"group":   spec.Group,
		"sig":     strings.TrimSpace("browserctl " + spec.Name + " " + spec.Args),
		"effect":  spec.Effect,
		"target":  spec.Target,
		"summary": spec.Summary,
	}
	if spec.InternalPages {
		out["internal_pages"] = true
	}
	if len(shared) > 0 {
		out["shared_options"] = shared
	}
	if len(specific) > 0 {
		out["options"] = specific
	}
	if spec.DryRun {
		out["dry_run"] = true
	}
	if len(spec.Subops) > 0 {
		out["subcommands"] = spec.Subops
	}
	if len(spec.Constraints) > 0 {
		out["constraints"] = spec.Constraints
	}
	if len(spec.CommonErrors) > 0 {
		out["common_errors"] = spec.CommonErrors
	}
	if spec.Example != "" {
		out["example"] = spec.Example
	}
	if includeJSONSchema {
		out["responseSchema"] = BuildResponseSchema([]string{name})
	}
	return out
}

func globalOptionsCompact() map[string]string {
	m := make(map[string]string, len(GlobalOptionNames))
	for _, k := range GlobalOptionNames {
		o := AllOptions[k]
		m["--"+k] = o.Desc
	}
	return m
}

func exitLegend() map[string]int {
	return map[string]int{
		"ok":                 ExitOK,
		"failure":            ExitFailure,
		"usage":              ExitUsage,
		"bridge_unavailable": ExitBridge,
		"needs_human":        ExitNeedsHuman,
		"timeout":            ExitTimeout,
	}
}

func BuildResponseSchema(commandNames []string) map[string]any {
	str := map[string]any{"type": "string"}
	boolT := map[string]any{"type": "boolean"}
	intT := map[string]any{"type": "integer"}
	nextAction := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"op":   str,
			"args": map[string]any{"type": "object"},
		},
		"required": []string{"op"},
	}
	success := map[string]any{
		"type":     "object",
		"required": []string{"schema", "ok", "status", "command", "exit_code"},
		"properties": map[string]any{
			"schema":      map[string]any{"const": SchemaVersion},
			"ok":          map[string]any{"const": true},
			"status":      map[string]any{"enum": []string{"ok", "preview", "unchanged"}},
			"command":     map[string]any{"type": "string", "enum": commandNames},
			"exit_code":   map[string]any{"const": 0},
			"context":     str,
			"session":     str,
			"browser":     str,
			"profile":     str,
			"tab":         str,
			"truncated":   boolT,
			"has_more":    boolT,
			"next":        nextAction,
			"spill_file":  str,
			"spill_shape": str,
			"data":        map[string]any{},
		},
	}
	failure := map[string]any{
		"type":     "object",
		"required": []string{"schema", "ok", "status", "exit_code", "error"},
		"properties": map[string]any{
			"schema":    map[string]any{"const": SchemaVersion},
			"ok":        map[string]any{"const": false},
			"status":    map[string]any{"enum": []string{"error", "needs_human", "unknown"}},
			"command":   str,
			"exit_code": intT,
			"error": map[string]any{
				"type":     "object",
				"required": []string{"code", "message"},
				"properties": map[string]any{
					"code":       str,
					"message":    str,
					"field":      str,
					"constraint": str,
					"hint":       str,
					"next":       nextAction,
					"dispatched": boolT,
					"outcome":    map[string]any{"enum": []string{"unchanged", "preview", "dispatched", "observed", "unknown"}},
				},
			},
		},
	}
	return map[string]any{
		"$schema":     "https://json-schema.org/draft/2020-12/schema",
		"$id":         "browserctl/response/1",
		"title":       "browserctl CLI response",
		"description": "Control fields always precede data; output fits default byte budget or spills to spill_file.",
		"oneOf":       []any{success, failure},
	}
}
