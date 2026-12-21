package network

import (
	"bytes"
	"encoding/json"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const Mask = "[redacted]"

var (
	rePrivateSub       = regexp.MustCompile(`(?i)(passwd|passphrase|passcode|onetimecode|recoverycode|accesscode|loginname|bankaccount|secret|token|apikey|accesskey|privatekey|session|cookie|credential|bearer|signature|csrf|xsrf|verificationcode|securitycode|otp|nationalid|idcard|identitynumber|email|phone|mobile|address|密码|密钥|令牌|验证码|身份证|手机号|邮箱|住址|银行卡)`)
	rePrivateExact     = regexp.MustCompile(`(?i)^(key|sig|sid|jwt|pin|code|pass|pwd|password|tel|ticket|nonce|sso|state|realname|fullname|username|firstname|lastname|contact|dob|birthdate|clientid|cardno|cvv|ssn|setcookie|user|userid|account|accountid|ip|ipaddress|recipient|auth|authorization|收件人|联系人|联系电话|姓名)$`)
	reOpaque           = regexp.MustCompile(`(?i)([\w-]{32,}|[\w.+-]{1,100}@[\w.-]{1,160}\.[a-z]{2,}|(?:\d[ -]?){10,}|\beyJ[\w-]+\.[\w-]+\.)`)
	reVisibleQuery     = regexp.MustCompile(`(?i)^(p|page|pageSize|pageNo|pageIndex|size|limit|offset|skip|take|per_page|sort|order|direction|lang|locale|category|status|type|filter|from|to|date|start|end)$`)
	reSafeKey          = regexp.MustCompile(`^[\p{L}\d_.\[\]-]+$`)
	reSafeVal          = regexp.MustCompile(`^[\p{L}\d ._:-]{0,100}$`)
	reSafeExport       = regexp.MustCompile(`^[\p{L}_-][\p{L}\d._-]{0,39}$`)
	reSafeNumericIDKey = regexp.MustCompile(`(?i)(?:^|[_-])(?:id|ids|id_?str|cursor|ts|timestamp|time_?ms|epoch|snowflake|seq|sequence|version|rev|sku|asin|isbn|mid|tid|pid|cid|oid)$|(?:Id|IdStr|Cursor|Timestamp|TimeMs)$`)
	reBigDigits        = regexp.MustCompile(`^\d{10,30}$`)
	reKeyAssign        = regexp.MustCompile(`([\p{L}\d_.-]{1,80})["'\s]{0,16}[:=：]`)
	reBearerOrPem      = regexp.MustCompile(`(?i)\b(bearer|basic)\s+\S+|-----BEGIN [^\r\n]{0,80}KEY-----|(https?|wss?)://\S+[?#]`)
	reFourDigits       = regexp.MustCompile(`\d{4}`)
)

func stripNonAlphaNum(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func IsPrivateKey(key string) bool {
	plain := stripNonAlphaNum(key)
	if rePrivateExact.MatchString(plain) {
		return true
	}
	if rePrivateSub.MatchString(plain) {
		return true
	}
	low := strings.ToLower(plain)
	if strings.Contains(low, "password") || strings.Contains(low, "creditcard") || strings.Contains(low, "cardnumber") {
		return true
	}
	if strings.Contains(low, "auth") && !strings.Contains(low, "author") {
		return true
	}
	return false
}

func isOpaque(text string) bool {
	return reOpaque.MatchString(text)
}

func SafeURL(input string, exporting bool) string {
	if len(input) == 0 || len(input) > 32768 {
		return "about:blank"
	}
	u, err := url.Parse(input)
	if err != nil {
		return "about:blank"
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "ws" && scheme != "wss" {
		return "about:blank"
	}
	rawParts := strings.Split(u.Path, "/")
	parts := make([]string, len(rawParts))
	for i, p := range rawParts {
		dec, err := url.PathUnescape(p)
		if err != nil {
			parts[i] = Mask
		} else {
			parts[i] = dec
		}
	}
	outParts := make([]string, len(parts))
	for i, part := range parts {
		if part == "" {
			continue
		}
		prevPrivate := i > 0 && IsPrivateKey(parts[i-1])
		hasUnsafe := strings.ContainsAny(part, ";=:@?#%/ \t\r\n")
		if isOpaque(part) || prevPrivate || hasUnsafe || (exporting && (!reSafeExport.MatchString(part) || reFourDigits.MatchString(part))) {
			outParts[i] = Mask
		} else {
			outParts[i] = url.PathEscape(part)
		}
	}
	res := u.Scheme + "://" + u.Host + strings.Join(outParts, "/")
	if !exporting && u.RawQuery != "" {
		q := url.Values{}
		for k, vals := range u.Query() {
			safeK := len(k) < 100 && !isOpaque(k) && reSafeKey.MatchString(k)
			visible := reVisibleQuery.MatchString(k) && !IsPrivateKey(k)
			outK := Mask
			if safeK {
				outK = k
			}
			for _, v := range vals {
				if safeK && visible && !isOpaque(v) && reSafeVal.MatchString(v) {
					q.Add(outK, v)
				} else {
					q.Add(outK, Mask)
				}
			}
		}
		if enc := q.Encode(); enc != "" {
			res += "?" + enc
		}
	}
	return res
}

func SafeText(value string) string {
	low := strings.ToLower(value)
	if (strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "ws://") || strings.HasPrefix(low, "wss://")) && !strings.ContainsAny(value, " \t\r\n") {
		return SafeURL(value, false)
	}
	if isOpaque(value) || reBearerOrPem.MatchString(value) {
		return Mask
	}
	if strings.ContainsAny(value, ":=：") {
		for _, m := range reKeyAssign.FindAllStringSubmatch(value, -1) {
			if len(m) > 1 && IsPrivateKey(m[1]) {
				return Mask
			}
		}
	}
	return value
}

// ParseJSONPreserveBigInt decodes JSON while keeping integers beyond JS MAX_SAFE_INTEGER as exact strings.
func ParseJSONPreserveBigInt(text string) (any, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return normalizeNumbers(v), nil
}

const maxSafeInt = 9007199254740991

func normalizeNumbers(v any) any {
	switch tv := v.(type) {
	case json.Number:
		s := tv.String()
		if !strings.ContainsAny(s, ".eE") {
			if i, err := strconv.ParseInt(s, 10, 64); err == nil {
				if i >= -maxSafeInt && i <= maxSafeInt {
					return i
				}
				return s
			}
			return s
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return s
		}
		return f
	case []any:
		for i, item := range tv {
			tv[i] = normalizeNumbers(item)
		}
		return tv
	case map[string]any:
		for k, item := range tv {
			tv[k] = normalizeNumbers(item)
		}
		return tv
	default:
		return v
	}
}

// Scrub redacts sensitive fields and opaque tokens while bounding depth and node budget.
func Scrub(value any, budget int) (any, bool) {
	if budget <= 0 {
		budget = 250000
	}
	ok := true
	var visit func(node any, depth int, key string) any
	visit = func(node any, depth int, key string) any {
		budget--
		if budget < 0 || depth > 64 {
			ok = false
			return nil
		}
		switch tv := node.(type) {
		case string:
			if !IsPrivateKey(key) && reSafeNumericIDKey.MatchString(key) && reBigDigits.MatchString(tv) {
				return tv
			}
			return SafeText(tv)
		case []any:
			out := make([]any, len(tv))
			for i, item := range tv {
				out[i] = visit(item, depth+1, "")
				if !ok {
					return nil
				}
			}
			return out
		case map[string]any:
			if len(tv) > budget {
				ok = false
				return nil
			}
			hiddenVal := false
			for _, labelKey := range []string{"name", "key"} {
				if s, isStr := tv[labelKey].(string); isStr && IsPrivateKey(s) {
					hiddenVal = true
				}
			}
			out := make(map[string]any, len(tv))
			for k, item := range tv {
				name := k
				if isOpaque(k) || len(k) > 256 {
					name = Mask
				}
				publicCode := false
				if strings.ToLower(k) == "code" {
					switch n := item.(type) {
					case int64:
						publicCode = n >= 0 && n <= 599
					case float64:
						publicCode = n >= 0 && n <= 599
					}
				}
				if (IsPrivateKey(k) && !publicCode) || name == Mask || (hiddenVal && k == "value") {
					budget--
					if budget < 0 {
						ok = false
						return nil
					}
					out[name] = Mask
				} else {
					out[name] = visit(item, depth+1, k)
					if !ok {
						return nil
					}
				}
			}
			return out
		default:
			return node
		}
	}
	res := visit(value, 0, "")
	return res, ok
}
