package thinktpl

import (
	"fmt"
	"strings"
)

// 布局继承：在编译期把 {extend} + {block} 展开成完整模板。
//
// 为什么不用 html/template 的 {{define}}/{{template}}：
// 同名 define 后解析的会覆盖先解析的，而模板加载顺序由目录遍历决定，不可控。
// 编译期展开的顺序是确定的（子模板显式指定父模板），行为可预测。
//
//	layout.html: {block name="content"}默认{/block}
//	page.html:   {extend name="layout" /}{block name="content"}新内容{/block}
//	  → 展开为「默认」被「新内容」替换后的完整模板

// parseExtend 解析 {extend name="x" /}，并收集子模板里的 block。
func parseExtend(src string) (layout string, blocks map[string]string, ok bool) {
	name, found := extendName(src)
	if !found {
		return "", nil, false
	}

	blocks = map[string]string{}
	walkBlocks(src, func(blockName, body string) (string, bool) {
		blocks[blockName] = body
		return "", false // 只收集，不替换
	})
	return name, blocks, true
}

// extendName 找出 {extend name="..." /} 里的模板名。
func extendName(src string) (string, bool) {
	idx := strings.Index(src, "{extend")
	if idx < 0 {
		return "", false
	}

	end := strings.IndexByte(src[idx:], '}')
	if end < 0 {
		return "", false
	}

	tag := src[idx : idx+end+1]
	_, attrs := parseTag(strings.TrimSuffix(strings.TrimPrefix(tag, "{"), "}"))
	name := attrs["name"]
	if name == "" {
		return "", false
	}
	return strings.TrimSuffix(name, ".html"), true
}

// applyBlocks 用子模板的 block 替换父模板里的同名 block。
// 没有覆盖的 block 保留默认内容，标签本身被去掉。
func applyBlocks(layout string, blocks map[string]string) string {
	return walkBlocks(layout, func(name, def string) (string, bool) {
		if v, ok := blocks[name]; ok {
			return v, true
		}
		// 没被覆盖：保留原标签，让更上层的子模板还有机会覆盖它
		return "", false
	})
}

// walkBlocks 遍历模板里的 {block name="x"}...{/block}。
//
// fn 返回 (内容, true) 表示替换整块；返回 ("", false) 表示保留原样（含标签）。
// 保留标签很重要：多层继承时，中间层没覆盖的内层 block 必须还留着给上层覆盖。
func walkBlocks(src string, fn func(name, body string) (string, bool)) string {
	var out strings.Builder
	i := 0

	for i < len(src) {
		start := strings.Index(src[i:], "{block")
		if start < 0 {
			out.WriteString(src[i:])
			break
		}
		start += i
		out.WriteString(src[i:start])

		// 标签头
		tagEnd := strings.IndexByte(src[start:], '}')
		if tagEnd < 0 {
			out.WriteString(src[start:])
			break
		}
		tag := src[start+1 : start+tagEnd]
		selfClose := strings.HasSuffix(strings.TrimSpace(tag), "/")

		_, attrs := parseTag(tag)
		name := attrs["name"]

		bodyStart := start + tagEnd + 1
		if selfClose {
			if v, ok := fn(name, ""); ok {
				out.WriteString(v)
			} else {
				out.WriteString(src[start:bodyStart])
			}
			i = bodyStart
			continue
		}

		bodyEnd, ok := matchBlockEnd(src, bodyStart)
		if !ok {
			// 没有闭合，原样输出，交给后面的编译报错
			out.WriteString(src[start:])
			break
		}

		body := src[bodyStart:bodyEnd]
		// 先递归处理嵌套 block，再决定外层是否替换
		body = walkBlocks(body, fn)

		if v, ok := fn(name, body); ok {
			out.WriteString(v)
		} else {
			out.WriteString(src[start:bodyStart])
			out.WriteString(body)
			out.WriteString("{/block}")
		}
		i = bodyEnd + len("{/block}")
	}

	return out.String()
}

// matchBlockEnd 从 from 开始找到匹配的 {/block}，返回内容结束位置。
func matchBlockEnd(src string, from int) (int, bool) {
	depth := 0
	i := from

	for i < len(src) {
		open := strings.Index(src[i:], "{block")
		closeIdx := strings.Index(src[i:], "{/block}")

		switch {
		case closeIdx < 0:
			return 0, false

		case open >= 0 && open < closeIdx:
			// 嵌套：跳过它的开标签
			if tagEnd := strings.IndexByte(src[i+open:], '}'); tagEnd >= 0 {
				depth++
				i += open + tagEnd + 1
				continue
			}
			return 0, false

		default:
			if depth == 0 {
				return i + closeIdx, true
			}
			depth--
			i += closeIdx + len("{/block}")
		}
	}
	return 0, false
}

// compileWithExtend 按需展开 {extend}，返回可直接交给编译器的模板源码。
//
// load 负责按模板名读取源码；seen 用于阻断循环继承。
func compileWithExtend(src, name string, load func(string) (string, error), seen map[string]bool) (string, error) {
	layout, blocks, ok := parseExtend(src)
	if !ok {
		return src, nil
	}

	if seen[name] {
		return "", fmt.Errorf("thinktpl: 模板 %q 存在循环继承", name)
	}
	seen[name] = true

	parentSrc, err := load(layout)
	if err != nil {
		return "", fmt.Errorf("thinktpl: %s 继承的模板 %q 无法加载: %w", name, layout, err)
	}

	parentSrc, err = compileWithExtend(parentSrc, layout, load, seen)
	if err != nil {
		return "", err
	}

	return applyBlocks(parentSrc, blocks), nil
}
