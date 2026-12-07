// Package radix 提供路由匹配内核。
//
// 实现是「按路径段切分的前缀树」：静态段优先、参数段 :name 兜底、
// "*" 通配方法、HEAD 自动回退 GET。匹配过程不分配（路径变量表在
// 遇到第一个参数时才创建）。
//
// 说明：包注释曾承诺「M2 替换为压缩前缀树 + 正则约束 + 可选变量
// [:name]」，三者均未实现且无排期（全量审查 Y1 裁决，见
// docs/full-review-plan-v1.0.md）；TP 的 [:name] 可选变量同样不支持，
// 勿据此做迁移决策。若未来引入压缩树，对外接口保持不变。
package radix

import (
	"fmt"
	"sort"
	"strings"
)

type node struct {
	static   map[string]*node
	param    *node
	paramKey string
	handlers map[string]any // method -> handler；"*" 表示不区分方法
}

func newNode() *node {
	return &node{static: map[string]*node{}, handlers: map[string]any{}}
}

// Tree 是一个按方法隔离的路由树。
type Tree struct {
	root *node
}

// New 创建一棵空树。
func New() *Tree { return &Tree{root: newNode()} }

// Add 注册一条路由。path 支持 /user/:id 形式。
func (t *Tree) Add(method, path string, handler any) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	cur := t.root
	for {
		seg, rest := nextSeg(path)
		if seg == "" {
			break
		}
		path = rest

		if seg[0] == ':' {
			key := seg[1:]
			if cur.param == nil {
				cur.param = newNode()
				cur.paramKey = key
			} else if cur.paramKey != key {
				// Y2：同位置参数段重名（/user/:id 与 /user/:uid）此前
				// 静默保留首个 key，后注册者的参数名永远取不到值——
				// 与别名成环同属注册期配置事故，fail-fast 直接 panic。
				panic(fmt.Sprintf("rise: radix 同位置参数段重名: :%s 与 :%s 冲突（%s）",
					cur.paramKey, key, path))
			}
			cur = cur.param
			continue
		}
		child, ok := cur.static[seg]
		if !ok {
			child = newNode()
			cur.static[seg] = child
		}
		cur = child
	}
	cur.handlers[method] = handler
}

// Match 返回命中的 handler、路径变量与是否命中。
// 无参数路由时 vars 为 nil，不产生分配。
func (t *Tree) Match(method, path string) (any, map[string]string, bool) {
	var vars map[string]string
	n, ok := t.walk(t.root, path, &vars)
	if !ok {
		return nil, nil, false
	}
	if h, ok := n.handlers[method]; ok {
		return h, vars, true
	}
	if h, ok := n.handlers["*"]; ok {
		return h, vars, true
	}
	// Y7：HEAD 回退 GET——HTTP 语义要求 HEAD 的响应头与 GET 一致（无 body）。
	// 注册了 HEAD 专属 handler 时上面按 method 命中已优先，这里只兜底。
	if method == "HEAD" {
		if h, ok := n.handlers["GET"]; ok {
			return h, vars, true
		}
	}
	return nil, nil, false
}

func (t *Tree) walk(n *node, path string, vars *map[string]string) (*node, bool) {
	seg, rest := nextSeg(path)

	if seg == "" {
		// seg=="" 有两种来源，必须区分：
		//   rest==""  路径真正消费完（含 "/user/" 这类尾斜杠），维持容忍匹配；
		//   rest!=""  路径中段有空段（"//user"、"/user//list"），按未命中处理。
		// 旧实现把两种情况都当「路径结束」，导致 //user 错误命中 /
		// 的 handler、/user//list 执行 /user 的 handler（错路由），
		// Allowed 也跟着误报 405。
		if rest != "" {
			return nil, false
		}
		// 路径已消费完，且当前节点注册过 handler 才算命中
		return n, len(n.handlers) > 0
	}

	// 静态段优先，保证 /user/list 不会被 /user/:id 抢走
	if child, ok := n.static[seg]; ok {
		if found, ok := t.walk(child, rest, vars); ok {
			return found, true
		}
	}

	// 参数段兜底
	if n.param != nil {
		prev, had := "", false
		if *vars != nil {
			prev, had = (*vars)[n.paramKey]
		}
		if *vars == nil {
			*vars = make(map[string]string, 2)
		}
		(*vars)[n.paramKey] = seg

		if found, ok := t.walk(n.param, rest, vars); ok {
			return found, true
		}

		if had {
			(*vars)[n.paramKey] = prev
		} else {
			delete(*vars, n.paramKey)
		}
	}

	return nil, false
}

// nextSeg 取出第一段与剩余路径。
// 用切片而非 strings.Split，避免为每个请求分配一个切片。
func nextSeg(path string) (seg, rest string) {
	if path != "" && path[0] == '/' {
		path = path[1:]
	}
	if path == "" {
		return "", ""
	}
	if i := strings.IndexByte(path, '/'); i >= 0 {
		return path[:i], path[i:]
	}
	return path, ""
}

// Allowed 返回该路径已注册的方法列表，用于区分 405 与 404。
// 路径不存在时返回 nil。
//
// 语义边界（审查 F1，待议项）：只按与请求路径同形态（静态/参数结构
// 一致）的路由汇总方法，不含参数段替代路径——GET /user/list +
// POST /user/:id 时 PUT /user/list 的 Allow 只列 GET。是否应并入参数
// 形态的方法取决于「/user/list 与 /user/:id 是否同一资源」的语义
// 裁决，当前维持精确形态。
func (t *Tree) Allowed(path string) []string {
	var vars map[string]string
	n, ok := t.walk(t.root, path, &vars)
	if !ok {
		return nil
	}

	out := make([]string, 0, len(n.handlers)+1)
	hasGet := false
	for m := range n.handlers {
		if m == "*" {
			return []string{
				"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS",
			}
		}
		if m == "GET" {
			hasGet = true
		}
		out = append(out, m)
	}
	// Y7：HEAD 由 GET 兜底承接，Allow 头如实声明（RFC 9110 §9.3.2）。
	if hasGet {
		out = append(out, "HEAD")
	}
	sort.Strings(out)
	return out
}
