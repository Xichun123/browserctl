package contract

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type Request struct {
	Name           string
	Args           []string
	Opts           map[string]any
	Effect         string
	Sandbox        bool
	Pretty         bool
	Raw            bool
	MaxBytes       int
	ResponseSchema bool
	VersionOnly    bool
	OperationToken string
}

var (
	reSessionName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	reOpID        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	reLabel       = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)
	rePositiveInt = regexp.MustCompile(`^[1-9]\d*$`)
	reDigits      = regexp.MustCompile(`^\d+$`)
	reCDPMethod   = regexp.MustCompile(`^[A-Za-z]+\.[A-Za-z0-9]+$`)
	reBlockedCDP  = regexp.MustCompile(`^(Target\.|Browser\.|Page\.(close|crash)$|Network\.(clearBrowserCookies|clearBrowserCache)$|Storage\.(setCookies|clearCookies)$)`)
	reNetID       = regexp.MustCompile(`^[a-zA-Z0-9_.:][a-zA-Z0-9_.:-]{0,159}$`)
	reNetMethod   = regexp.MustCompile(`^[a-zA-Z]{1,24}$`)
	reNetStatus   = regexp.MustCompile(`^(?:[1-5](?:\d\d|xx)|failed)$`)
	reNetSince    = regexp.MustCompile(`^\d{1,12}(?:\.\d{1,9})?$`)
	reExtID       = regexp.MustCompile(`^[a-p]{32}$`)
	reHostLike    = regexp.MustCompile(`^[\w-]+(?:\.[\w-]+)+(?::\d+)?(/|\?|#|$)`)
	reLocalhost   = regexp.MustCompile(`^(?i)(?:localhost|127\.0\.0\.1|\[::1\])(?::\d+|/|\?|#|$)`)
	rePathLike    = regexp.MustCompile(`^(?:\.\.?/|~/|/[^/])`)
	reChromeURL   = regexp.MustCompile(`(?i)^chrome://([a-z0-9-]+(?:\.[a-z0-9-]+)*)(?:[/?#]|$)`)
	reResultCond  = regexp.MustCompile(`^/[^=]+=`)
)

var blockedChromeHosts = map[string]bool{
	"quit": true, "restart": true, "relaunch": true, "kill": true, "hang": true, "shorthang": true,
	"uithreadhang": true, "badcastcrash": true, "crash": true, "crashdump": true,
	"inducebrowsercrashforrealz": true, "inducebrowserdcheckforrealz": true,
	"gpuclean": true, "gpucrash": true, "gpuhang": true,
	"memory-exhaust": true, "memory-pressure-critical": true, "memory-pressure-moderate": true,
	"blink-oom": true, "v8-oom": true, "webuijserror": true, "browsercrash": true,
	"browserkill": true, "deliberate-crash": true,
}

