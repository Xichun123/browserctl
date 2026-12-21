package page

import (
	"fmt"
	"strings"

	"github.com/Xichun123/browserctl/internal/bridge"
	"github.com/Xichun123/browserctl/internal/contract"
)

func SelectFrame(chrome *bridge.Chrome, selector string) (*bridge.Chrome, error) {
	raw, err := chrome.Command("frames", nil)
	if err != nil {
		return nil, err
	}
	arr, _ := raw.([]any)
	var hits []map[string]any
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if strOf(m["id"]) == selector || strOf(m["name"]) == selector {
			hits = append(hits, m)
		}
	}
	if len(hits) == 0 {
		return nil, contract.NewFailure("FRAME_NOT_FOUND", "没有找到匹配的框架", "先执行 browserctl frames 查看可用框架", map[string]any{"dispatched": false})
	}
	if len(hits) > 1 {
		return nil, contract.NewFailure("AMBIGUOUS_FRAME", "多个框架名称相同，请使用框架 ID", "先执行 browserctl frames", map[string]any{"dispatched": false})
	}
	fr := hits[0]
	id := strOf(fr["id"])
	parentID := strOf(fr["parentId"])
	if parentID == "" {
		return chrome, nil
	}
	owner := strOf(fr["owner"])

	child := *chrome
	child.Frame = id
	child.FrameOwner = owner
	if owner != "" {
		child.CustomCDP = func(method string, params map[string]any) (map[string]any, error) {
			raw, err := chrome.Command("frameCommand", map[string]any{"owner": owner, "method": method, "params": params})
			if err != nil {
				return nil, err
			}
			m, _ := raw.(map[string]any)
			return m, nil
		}
		child.CustomSequence = func(steps [][]any) ([]map[string]any, error) {
			out := make([]map[string]any, 0, len(steps))
			for _, st := range steps {
				mName, _ := st[0].(string)
				mParams, _ := st[1].(map[string]any)
				r, err := child.CustomCDP(mName, mParams)
				if err != nil {
					if f := contract.AsFailure(err); f.Code == "DIALOG_OPEN" && strings.HasPrefix(mName, "Input.") {
						if dlg, ok := f.Details["dialog"].(map[string]any); ok && dlg != nil {
							child.OpenedDialog = dlg
							return out, nil
						}
					}
					return nil, err
				}
				out = append(out, r)
			}
			return out, nil
		}
	} else {
		// Same-process iframe: create isolated world or evaluate via Page.createIsolatedWorld.
		world, err := chrome.CDP("Page.createIsolatedWorld", map[string]any{"frameId": id, "worldName": "browserctl"})
		if err != nil {
			return nil, err
		}
		ctxID := world["executionContextId"]
		child.CustomCDP = func(method string, params map[string]any) (map[string]any, error) {
			p2 := make(map[string]any, len(params)+1)
			for k, v := range params {
				p2[k] = v
			}
			if method == "Runtime.evaluate" {
				p2["contextId"] = ctxID
			} else if method == "Accessibility.getFullAXTree" {
				if _, has := p2["frameId"]; !has {
					p2["frameId"] = id
				}
			}
			return chrome.CDP(method, p2)
		}
		child.CustomSequence = func(steps [][]any) ([]map[string]any, error) {
			out := make([]map[string]any, 0, len(steps))
			for _, st := range steps {
				mName, _ := st[0].(string)
				mParams, _ := st[1].(map[string]any)
				r, err := child.CustomCDP(mName, mParams)
				if err != nil {
					if f := contract.AsFailure(err); f.Code == "DIALOG_OPEN" && strings.HasPrefix(mName, "Input.") {
						if dlg, ok := f.Details["dialog"].(map[string]any); ok && dlg != nil {
							child.OpenedDialog = dlg
							return out, nil
						}
					}
					return nil, err
				}
				out = append(out, r)
			}
			return out, nil
		}
	}

	child.ToRootFunc = func(x, y float64) (float64, float64, error) {
		own, err := chrome.CDP("DOM.getFrameOwner", map[string]any{"frameId": id})
		if err != nil {
			return x, y, nil
		}
		bid := own["backendNodeId"]
		res, err := chrome.CDP("DOM.resolveNode", map[string]any{"backendNodeId": bid})
		if err != nil {
			return x, y, nil
		}
		obj, _ := res["object"].(map[string]any)
		oid := strOf(obj["objectId"])
		if oid == "" {
			return x, y, nil
		}
		fn := fmt.Sprintf(`function(){
			const measure = () => {
				const r = this.getBoundingClientRect();
				const cs = getComputedStyle(this);
				const rx = r.left + parseFloat(cs.borderLeftWidth||0) + parseFloat(cs.paddingLeft||0) + %f;
				const ry = r.top + parseFloat(cs.borderTopWidth||0) + parseFloat(cs.paddingTop||0) + %f;
				if (!r.width || !r.height || rx < 0 || ry < 0 || rx >= innerWidth || ry >= innerHeight) return { error: 'NOT_VISIBLE' };
				const hit = document.elementFromPoint(rx, ry);
				if (!hit || (hit !== this && !this.contains(hit))) {
					const blocker = hit && { tag: hit.tagName?.toLowerCase(), id: hit.id || undefined,
						role: hit.getAttribute?.('role') || undefined, text: (hit.innerText || hit.textContent || '').trim().slice(0, 160) };
					return { error: 'OBSCURED', blocker };
				}
				return { x: rx, y: ry };
			};
			let pt = measure();
			if (pt.error) {
				this.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
				pt = measure();
			}
			return pt;
		}`, x, y)
		callRes, err := chrome.CDP("Runtime.callFunctionOn", map[string]any{"objectId": oid, "functionDeclaration": fn, "returnByValue": true})
		if err != nil {
			return x, y, nil
		}
		ro, err := ResultOf(callRes)
		if err != nil {
			return x, y, nil
		}
		pt, _ := ro["value"].(map[string]any)
		if errCode := strOf(pt["error"]); errCode != "" {
			details := map[string]any{"dispatched": false}
			if b, ok := pt["blocker"]; ok && b != nil {
				details["blocker"] = b
			}
			msg := prepareReasons[errCode]
			if msg == "" {
				msg = errCode
			}
			return 0, 0, contract.NewFailure(errCode, msg, "请检查页面滚动位置或遮挡层后重试", details)
		}
		rx, _ := numOf(pt["x"])
		ry, _ := numOf(pt["y"])
		return rx, ry, nil
	}

	return &child, nil
}
