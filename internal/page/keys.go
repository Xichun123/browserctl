package page

import (
	"strings"

	"github.com/Xichun123/browserctl/internal/contract"
)

type keyDef struct {
	Key  string
	Code string
	VK   int
	Text string
}

var namedKeys = map[string]keyDef{
	"enter":      {"Enter", "Enter", 13, "\r"},
	"tab":        {"Tab", "Tab", 9, ""},
	"escape":     {"Escape", "Escape", 27, ""},
	"esc":        {"Escape", "Escape", 27, ""},
	"backspace":  {"Backspace", "Backspace", 8, ""},
	"delete":     {"Delete", "Delete", 46, ""},
	"space":      {" ", "Space", 32, " "},
	"arrowup":    {"ArrowUp", "ArrowUp", 38, ""},
	"up":         {"ArrowUp", "ArrowUp", 38, ""},
	"arrowdown":  {"ArrowDown", "ArrowDown", 40, ""},
	"down":       {"ArrowDown", "ArrowDown", 40, ""},
	"arrowleft":  {"ArrowLeft", "ArrowLeft", 37, ""},
	"left":       {"ArrowLeft", "ArrowLeft", 37, ""},
	"arrowright": {"ArrowRight", "ArrowRight", 39, ""},
	"right":      {"ArrowRight", "ArrowRight", 39, ""},
	"home":       {"Home", "Home", 36, ""},
	"end":        {"End", "End", 35, ""},
	"pageup":     {"PageUp", "PageUp", 33, ""},
	"pagedown":   {"PageDown", "PageDown", 34, ""},
}

var modifierBits = map[string]int{
	"alt": 1, "option": 1,
	"control": 2, "ctrl": 2,
	"meta": 4, "cmd": 4, "command": 4,
	"shift": 8,
}

func KeyEvents(input string) ([][]any, error) {
	if input == "" || len(input) > 64 {
		return nil, contract.UsageField("press", "keys", "key name or Modifier+Key", "按键名称无效", nil)
	}
	parts := strings.Split(input, "+")
	if len(parts) > 5 {
		return nil, contract.UsageField("press", "keys", "at most 4 modifiers + 1 key", "组合键过多", nil)
	}
	modifiers := 0
	for i := 0; i < len(parts)-1; i++ {
		bit, ok := modifierBits[strings.ToLower(parts[i])]
		if !ok || (modifiers&bit) != 0 {
			return nil, contract.UsageField("press", "keys", "valid non-duplicate modifiers", "修饰键无效或重复", nil)
		}
		modifiers |= bit
	}
	raw := parts[len(parts)-1]
	low := strings.ToLower(raw)
	var def keyDef
	if d, ok := namedKeys[low]; ok {
		def = d
	} else if len([]rune(raw)) == 1 {
		r := []rune(raw)[0]
		if r < 32 || r > 126 {
			return nil, contract.UsageField("press", "keys", "printable ASCII or named key", "不支持该按键", nil)
		}
		code := ""
		vk := int(r)
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			up := strings.ToUpper(string(r))
			code = "Key" + up
			vk = int(up[0])
		} else if r >= '0' && r <= '9' {
			code = "Digit" + string(r)
		}
		txt := string(r)
		if modifiers&(1|2|4) != 0 {
			txt = ""
		}
		def = keyDef{Key: string(r), Code: code, VK: vk, Text: txt}
	} else if strings.HasPrefix(low, "f") && len(low) >= 2 && len(low) <= 3 {
		// F1-F12
		num := 0
		ok := true
		for _, c := range low[1:] {
			if c < '0' || c > '9' {
				ok = false
				break
			}
			num = num*10 + int(c-'0')
		}
		if !ok || num < 1 || num > 12 {
			return nil, contract.UsageField("press", "keys", "valid key name", "未知按键名称", nil)
		}
		u := strings.ToUpper(raw)
		def = keyDef{Key: u, Code: u, VK: 111 + num}
	} else {
		return nil, contract.UsageField("press", "keys", "valid key name (Enter, Tab, Escape, Control+a, etc.)", "未知按键名称", nil)
	}

	down := map[string]any{
		"type":                  "keyDown",
		"key":                   def.Key,
		"code":                  def.Code,
		"windowsVirtualKeyCode": def.VK,
		"nativeVirtualKeyCode":  def.VK,
		"modifiers":             modifiers,
	}
	if def.Text != "" && (modifiers&(1|2|4)) == 0 {
		down["text"] = def.Text
		down["unmodifiedText"] = def.Text
	} else {
		down["type"] = "rawKeyDown"
	}
	up := map[string]any{
		"type":                  "keyUp",
		"key":                   def.Key,
		"code":                  def.Code,
		"windowsVirtualKeyCode": def.VK,
		"nativeVirtualKeyCode":  def.VK,
		"modifiers":             modifiers,
	}
	return [][]any{
		{"Input.dispatchKeyEvent", down},
		{"Input.dispatchKeyEvent", up},
	}, nil
}