// NormalizeInternalURL validates and normalizes a chrome:// URL, rejecting command/crash hosts.
func NormalizeInternalURL(input string) string {
	for i := 0; i < len(input); i++ {
		c := input[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return ""
		}
	}
	m := reChromeURL.FindStringSubmatchIndex(input)
	if m == nil {
		return ""
	}
	host := strings.ToLower(input[m[2]:m[3]])
	if blockedChromeHosts[host] {
		return ""
	}
	u, err := url.Parse("chrome://" + host + input[m[3]:])
	if err != nil {
		return ""
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

// NormalizeWebURL validates http/https/local file URLs, rejecting executable schemes and embedded credentials.
func NormalizeWebURL(input string, cmd string) (string, error) {
	if input == "" {
		return "", UsageField(cmd, "url", "non-empty http/https/file URL", "请提供有效网址，例如 https://example.com", nil)
	}
	if rePathLike.MatchString(input) {
		p := input
		if strings.HasPrefix(p, "~/") {
			h, _ := os.UserHomeDir()
			p = filepath.Join(h, p[2:])
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return "", UsageField(cmd, "url", "valid local path", "本地文件路径无效", nil)
		}
		u := &url.URL{Scheme: "file", Path: abs}
		return u.String(), nil
	}
	if reLocalhost.MatchString(input) {
		input = "http://" + input
	} else if !strings.Contains(input, "://") && reHostLike.MatchString(input) {
		input = "https://" + input
	}
	u, err := url.Parse(input)
	if err != nil || u.Scheme == "" {
		return "", UsageField(cmd, "url", "valid URL", "请给出完整网址，例如 https://example.com", nil)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https" && scheme != "file") || u.User != nil || (scheme == "file" && u.Host != "") {
		return "", UsageField(cmd, "url", "http/https/local file without credentials", "只接受无内嵌凭据的 HTTP、HTTPS 或本机 file 网址", nil)
	}
	if (scheme == "http" || scheme == "https") && u.Host == "" {
		return "", UsageField(cmd, "url", "URL with host", "请给出完整网址，例如 https://example.com", nil)
	}
	if (scheme == "http" || scheme == "https") && u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

// Parse parses argv into a validated Request. Global flags are accepted before or after the subcommand.
func Parse(argv []string, defaults map[string]any, envSession string) (*Request, error) {
	positionals := []string{}
	postDoubleDash := []string{}
	values := map[string]any{}
	seenOpts := map[string]bool{}
	var unknownFlag string
	sawDoubleDash := false

	for i := 0; i < len(argv); i++ {
		tok := argv[i]
		if sawDoubleDash {
			postDoubleDash = append(postDoubleDash, tok)
			positionals = append(positionals, tok)
			continue
		}
		if tok == "--" {
			sawDoubleDash = true
			continue
		}
		if tok == "-h" {
			tok = "--help"
		} else if tok == "-V" {
			tok = "--version"
		}
		if strings.HasPrefix(tok, "--") && len(tok) > 2 {
			raw := tok[2:]
			name := raw
			inlineVal := ""
			hasInline := false
			if eq := strings.IndexByte(raw, '='); eq >= 0 {
				name = raw[:eq]
				inlineVal = raw[eq+1:]
				hasInline = true
			}
			spec, ok := AllOptions[name]
			if !ok {
				if unknownFlag == "" {
					unknownFlag = name
				}
				continue
			}
			if seenOpts[name] {
				return nil, UsageField("", "--"+name, "option must not be repeated", "选项不能重复", nil)
			}
			seenOpts[name] = true
			if spec.Type == "boolean" {
				if hasInline {
					switch strings.ToLower(inlineVal) {
					case "true", "1":
						values[name] = true
					case "false", "0":
						values[name] = false
					default:
						return nil, UsageField("", "--"+name, "boolean flag", "布尔选项不接受非法值", nil)
					}
				} else {
					values[name] = true
				}
			} else {
				var val string
				if hasInline {
					val = inlineVal
				} else {
					if i+1 >= len(argv) {
						return nil, UsageField("", "--"+name, "requires a value", "选项缺少参数值", nil)
					}
					nextTok := argv[i+1]
					if strings.HasPrefix(nextTok, "--") && len(nextTok) > 2 {
						cand := strings.SplitN(nextTok[2:], "=", 2)[0]
						if _, isKnownOpt := AllOptions[cand]; isKnownOpt {
							return nil, UsageField("", "--"+name, "requires a value before "+nextTok,
								"选项 --"+name+" 缺少参数值（紧随其后的 "+nextTok+" 是另一个选项；若值本身以 -- 开头请改写为 --"+name+"="+nextTok+"）", nil)
						}
					}
					i++
					val = nextTok
				}
				values[name] = val
			}
			continue
		}
		if strings.HasPrefix(tok, "-") && len(tok) > 1 {
			if unknownFlag == "" {
				unknownFlag = tok
			}
			continue
		}
		positionals = append(positionals, tok)
	}

	req := &Request{
		Opts:     map[string]any{},
		MaxBytes: DefaultMaxBytes,
	}

	if b, _ := values["pretty"].(bool); b {
		req.Pretty = true
	}
	if b, _ := values["raw"].(bool); b {
		req.Raw = true
	}
	if b, _ := values["response-schema"].(bool); b {
		req.ResponseSchema = true
	}
	if b, _ := values["sandbox"].(bool); b {
		req.Sandbox = true
	}
	if mbStr, ok := values["max-bytes"].(string); ok {
		n, err := parseIntRange(mbStr, MinMaxBytes, MaxAllowedBytes, "max-bytes", "")
		if err != nil {
			return nil, err
		}
		req.MaxBytes = n
	}

	// Support `browserctl sandbox ...` with global options before or after `sandbox`.
	if len(positionals) > 0 && positionals[0] == "sandbox" {
		helpAsked, _ := values["help"].(bool)
		if len(positionals) == 1 && !helpAsked {
			return nil, UsageField("sandbox", "subcommand", "start [--extensions] | stop | <command>", "请使用 browserctl sandbox start、stop 或浏览器子命令", nil)
		}
		if !helpAsked || len(positionals) > 1 {
			req.Sandbox = true
			positionals = positionals[1:]
		}
	}

	// Handle --version cleanly and reject mixing with subcommands.
	if v, _ := values["version"].(bool); v {
		if len(positionals) > 0 || unknownFlag != "" {
			return nil, UsageField("", "--version", "cannot combine --version with subcommands or other flags", "--version 不能与子命令混用", nil)
		}
		req.Name = "version"
		req.VersionOnly = true
		req.Effect = "read"
		return req, nil
	}

	// Handle --help cleanly.
	if h, _ := values["help"].(bool); h {
		req.Name = "help"
		req.Effect = "read"
		if len(positionals) > 0 {
			req.Args = []string{positionals[0]}
		}
		return req, nil
	}

	// Sandbox lifecycle shortcuts (`sandbox start [--extensions]`, `sandbox stop`).
	if req.Sandbox && len(positionals) > 0 && (positionals[0] == "start" || positionals[0] == "stop") {
		sub := positionals[0]
		if unknownFlag != "" {
			return nil, UsageField("sandbox", "option", "allowed: --extensions (on start), --pretty", "未知选项", map[string]any{"allowed_options": []string{"--extensions", "--pretty"}})
		}
		if len(positionals) > 1 {
			return nil, UsageField("sandbox", "args", "sandbox start [--extensions] | sandbox stop", "sandbox "+sub+" 不接受额外位置参数", nil)
		}
		if sub == "stop" && values["extensions"] != nil {
			return nil, UsageField("sandbox", "--extensions", "only valid with sandbox start", "--extensions 仅适用于 sandbox start", nil)
		}
		for k := range values {
			if k != "extensions" && !AllOptions[k].Global {
				return nil, UsageField("sandbox", "--"+k, "unsupported for sandbox "+sub, "sandbox "+sub+" 不支持 --"+k, nil)
			}
		}
		req.Name = "sandbox-" + sub
		req.Args = []string{}
		req.Opts = values
		req.Effect = "local"
		return req, nil
	}

	name := "help"
	args := []string{}
	if len(positionals) > 0 {
		name = positionals[0]
		args = positionals[1:]
	}

	def, exists := Commands[name]
	if !exists {
		if unknownFlag != "" && len(positionals) == 0 {
			return nil, UsageField("", "option", "use --help to view valid global options and commands", "未知选项", map[string]any{
				"global_options": GlobalOptionNames,
			})
		}
		// Never echo untrusted raw input; return suggestions and valid command list!
		return nil, UsageField("", "command", "must be a valid subcommand", "未知命令", map[string]any{
			"suggestions":    closestCommands(name, 3),
			"valid_commands": CommandNames,
		})
	}

	if unknownFlag != "" {
		return nil, UsageField(name, "option", "must be an allowed option for "+name, "命令 "+name+" 不识别此选项", map[string]any{
			"allowed_options": commandAllowedFlags(def),
			"usage":           "browserctl " + name + " " + def.Args,
		})
	}

	// Check if flags were accidentally placed AFTER `--` (e.g., `fill @ref -- "-val" --session s`).
	if len(postDoubleDash) > 0 {
		for _, tok := range postDoubleDash {
			if strings.HasPrefix(tok, "--") && len(tok) > 2 {
				cand := strings.SplitN(tok[2:], "=", 2)[0]
				if _, isOpt := AllOptions[cand]; isOpt {
					// If positional count would overflow because of trailing flags after `--`, tell the agent directly!
					maxPos := maxPositionals(def)
					if len(args) > maxPos {
						return nil, UsageField(name, "--", "options must precede -- (or use --value for dash-prefixed text)",
							"检测到 -- 之后出现已知选项，请将 --session 等选项移到 -- 之前，或改用 --value", map[string]any{
								"usage": "browserctl " + name + " " + def.Args,
							})
					}
				}
			}
		}
	}

	// Validate every supplied option belongs to this command (or is global).
	for k, v := range values {
		if !HasOption(def, k) {
			extra := map[string]any{
				"allowed_options": commandAllowedFlags(def),
				"usage":           "browserctl " + name + " " + def.Args,
			}
			return nil, UsageField(name, "--"+k, "unsupported option for "+name, "命令 "+name+" 不支持 --"+k, extra)
		}
		if s, ok := v.(string); ok && s == "" && k != "value" && !(name == "extensions" && k == "filter") && k != "after" {
			// Allow empty string on `fill --value ""` (clears field) and `extensions search ""` (positional).
			return nil, UsageField(name, "--"+k, "non-empty value required", "--"+k+" 不能为空", nil)
		}
	}

	// Merge defaults (used by batch) + explicit values.
	opts := map[string]any{}
	for k, v := range defaults {
		if HasOption(def, k) {
			opts[k] = v
		}
	}
	for k, v := range values {
		if !AllOptions[k].Global || k == "operation-id" || k == "pretty" {
			opts[k] = v
		}
	}
	if envSession != "" && opts["tab"] == nil && opts["session"] == nil && opts["all-opened"] != true && HasOption(def, "session") {
		opts["session"] = envSession
	}

	// Semantic locator handling (--role/--name/--label/--text omits positional target).
	hasLocator := opts["role"] != nil || opts["name"] != nil || opts["label"] != nil || opts["text"] != nil
	if hasLocator {
		if !HasOption(def, "role") {
			return nil, UsageField(name, "locator", "semantic locators unsupported on "+name, "此命令不支持语义定位选项", nil)
		}
		groups := 0
		if opts["role"] != nil || opts["name"] != nil {
			groups++
		}
		if opts["label"] != nil {
			groups++
		}
		if opts["text"] != nil {
			groups++
		}
		if groups != 1 {
			return nil, UsageField(name, "locator", "choose one of (--role [--name]), --label, or --text", "请选择 --role 配合可选 --name、单独 --name、--label 或 --text", nil)
		}
		args = append([]string{""}, args...)
	}

	// Special ergonomic handling for `fill`: supports `fill <target> <text>`, `fill <target> --value <text>`, `fill <target> --stdin`.
	if name == "fill" {
		hasVal := opts["value"] != nil
		hasStdin, _ := opts["stdin"].(bool)
		if hasVal && hasStdin {
			return nil, UsageField(name, "--value/--stdin", "mutually exclusive", "--value 与 --stdin 不能同时使用", nil)
		}
		if hasVal || hasStdin {
			if len(args) != 1 {
				return nil, UsageField(name, "args", "fill <target> --value <text> | fill <target> --stdin", "使用 --value 或 --stdin 时只需提供目标元素（或使用语义定位器）", nil)
			}
			if hasVal {
				args = append(args, opts["value"].(string))
			} else {
				args = append(args, "")
			}
		} else if len(args) != 2 {
			return nil, UsageField(name, "args", "fill <target> <text> (or --value/--stdin)", "用法 browserctl fill <target> <text>", nil)
		}
	} else {
		// Standard positional arity check.
		minPos := minPositionals(def)
		maxPos := maxPositionals(def)
		if name == "click" || name == "hover" || name == "select" || name == "upload" || name == "drop" {
			// When semantic locator is NOT used, target is required.
			if !hasLocator && minPos == 0 {
				if name == "click" || name == "hover" {
					minPos = 1
				} else if name == "select" || name == "upload" || name == "drop" {
					minPos = 2
				}
			}
		}
		if len(args) < minPos || len(args) > maxPos {
			return nil, UsageField(name, "args", "browserctl "+name+" "+def.Args, "参数数量不匹配，用法: browserctl "+name+" "+def.Args, nil)
		}
	}

	// Common option value validations.
	if s, ok := opts["session"].(string); ok && !reSessionName.MatchString(s) {
		return nil, UsageField(name, "--session", "1-64 chars [a-zA-Z0-9][a-zA-Z0-9_.-]*", "任务名格式无效", nil)
	}
	if s, ok := opts["operation-id"].(string); ok && !reOpID.MatchString(s) {
		return nil, UsageField(name, "--operation-id", "1-128 chars [a-zA-Z0-9][a-zA-Z0-9_.-]*", "操作 ID 格式无效", nil)
	}
	if s, ok := opts["workspace"].(string); ok && !reSessionName.MatchString(s) {
		return nil, UsageField(name, "--workspace", "1-64 chars [a-zA-Z0-9][a-zA-Z0-9_.-]*", "工作组名格式无效", nil)
	}
	if name == "read" && opts["out"] != nil && (opts["offset"] != nil || opts["limit"] != nil) {
		return nil, UsageField(name, "--out", "cannot combine with --offset or --limit", "read --out 保存完整正文，不可与 --offset/--limit 同时使用", nil)
	}
	if name == "open" && opts["group"] != nil && opts["no-group"] == true {
		return nil, UsageField(name, "--group/--no-group", "mutually exclusive", "--group 与 --no-group 不能同时使用", nil)
	}
	if name == "close" && opts["all-opened"] == true {
		if opts["session"] != nil || opts["tab"] != nil {
			return nil, UsageField(name, "--all-opened", "cannot combine with --session or --tab", "--all-opened 不能与 --session 或 --tab 同时使用", nil)
		}
		if opts["allow-borrowed"] == true || opts["discard"] == true {
			return nil, UsageField(name, "--all-opened", "cannot combine with --allow-borrowed or --discard", "--all-opened 仅清理空闲自建标签，不能与 --allow-borrowed 或 --discard 同用", nil)
		}
	}
	if opts["tab"] != nil && opts["session"] != nil {
		return nil, UsageField(name, "--tab/--session", "mutually exclusive", "--tab 和 --session 不能同时使用", nil)
	}
	if tStr, ok := opts["tab"].(string); ok {
		n, err := parseIntRange(tStr, 1, 2147483647, "tab", name)
		if err != nil {
			return nil, err
		}
		opts["tab"] = strconv.Itoa(n)
	}
	if opts["session"] != nil && opts["tab"] == nil && HasOption(def, "tab") && name != "batch" && (opts["profile"] != nil || opts["browser"] != nil) {
		return nil, UsageField(name, "--profile/--browser", "cannot combine with already-bound --session", "已绑定的任务自带用户配置和浏览器信息", nil)
	}
	if (name == "use" || name == "forget") && opts["session"] == nil {
		return nil, UsageField(name, "--session", "required", "需要指定 --session", nil)
	}
	if name == "use" {
		n, err := parseIntRange(args[0], 1, 2147483647, "id", name)
		if err != nil {
			return nil, err
		}
		args[0] = strconv.Itoa(n)
	}
	if tStr, ok := opts["timeout"].(string); ok {
		n, err := parseIntRange(tStr, 1, 120, "timeout", name)
		if err != nil {
			return nil, err
		}
		opts["timeout"] = n
	}
	if oStr, ok := opts["offset"].(string); ok {
		n, err := parseIntRange(oStr, 0, 100000000, "offset", name)
		if err != nil {
			return nil, err
		}
		opts["offset"] = n
	}
	for k, maxV := range map[string]int{"jobs": 16, "pages": 500, "page": 100000} {
		if s, ok := opts[k].(string); ok {
			n, err := parseIntRange(s, 1, maxV, k, name)
			if err != nil {
				return nil, err
			}
			opts[k] = n
		}
	}
	if lStr, ok := opts["limit"].(string); ok {
		reading := name == "read" || name == "pdf-read" || name == "extract" || opts["read"] == true ||
			(name == "network" && len(args) > 0 && (args[0] == "detail" || args[0] == "body"))
		maxLim := 1000
		if reading {
			maxLim = 100000
		}
		n, err := parseIntRange(lStr, 1, maxLim, "limit", name)
		if err != nil {
			return nil, err
		}
		opts["limit"] = n
	}

	// Exclusive result checks & conditions.
	checksCount := 0
	for _, k := range []string{"after", "after-url", "after-visible", "after-response"} {
		if opts[k] != nil {
			checksCount++
		}
	}
	if checksCount > 1 {
		return nil, UsageField(name, "--after*", "at most one post-action check per call", "一次操作只能指定一种结果条件", nil)
	}
	if ar, ok := opts["after-response"].(string); ok {
		if !reResultCond.MatchString(ar) {
			return nil, UsageField(name, "--after-response", "format /pointer=value", "响应条件格式为 /字段=值，例如 /body/status=ok", nil)
		}
		opts["network"] = true
	}
	condCount := 0
	for _, k := range optConditions {
		if opts[k] != nil {
			condCount++
		}
	}
	if condCount > 1 {
		return nil, UsageField(name, "--if-*", "at most one condition per step", "每一步只能设置一个执行条件", nil)
	}
	if ir, ok := opts["if-result"].(string); ok && !reResultCond.MatchString(ir) {
		return nil, UsageField(name, "--if-result", "format /pointer=value", "条件格式为 /字段=值", nil)
	}

	// Command-specific validations.
	if err := validateCommandSpecific(name, &args, opts); err != nil {
		return nil, err
	}

	effect := def.Effect
	if name == "extract" && (opts["next"] != nil || opts["scroll"] == true) {
		effect = "input"
	}
	if name == "dialog" && len(args) > 0 && args[0] == "status" {
		effect = "read"
	}

	req.Name = name
	req.Args = args
	req.Opts = opts
	req.Effect = effect
	return req, nil
}

func validateCommandSpecific(name string, argsPtr *[]string, opts map[string]any) error {
	args := *argsPtr
	if opts["new-tab"] != nil {
		nt, _ := opts["new-tab"].(string)
		sess, _ := opts["session"].(string)
		if !reSessionName.MatchString(nt) || nt == sess {
			return UsageField(name, "--new-tab", "distinct valid session name", "需要另一个有效任务名", nil)
		}
		if opts["download"] == true {
			return UsageField(name, "--new-tab/--download", "mutually exclusive", "新标签和下载只能跟踪一种", nil)
		}
	}
	if opts["frame"] != nil && (opts["new-tab"] != nil || opts["download"] == true || opts["network"] == true) {
		return UsageField(name, "--frame", "incompatible with --new-tab/--download/--network", "框架内操作暂不支持标签、下载或网络跟踪", nil)
	}
	if opts["read"] == true && name == "click" && opts["download"] != true {
		return UsageField(name, "--read", "requires --download on click", "点击后读取需要同时指定 --download", nil)
	}
	if opts["directory"] == true && len(args) != 2 {
		return UsageField(name, "--directory", "exactly one directory path", "目录上传只接受一个目录", nil)
	}
	if f, ok := opts["format"].(string); ok && f != "text" && f != "article" && f != "markdown" {
		return UsageField(name, "--format", "text | article | markdown", "不支持的正文格式", nil)
	}
	if opts["full"] == true && opts["target"] != nil {
		return UsageField(name, "--full/--target", "mutually exclusive", "--full 与 --target 只能选择一个", nil)
	}
	if p, ok := opts["paper"].(string); ok && p != "a4" && p != "letter" && p != "legal" {
		return UsageField(name, "--paper", "a4 | letter | legal", "未知纸张尺寸", nil)
	}
	if s, ok := opts["scale"].(string); ok {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v < 0.1 || v > 2 {
			return UsageField(name, "--scale", "0.1 to 2", "PDF 缩放应在 0.1 到 2 之间", nil)
		}
		opts["scale"] = v
	}

	switch name {
	case "open", "go":
		if strings.HasPrefix(strings.ToLower(args[0]), "chrome://") {
			u := NormalizeInternalURL(args[0])
			if u == "" {
				return UsageField(name, "url", "valid non-command chrome:// URL", "需要有效的 chrome:// 页面地址，不能使用退出、重启或故障调试命令地址", nil)
			}
			args[0] = u
		} else {
			u, err := NormalizeWebURL(args[0], name)
			if err != nil {
				return err
			}
			args[0] = u
		}
	case "download":
		u, err := NormalizeWebURL(args[0], name)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return UsageField(name, "url", "http or https URL", "下载仅支持 HTTP(S) 网址", nil)
		}
		args[0] = u
		if len(args) > 1 {
			fn := args[1]
			if fn == "" || fn == "." || fn == ".." || strings.ContainsAny(fn, "/\\") {
				return UsageField(name, "name", "single filename without path separators", "请提供单个文件名", nil)
			}
		}
	case "downloads":
		if len(args) > 0 {
			n, err := parseIntRange(args[0], 1, 2147483647, "id", name)
			if err != nil {
				return err
			}
			args[0] = strconv.Itoa(n)
		} else if opts["wait"] == true || opts["read"] == true {
			return UsageField(name, "id", "required with --wait or --read", "等待或读取下载需要指定下载编号", nil)
		}
	case "eval":
		hasStdin := opts["stdin"] == true
		hasArg := len(args) > 0
		if hasStdin == hasArg {
			return UsageField(name, "expression/--stdin", "provide either expression arg or --stdin", "请提供 JS 表达式或 --stdin（二选一）", nil)
		}
		if out, ok := opts["out"].(string); ok {
			low := strings.ToLower(out)
			if !strings.HasSuffix(low, ".json") && !strings.HasSuffix(low, ".csv") && !strings.HasSuffix(low, ".xlsx") && !strings.HasSuffix(low, ".txt") {
				return UsageField(name, "--out", ".json | .csv | .xlsx | .txt", "eval --out 支持 .json、.csv、.xlsx 或 .txt", nil)
			}
		}
	case "exec":
		srcCount := 0
		if opts["file"] != nil {
			srcCount++
		}
		if opts["stdin"] == true {
			srcCount++
		}
		if len(args) > 0 {
			srcCount++
		}
		if srcCount != 1 {
			return UsageField(name, "script/--file/--stdin", "provide exactly one of script arg, --file, or --stdin", "请提供脚本正文、--file 或 --stdin（三选一）", nil)
		}
		if out, ok := opts["out"].(string); ok {
			low := strings.ToLower(out)
			if !strings.HasSuffix(low, ".json") && !strings.HasSuffix(low, ".csv") && !strings.HasSuffix(low, ".xlsx") && !strings.HasSuffix(low, ".txt") {
				return UsageField(name, "--out", ".json | .csv | .xlsx | .txt", "exec --out 支持 .json、.csv、.xlsx 或 .txt", nil)
			}
		}
	case "label":
		if len(args) > 0 && !reLabel.MatchString(args[0]) {
			return UsageField(name, "name", "1-64 chars [a-zA-Z0-9._-]", "配置别名格式无效", nil)
		}
	case "pin", "mute":
		if args[0] != "on" && args[0] != "off" {
			return UsageField(name, "state", "on | off", "请输入 on 或 off", nil)
		}
	case "zoom":
		if len(args) > 0 {
			v, err := strconv.ParseFloat(args[0], 64)
			if err != nil || v < 0.25 || v > 5 {
				return UsageField(name, "factor", "0.25 to 5", "缩放比例应在 0.25 和 5 之间", nil)
			}
			opts["_zoomFactor"] = v
		}
	case "scroll":
		if args[0] != "up" && args[0] != "down" && args[0] != "left" && args[0] != "right" {
			return UsageField(name, "direction", "up | down | left | right", "滚动方向无效", nil)
		}
		if len(args) > 1 {
			n, err := parseIntRange(args[1], 1, 100000, "pixels", name)
			if err != nil {
				return err
			}
			opts["_pixels"] = n
		}
	case "dialog":
		if !((args[0] == "status" && len(args) == 1) || args[0] == "accept" || (args[0] == "dismiss" && len(args) == 1)) {
			return UsageField(name, "operation", "status | accept [text] | dismiss", "弹窗操作无效", nil)
		}
	case "wait":
		valid := ((args[0] == "ready" || args[0] == "change") && len(args) == 1) ||
			((args[0] == "text" || args[0] == "url" || args[0] == "visible" || args[0] == "hidden") && len(args) == 2 && args[1] != "")
		if !valid {
			return UsageField(name, "condition", "ready | change | text <v> | url <v> | visible <css> | hidden <css>", "等待条件无效", nil)
		}
	case "debug":
		if len(args) > 0 && args[0] != "connect" && args[0] != "status" && args[0] != "disconnect" {
			return UsageField(name, "operation", "connect | status | disconnect", "请选择 connect、status 或 disconnect", nil)
		}
	case "operations":
		if (args[0] != "status" && args[0] != "list") || (args[0] == "status" && len(args) != 2) || (args[0] == "list" && len(args) != 1) {
			return UsageField(name, "operation", "status <id> | list", "请使用 operations status ID 或 operations list", nil)
		}
	case "console":
		if (args[0] != "start" && args[0] != "list" && args[0] != "clear" && args[0] != "stop") || (opts["limit"] != nil && args[0] != "list") {
			return UsageField(name, "operation", "start | list [--limit N] | clear | stop", "控制台命令参数无效", nil)
		}
	case "cdp":
		if !reCDPMethod.MatchString(args[0]) {
			return UsageField(name, "method", "Domain.method", "无效的调试方法名", nil)
		}
		if reBlockedCDP.MatchString(args[0]) {
			return UsageField(name, "method", "tab-scoped safe CDP method only", "不允许跨标签、关闭标签或改动浏览器全局状态的调试命令", nil)
		}
		rawParams := "{}"
		if len(args) > 1 {
			rawParams = args[1]
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(rawParams), &obj); err != nil || obj == nil {
			return UsageField(name, "params", "JSON object", "params 必须是 JSON 对象", nil)
		}
		opts["_cdpParams"] = obj
	case "extract":
		kind := args[0]
		if kind != "links" && kind != "images" && kind != "list" && kind != "table" && kind != "article" && kind != "rows" {
			return UsageField(name, "kind", "links | images | list | table | article | rows", "不支持的提取类型", nil)
		}
		if (opts["scroll"] == true && opts["next"] != nil) || (opts["container"] != nil && opts["scroll"] != true) {
			return UsageField(name, "--next/--scroll", "choose either --next or --scroll [--container]", "请选择翻页或滚动采集", nil)
		}
		if opts["pages"] != nil && opts["next"] == nil && opts["scroll"] != true {
			return UsageField(name, "--pages", "requires --next or --scroll", "多页采集需要 --next 或 --scroll", nil)
		}
		if (kind == "rows" && (opts["target"] == nil || opts["fields"] == nil)) || (opts["fields"] != nil && kind != "rows") {
			return UsageField(name, "--target/--fields", "rows requires both --target and --fields", "rows 提取需要同时指定 --target 和 --fields", nil)
		}
		if fStr, ok := opts["fields"].(string); ok {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(fStr), &parsed); err != nil || len(parsed) == 0 {
				return UsageField(name, "--fields", "non-empty JSON object of CSS or [CSS, attr]", "字段映射必须是 JSON 对象", nil)
			}
			for _, v := range parsed {
				switch tv := v.(type) {
				case string:
					if tv == "" {
						return UsageField(name, "--fields", "non-empty selector", "字段选择器不能为空", nil)
					}
				case []any:
					if len(tv) != 2 {
						return UsageField(name, "--fields", "[CSS, attr]", "数组字段格式为 [CSS选择器, 属性名]", nil)
					}
					s0, ok0 := tv[0].(string)
					s1, ok1 := tv[1].(string)
					if !ok0 || !ok1 || s0 == "" || s1 == "" {
						return UsageField(name, "--fields", "[CSS, attr]", "数组字段格式为 [CSS选择器, 属性名]", nil)
					}
				default:
					return UsageField(name, "--fields", "CSS or [CSS, attr]", "每个字段值必须为 CSS 或 [CSS, 属性名]", nil)
				}
			}
			opts["fields"] = parsed
		}
		if out, ok := opts["out"].(string); ok {
			low := strings.ToLower(out)
			if !strings.HasSuffix(low, ".json") && !strings.HasSuffix(low, ".csv") && !strings.HasSuffix(low, ".xlsx") {
				return UsageField(name, "--out", ".json | .csv | .xlsx", "输出支持 .json、.csv 和 .xlsx", nil)
			}
		}
	case "bulk":
		if opts["file"] != nil && len(args) > 0 {
			return UsageField(name, "plan/--file", "provide either inline plan or --file", "请只提供计划文件或内联计划", nil)
		}
		if opts["resume"] == true && opts["checkpoint"] == nil {
			return UsageField(name, "--resume", "requires --checkpoint", "继续批量任务需要 --checkpoint", nil)
		}
		if opts["resume"] == true && opts["dry-run"] == true {
			return UsageField(name, "--resume/--dry-run", "mutually exclusive", "预览不读取恢复进度", nil)
		}
		if out, ok := opts["out"].(string); ok {
			low := strings.ToLower(out)
			if !strings.HasSuffix(low, ".json") && !strings.HasSuffix(low, ".csv") && !strings.HasSuffix(low, ".xlsx") {
				return UsageField(name, "--out", ".json | .csv | .xlsx", "输出支持 .json、.csv 和 .xlsx", nil)
			}
		}
	case "workspace":
		if !reSessionName.MatchString(args[0]) {
			return UsageField(name, "name", "1-64 chars [a-zA-Z0-9][a-zA-Z0-9_.-]*", "工作组名无效", nil)
		}
	case "recover":
		if opts["session"] == nil {
			return UsageField(name, "--session", "required", "recover 需要指定 --session", nil)
		}
		if len(args) > 0 && !rePositiveInt.MatchString(args[0]) {
			return UsageField(name, "id", "positive tab ID", "标签编号必须是正整数", nil)
		}
	case "pdf-image":
		if opts["page"] == nil {
			return UsageField(name, "--page", "required (1-based page number)", "请用 --page 指定页码", nil)
		}
	case "network":
		if err := validateNetwork(args, opts); err != nil {
			return err
		}
	case "extensions":
		if err := validateExtensions(argsPtr, opts); err != nil {
			return err
		}
	}
	*argsPtr = args
	return nil
}

func validateNetwork(args []string, opts map[string]any) error {
	op := args[0]
	spec, ok := NetworkSubops[op]
	if !ok {
		keys := make([]string, 0, len(NetworkSubops))
		for k := range NetworkSubops {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return UsageField("network", "operation", "valid network subcommand", "未知网络操作", map[string]any{"valid_operations": keys})
	}
	subArgs := args[1:]
	arity := 0
	if spec.Args != "" {
		arity = len(strings.Fields(spec.Args))
	}
	if len(subArgs) > arity || (len(subArgs) < arity && !strings.HasPrefix(spec.Args, "[")) {
		return UsageField("network", "args", "browserctl network "+op+" "+spec.Args, "参数数量不匹配", nil)
	}
	if op != "export" {
		for _, id := range subArgs {
			if !reNetID.MatchString(id) {
				return UsageField("network", "id", "request ID from network list", "请提供 network list 返回的请求 ID", nil)
			}
		}
	}
	allowed := map[string]bool{}
	for _, o := range spec.Options {
		allowed[o] = true
	}
	for _, k := range []string{"api", "method", "status", "type", "since", "path", "out", "offset", "limit", "filter", "dry-run"} {
		if opts[k] != nil && !allowed[k] {
			return UsageField("network", "--"+k, "not supported by network "+op, "network "+op+" 不支持 --"+k, nil)
		}
	}
	if m, ok := opts["method"].(string); ok && !reNetMethod.MatchString(m) {
		return UsageField("network", "--method", "HTTP method", "请提供有效 HTTP 方法", nil)
	}
	if st, ok := opts["status"].(string); ok && !reNetStatus.MatchString(strings.ToLower(st)) {
		return UsageField("network", "--status", "status code, 1xx-5xx, or failed", "请提供状态码、状态码范围或 failed", nil)
	}
	if tp, ok := opts["type"].(string); ok {
		if op == "messages" {
			low := strings.ToLower(tp)
			if low != "websocket" && low != "eventsource" {
				return UsageField("network", "--type", "WebSocket | EventSource", "messages 仅支持 WebSocket 或 EventSource", nil)
			}
		}
	}
	if sc, ok := opts["since"].(string); ok {
		if !reNetSince.MatchString(sc) {
			return UsageField("network", "--since", "unix timestamp seconds from mark", "请使用 mark 返回的时间秒数", nil)
		}
		v, _ := strconv.ParseFloat(sc, 64)
		opts["since"] = v
	}
	if p, ok := opts["path"].(string); ok {
		if !strings.HasPrefix(p, "/") || invalidTildeEscape(p) {
			return UsageField("network", "--path", "JSON Pointer starting with /", "请使用 / 开头的合法 JSON Pointer", nil)
		}
	}
	if op == "export" {
		low := strings.ToLower(subArgs[0])
		if !strings.HasSuffix(low, ".har") && !strings.HasSuffix(low, ".json") && !strings.HasSuffix(low, ".csv") {
			return UsageField("network", "file", ".har | .json | .csv", "导出路径须以 .har、.json 或 .csv 结尾", nil)
		}
	}
	if out, ok := opts["out"].(string); ok {
		low := strings.ToLower(out)
		if (!strings.HasSuffix(low, ".txt") && !strings.HasSuffix(low, ".json") && !strings.HasSuffix(low, ".csv") && !strings.HasSuffix(low, ".xlsx")) || opts["offset"] != nil || opts["limit"] != nil {
			return UsageField("network", "--out", ".json/.csv/.xlsx/.txt and mutually exclusive with --offset/--limit", "保存完整结果请用 --out .json/.csv/.xlsx/.txt 且不可同时分页", nil)
		}
	}
	return nil
}

func invalidTildeEscape(p string) bool {
	for i := 0; i < len(p); i++ {
		if p[i] == '~' {
			if i+1 >= len(p) || (p[i+1] != '0' && p[i+1] != '1') {
				return true
			}
		}
	}
	return false
}

func validateExtensions(argsPtr *[]string, opts map[string]any) error {
	args := *argsPtr
	if len(args) == 0 {
		args = []string{"list"}
	}
	op := args[0]
	spec, ok := ExtensionSubops[op]
	if !ok {
		keys := make([]string, 0, len(ExtensionSubops))
		for k := range ExtensionSubops {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return UsageField("extensions", "operation", "valid extensions subcommand", "未知扩展管理操作", map[string]any{"valid_operations": keys})
	}
	var val string
	hasVal := len(args) > 1
	if hasVal {
		val = args[1]
	}
	if (strings.HasPrefix(spec.Args, "<") && !hasVal) || (spec.Args == "" && hasVal) ||
		(hasVal && ((op != "search" && strings.TrimSpace(val) == "") || hasControlChar(val))) ||
		(spec.Args == "<on|off>" && val != "on" && val != "off") ||
		(op == "uninstall" && !reExtID.MatchString(val)) {
		return UsageField("extensions", "args", strings.TrimSpace("browserctl extensions "+op+" "+spec.Args), "扩展命令参数无效", nil)
	}
	if opts["filter"] != nil && op != "list" {
		return UsageField("extensions", "--filter", "only valid for extensions list", "--filter 只适用于 extensions list", nil)
	}
	if opts["dry-run"] == true && (op == "list" || op == "info" || op == "permissions" || op == "settings") {
		return UsageField("extensions", "--dry-run", "operation is already read-only", "extensions "+op+" 本身只读", nil)
	}
	if via, ok := opts["via"].(string); ok {
		validVia := false
		for _, v := range spec.Via {
			if v == via {
				validVia = true
			}
		}
		if !validVia {
			return UsageField("extensions", "--via", "allowed: "+strings.Join(spec.Via, ", "), op+" 不支持此 --via 通道", nil)
		}
		if op == "load-unpacked" && ((hasVal && via != "cdp") || (!hasVal && via != "ui")) {
			return UsageField("extensions", "--via", "cdp requires directory, ui takes no directory", "用 cdp 加载需指定目录，ui 仅打开选择框", nil)
		}
	}
	if opts["browser"] != nil || opts["profile"] != nil {
		supportsNative := false
		for _, v := range spec.Via {
			if v == "native" {
				supportsNative = true
			}
		}
		if !supportsNative || (opts["via"] != nil && opts["via"] != "native") {
			return UsageField("extensions", "--profile/--browser", "only supported with --via native", "只有 native 通道支持 --profile 和 --browser", nil)
		}
	}
	*argsPtr = args
	return nil
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 {
			return true
		}
	}
	return false
}

func parseIntRange(s string, minV, maxV int, field, cmd string) (int, error) {
	if !reDigits.MatchString(s) {
		return 0, UsageField(cmd, "--"+field, "integer between "+strconv.Itoa(minV)+" and "+strconv.Itoa(maxV), field+" 必须是整数", nil)
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < minV || n > maxV {
		return 0, UsageField(cmd, "--"+field, "integer between "+strconv.Itoa(minV)+" and "+strconv.Itoa(maxV), field+" 超出允许范围", nil)
	}
	return n, nil
}

func minPositionals(def CommandSpec) int {
	n := 0
	for _, p := range strings.Fields(def.Args) {
		if strings.HasPrefix(p, "<") {
			n++
		}
	}
	return n
}

func maxPositionals(def CommandSpec) int {
	if def.Name == "upload" || def.Name == "drop" {
		return 501
	}
	return len(strings.Fields(def.Args))
}

func commandAllowedFlags(def CommandSpec) []string {
	out := make([]string, 0, len(def.Options))
	for _, o := range def.Options {
		out = append(out, "--"+o)
	}
	sort.Strings(out)
	return out
}

func closestCommands(input string, limit int) []string {
	type cand struct {
		name string
		dist int
	}
	in := strings.ToLower(input)
	cands := make([]cand, 0, len(CommandNames))
	for _, name := range CommandNames {
		d := levenshtein(in, name)
		if strings.HasPrefix(name, in) || strings.Contains(name, in) {
			d = 0
		}
		if d <= 3 {
			cands = append(cands, cand{name, d})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].dist != cands[j].dist {
			return cands[i].dist < cands[j].dist
		}
		return cands[i].name < cands[j].name
	})
	out := make([]string, 0, min(limit, len(cands)))
	for i := 0; i < len(cands) && i < limit; i++ {
		out = append(out, cands[i].name)
	}
	return out
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			m := prev[j] + 1
			if curr[j-1]+1 < m {
				m = curr[j-1] + 1
			}
			if prev[j-1]+cost < m {
				m = prev[j-1] + cost
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}

// CompileBatch validates a JSON array of argv arrays before dispatching any step.
func CompileBatch(raw string, defaults map[string]any) ([]*Request, error) {
	var steps [][]string
	if err := json.Unmarshal([]byte(raw), &steps); err != nil {
		return nil, UsageField("batch", "steps", "JSON array of argv string arrays", "批处理输入必须是 JSON 字符串二维数组", nil)
	}
	if len(steps) == 0 || len(steps) > 100 {
		return nil, UsageField("batch", "steps", "1 to 100 steps", "每批需要 1 到 100 步", nil)
	}
	opened := false
	closed := false
	compiled := make([]*Request, 0, len(steps))
	for i, argv := range steps {
		if len(argv) == 0 {
			return nil, UsageField("batch", "steps", "non-empty argv array", "每一步都应是非空参数字符串数组", map[string]any{"index": i})
		}
		stepDefaults := defaults
		if opened {
			stepDefaults = map[string]any{}
			if defaults["session"] != nil {
				stepDefaults["session"] = defaults["session"]
			}
			if defaults["timeout"] != nil {
				stepDefaults["timeout"] = defaults["timeout"]
			}
		}
		step, err := Parse(argv, stepDefaults, "")
		if err != nil {
			f := AsFailure(err)
			f.Details["index"] = i
			return nil, f
		}
		def := Commands[step.Name]
		if HasOption(def, "tab") && step.Name != "batch" &&
			(closed || (!opened && defaults["tab"] == nil && defaults["session"] == nil)) {
			return nil, UsageField("batch", "steps", "specify target at batch level or start with open and close last",
				"请在外层指定目标或先 open，并在最后关闭标签", map[string]any{"index": i})
		}
		if step.Name == "open" {
			if i > 0 || defaults["tab"] != nil {
				return nil, UsageField("batch", "steps", "open allowed only as step 0 without --tab", "批处理仅允许在第一步新建标签", map[string]any{"index": i})
			}
			opened = true
		}
		if step.Name == "close" {
			if step.Opts["all-opened"] == true {
				return nil, UsageField("close", "--all-opened", "must be run standalone outside batch", "批处理内不支持 close --all-opened", map[string]any{"index": i})
			}
			closed = true
		}
		switch step.Name {
		case "extensions", "debug":
			return nil, UsageField(step.Name, "batch", "must be run standalone", "扩展管理和浏览器调试连接操作须单独执行", map[string]any{"index": i})
		case "batch", "bulk", "workspace", "recover", "cleanup", "use", "forget", "pause", "resume", "setup", "sandbox":
			return nil, UsageField("batch", "steps", "command disallowed inside batch", "批处理不可嵌套、改绑、暂停或恢复任务", map[string]any{"index": i})
		}
		for _, k := range optRouting {
			if step.Opts[k] != nil && step.Opts[k] != defaults[k] {
				return nil, UsageField("batch", "--"+k, "specify routing options at outer batch command", "批处理的目标应在外层指定", map[string]any{"index": i})
			}
		}
		compiled = append(compiled, step)
	}
	return compiled, nil
}
