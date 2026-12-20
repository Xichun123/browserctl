package page

import (
	"fmt"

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
		fn := fmt.Sprintf(`function(){ const r = this.getBoundingClientRect(); const cs = getComputedStyle(this); return { x: r.left + parseFloat(cs.borderLeftWidth||0) + parseFloat(cs.paddingLeft||0) + %f, y: r.top + parseFloat(cs.borderTopWidth||0) + parseFloat(cs.paddingTop||0) + %f }; }`, x, y)
		callRes, err := chrome.CDP("Runtime.callFunctionOn", map[string]any{"objectId": oid, "functionDeclaration": fn, "returnByValue": true})
		if err != nil {
			return x, y, nil
		}
		ro, err := ResultOf(callRes)
		if err != nil {
			return x, y, nil
		}
		pt, _ := ro["value"].(map[string]any)
		rx, _ := numOf(pt["x"])
		ry, _ := numOf(pt["y"])
		return rx, ry, nil
	}

	return &child, nil
}
